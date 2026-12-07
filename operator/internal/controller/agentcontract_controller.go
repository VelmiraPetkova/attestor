/*
Copyright 2026 Velmira Georgieva.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	attestorv1alpha1 "github.com/VelmiraPetkova/attestor/operator/api/v1alpha1"
	"github.com/VelmiraPetkova/attestor/operator/internal/verifier"
)

const (
	// DefaultInterval is used when spec.verification.interval is not set.
	DefaultInterval = 10 * time.Second
	// DefaultTimeout is used when spec.verification.timeout is not set.
	DefaultTimeout = 500 * time.Millisecond
	// fallbackReplicas is restored when the original replica count is unknown.
	fallbackReplicas int32 = 1
)

// errInvalidEndpointRef marks an endpointRef that cannot be resolved to a resource.
var errInvalidEndpointRef = errors.New("invalid endpointRef")

// AgentContractReconciler keeps an agent's capability endpoint available only while
// every guarantee of its AgentContract is verified.
type AgentContractReconciler struct {
	client.Client
	Scheme   *runtime.Scheme
	Recorder events.EventRecorder
	Verifier verifier.Verifier
	// Now returns the current time; defaults to time.Now. Overridable in tests.
	Now func() time.Time
}

// +kubebuilder:rbac:groups=attestor.io,resources=agentcontracts,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=attestor.io,resources=agentcontracts/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=attestor.io,resources=agentcontracts/finalizers,verbs=update
// +kubebuilder:rbac:groups="*",resources="*/scale",verbs=get;update;patch
// +kubebuilder:rbac:groups="",resources=serviceaccounts,verbs=get;list;watch
// +kubebuilder:rbac:groups=apps,resources=deployments;statefulsets;replicasets,verbs=get
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile verifies all guarantees of a contract and withdraws or restores its endpoint.
func (r *AgentContractReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var contract attestorv1alpha1.AgentContract
	if err := r.Get(ctx, req.NamespacedName, &contract); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	interval := durationOr(contract.Spec.Verification.Interval, DefaultInterval)
	previous := apimeta.FindStatusCondition(contract.Status.Conditions, attestorv1alpha1.ConditionContractValid)
	previous = previous.DeepCopy()

	target, scale, err := r.getScale(ctx, &contract)
	if err != nil {
		if !isMissingEndpoint(err) {
			return ctrl.Result{}, err
		}
		// Nothing to withdraw or restore; report and retry later.
		r.setValid(&contract, metav1.ConditionFalse, attestorv1alpha1.ReasonEndpointNotFound,
			fmt.Sprintf("endpoint %s %q not found: %v", contract.Spec.EndpointRef.Kind, contract.Spec.EndpointRef.Name, err))
		if err := r.writeStatus(ctx, &contract, previous); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: interval}, nil
	}

	subject := r.verifySubject(ctx, &contract, target)
	contract.Status.Subject = subject
	results, guaranteesValid := r.verifyGuarantees(ctx, &contract)
	contract.Status.Guarantees = results
	valid := subject.Verified && guaranteesValid

	if valid {
		if err := r.restore(ctx, &contract, target, scale); err != nil {
			return ctrl.Result{}, err
		}
		r.setValid(&contract, metav1.ConditionTrue, attestorv1alpha1.ReasonAllGuaranteesVerified,
			fmt.Sprintf("%d/%d guarantees verified; %s", len(results), len(results), subject.Message))
		if err := r.writeStatus(ctx, &contract, previous); err != nil {
			return ctrl.Result{}, err
		}
	} else {
		reason, msg := failureSummary(subject, results)
		r.setValid(&contract, metav1.ConditionFalse, reason, msg)
		// Order matters: the original replica count is persisted before scaling down, so it
		// is never lost. If the scale-down then fails, the error makes controller-runtime
		// retry with backoff (not after the full interval); Withdrawn is already true, so
		// the retry re-attempts the scale-down without overwriting OriginalReplicas.
		if !contract.Status.Endpoint.Withdrawn {
			original := replicasOf(scale)
			contract.Status.Endpoint = attestorv1alpha1.EndpointStatus{Withdrawn: true, OriginalReplicas: &original}
		}
		if err := r.writeStatus(ctx, &contract, previous); err != nil {
			return ctrl.Result{}, err
		}
		if err := r.withdraw(ctx, target, scale); err != nil {
			return ctrl.Result{}, err
		}
	}

	log.V(1).Info("Reconciled AgentContract", "valid", valid, "requeueAfter", interval)
	return ctrl.Result{RequeueAfter: interval}, nil
}

// scaleGVK is the autoscaling/v1 Scale kind served by every /scale subresource.
var scaleGVK = schema.GroupVersionKind{Group: "autoscaling", Version: "v1", Kind: "Scale"}

// getScale reads the /scale subresource of the referenced endpoint.
// Both objects are unstructured, so any scalable kind works without registering its type.
func (r *AgentContractReconciler) getScale(
	ctx context.Context, contract *attestorv1alpha1.AgentContract,
) (*unstructured.Unstructured, *unstructured.Unstructured, error) {
	ref := contract.Spec.EndpointRef
	gv, err := schema.ParseGroupVersion(ref.APIVersion)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: apiVersion %q: %w", errInvalidEndpointRef, ref.APIVersion, err)
	}
	target := &unstructured.Unstructured{}
	target.SetGroupVersionKind(gv.WithKind(ref.Kind))
	target.SetNamespace(contract.Namespace)
	target.SetName(ref.Name)

	scale := &unstructured.Unstructured{}
	scale.SetGroupVersionKind(scaleGVK)
	if err := r.SubResource("scale").Get(ctx, target, scale); err != nil {
		return nil, nil, err
	}
	return target, scale, nil
}

// withdraw scales the endpoint to zero. It is idempotent and re-enforces zero if
// someone scaled the endpoint up while the contract is invalid.
func (r *AgentContractReconciler) withdraw(
	ctx context.Context, target, scale *unstructured.Unstructured,
) error {
	current := replicasOf(scale)
	if current == 0 {
		return nil
	}
	if err := r.updateReplicas(ctx, target, scale, 0); err != nil {
		return err
	}
	logf.FromContext(ctx).Info("Withdrew endpoint", "kind", target.GetKind(), "name", target.GetName(),
		"previousReplicas", current)
	return nil
}

// restore brings a withdrawn endpoint back to its original replica count.
// Endpoints that Attestor did not withdraw are left alone (e.g. scaled by an HPA or a user).
func (r *AgentContractReconciler) restore(
	ctx context.Context, contract *attestorv1alpha1.AgentContract,
	target, scale *unstructured.Unstructured,
) error {
	if !contract.Status.Endpoint.Withdrawn {
		return nil
	}
	replicas := fallbackReplicas
	if contract.Status.Endpoint.OriginalReplicas != nil {
		replicas = *contract.Status.Endpoint.OriginalReplicas
	}
	if replicasOf(scale) != replicas {
		if err := r.updateReplicas(ctx, target, scale, replicas); err != nil {
			return err
		}
		logf.FromContext(ctx).Info("Restored endpoint", "kind", target.GetKind(), "name", target.GetName(),
			"replicas", replicas)
	}
	contract.Status.Endpoint = attestorv1alpha1.EndpointStatus{}
	return nil
}

func (r *AgentContractReconciler) updateReplicas(
	ctx context.Context, target, scale *unstructured.Unstructured, replicas int32,
) error {
	if err := unstructured.SetNestedField(scale.Object, int64(replicas), "spec", "replicas"); err != nil {
		return fmt.Errorf("setting replicas on scale: %w", err)
	}
	if err := r.SubResource("scale").Update(ctx, target, client.WithSubResourceBody(scale)); err != nil {
		return fmt.Errorf("scaling %s to %d: %w", target.GetName(), replicas, err)
	}
	return nil
}

// verifySubject checks that the endpoint actually runs as the contract's subject.
// The subject resolves to one ServiceAccount: serviceAccountName, the ServiceAccount
// encoded in a Kubernetes SPIFFE ID, or both if they agree. That ServiceAccount must
// exist and the endpoint's pod template must use it. Every failure is fail-closed.
func (r *AgentContractReconciler) verifySubject(
	ctx context.Context, contract *attestorv1alpha1.AgentContract, target *unstructured.Unstructured,
) attestorv1alpha1.SubjectStatus {
	res := attestorv1alpha1.SubjectStatus{LastChecked: metav1.NewTime(r.now())}
	expected, reason, msg := resolveServiceAccount(contract.Spec.Subject, contract.Namespace)
	if reason != "" {
		res.Reason, res.Message = reason, msg
		return res
	}

	var sa corev1.ServiceAccount
	if err := r.Get(ctx, client.ObjectKey{Namespace: contract.Namespace, Name: expected}, &sa); err != nil {
		if apierrors.IsNotFound(err) {
			res.Reason = attestorv1alpha1.ReasonSubjectNotFound
			res.Message = fmt.Sprintf("ServiceAccount %q not found", expected)
		} else {
			res.Reason = attestorv1alpha1.ReasonSubjectUnverifiable
			res.Message = fmt.Sprintf("reading ServiceAccount %q: %v", expected, err)
		}
		return res
	}

	endpoint := &unstructured.Unstructured{}
	endpoint.SetGroupVersionKind(target.GroupVersionKind())
	if err := r.Get(ctx, client.ObjectKey{Namespace: contract.Namespace, Name: target.GetName()}, endpoint); err != nil {
		res.Reason = attestorv1alpha1.ReasonSubjectUnverifiable
		res.Message = fmt.Sprintf("reading endpoint %s %q: %v", target.GetKind(), target.GetName(), err)
		return res
	}

	actual, ok := templateServiceAccount(endpoint)
	if !ok {
		res.Reason = attestorv1alpha1.ReasonSubjectUnverifiable
		res.Message = fmt.Sprintf("endpoint %s %q has no pod template at spec.template.spec",
			target.GetKind(), target.GetName())
		return res
	}
	if actual != expected {
		res.Reason = attestorv1alpha1.ReasonSubjectMismatch
		res.Message = fmt.Sprintf("endpoint runs as ServiceAccount %q, contract subject is %q", actual, expected)
		return res
	}

	res.Verified = true
	res.Reason = attestorv1alpha1.ReasonSubjectVerified
	res.Message = fmt.Sprintf("endpoint runs as ServiceAccount %q", actual)
	return res
}

// resolveServiceAccount returns the ServiceAccount a subject stands for. On failure it
// returns an empty name with a reason and message.
func resolveServiceAccount(subject attestorv1alpha1.Subject, namespace string) (string, string, string) {
	if subject.ID == "" {
		if subject.ServiceAccountName == "" {
			return "", attestorv1alpha1.ReasonSubjectUnverifiable, "subject has no identity"
		}
		return subject.ServiceAccountName, "", ""
	}

	ns, sa, ok := parseSPIFFEID(subject.ID)
	if !ok {
		return "", attestorv1alpha1.ReasonSubjectUnverifiable, fmt.Sprintf(
			"subject.id %q is not a Kubernetes SPIFFE ID (spiffe://<trust-domain>/ns/<namespace>/sa/<name>)",
			subject.ID)
	}
	if ns != namespace {
		return "", attestorv1alpha1.ReasonSubjectMismatch, fmt.Sprintf(
			"subject.id is in namespace %q, contract is in %q", ns, namespace)
	}
	if subject.ServiceAccountName != "" && subject.ServiceAccountName != sa {
		return "", attestorv1alpha1.ReasonSubjectMismatch, fmt.Sprintf(
			"subject.id names ServiceAccount %q, subject.serviceAccountName is %q", sa, subject.ServiceAccountName)
	}
	return sa, "", ""
}

// parseSPIFFEID extracts namespace and ServiceAccount from a SPIFFE ID in the
// Kubernetes format spiffe://<trust-domain>/ns/<namespace>/sa/<serviceaccount>,
// used by SPIRE's default template and by Istio. The trust domain is not checked.
func parseSPIFFEID(id string) (string, string, bool) {
	rest, ok := strings.CutPrefix(id, "spiffe://")
	if !ok {
		return "", "", false
	}
	trustDomain, path, ok := strings.Cut(rest, "/")
	if !ok || trustDomain == "" {
		return "", "", false
	}
	parts := strings.Split(path, "/")
	if len(parts) != 4 || parts[0] != "ns" || parts[2] != "sa" || parts[1] == "" || parts[3] == "" {
		return "", "", false
	}
	return parts[1], parts[3], true
}

// templateServiceAccount returns the ServiceAccount used by the pod template at
// spec.template.spec, the layout shared by Deployments, StatefulSets and ReplicaSets.
// An empty value means the namespace's "default" ServiceAccount.
func templateServiceAccount(obj *unstructured.Unstructured) (string, bool) {
	podSpec, found, err := unstructured.NestedMap(obj.Object, "spec", "template", "spec")
	if err != nil || !found {
		return "", false
	}
	if sa, _, _ := unstructured.NestedString(podSpec, "serviceAccountName"); sa != "" {
		return sa, true
	}
	// serviceAccount is the deprecated alias of serviceAccountName.
	if sa, _, _ := unstructured.NestedString(podSpec, "serviceAccount"); sa != "" {
		return sa, true
	}
	return "default", true
}

// verifyGuarantees evaluates every guarantee. A missing verifier makes every guarantee
// unverifiable (fail-closed).
func (r *AgentContractReconciler) verifyGuarantees(
	ctx context.Context, contract *attestorv1alpha1.AgentContract,
) ([]attestorv1alpha1.GuaranteeStatus, bool) {
	timeout := durationOr(contract.Spec.Verification.Timeout, DefaultTimeout)
	now := metav1.NewTime(r.now())
	results := make([]attestorv1alpha1.GuaranteeStatus, 0, len(contract.Spec.Guarantees))
	valid := true

	for _, g := range contract.Spec.Guarantees {
		res := attestorv1alpha1.GuaranteeStatus{Name: g.Name, LastChecked: now}
		decision, err := r.evaluate(ctx, timeout, g, buildInput(contract, g))
		switch {
		case err != nil:
			res.Reason = attestorv1alpha1.ReasonPolicyUnverifiable
			res.Message = err.Error()
		case !decision.Allow:
			res.Reason = attestorv1alpha1.ReasonPolicyDenied
			res.Message = decision.Reason
		default:
			res.Verified = true
			res.Reason = attestorv1alpha1.ReasonPolicyVerified
			res.Message = decision.Reason
		}
		valid = valid && res.Verified
		results = append(results, res)
	}
	return results, valid && len(results) > 0
}

func (r *AgentContractReconciler) evaluate(
	ctx context.Context, timeout time.Duration, g attestorv1alpha1.Guarantee, input verifier.Input,
) (verifier.Decision, error) {
	if r.Verifier == nil {
		return verifier.Decision{}, fmt.Errorf("%w: no policy verifier configured", verifier.ErrUnverifiable)
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return r.Verifier.Verify(callCtx, g.Policy, input)
}

func buildInput(contract *attestorv1alpha1.AgentContract, g attestorv1alpha1.Guarantee) verifier.Input {
	spec := contract.Spec
	resources := make([]verifier.Resource, 0, len(spec.Resources))
	for _, res := range spec.Resources {
		resources = append(resources, verifier.Resource{Type: res.Type, Name: res.Name})
	}
	params := json.RawMessage(`{}`)
	if spec.Parameters != nil && len(spec.Parameters.Raw) > 0 {
		params = json.RawMessage(spec.Parameters.Raw)
	}
	capabilities := spec.Capabilities
	if capabilities == nil {
		capabilities = []string{}
	}
	return verifier.Input{
		Contract: verifier.ContractMeta{
			Name: contract.Name, Namespace: contract.Namespace, Generation: contract.Generation,
		},
		Subject: verifier.Subject{ServiceAccountName: spec.Subject.ServiceAccountName, ID: spec.Subject.ID},
		Endpoint: verifier.Endpoint{
			APIVersion: spec.EndpointRef.APIVersion, Kind: spec.EndpointRef.Kind, Name: spec.EndpointRef.Name,
		},
		Capabilities: capabilities,
		Resources:    resources,
		Parameters:   params,
		Guarantee:    g.Name,
	}
}

// failureSummary picks the condition reason. A wrong identity wins, because the
// policies were then evaluated for the wrong agent; next Unverifiable wins over Denied,
// because it means Attestor could not even check.
func failureSummary(
	subject attestorv1alpha1.SubjectStatus, results []attestorv1alpha1.GuaranteeStatus,
) (string, string) {
	if !subject.Verified {
		return subject.Reason, subject.Message
	}
	if len(results) == 0 {
		return attestorv1alpha1.ReasonPolicyUnverifiable, "contract has no guarantees"
	}
	reason := attestorv1alpha1.ReasonPolicyDenied
	failed := make([]string, 0, len(results))
	for _, res := range results {
		if res.Verified {
			continue
		}
		if res.Reason == attestorv1alpha1.ReasonPolicyUnverifiable {
			reason = attestorv1alpha1.ReasonPolicyUnverifiable
		}
		failed = append(failed, fmt.Sprintf("%s: %s", res.Name, res.Message))
	}
	return reason, strings.Join(failed, "; ")
}

func (r *AgentContractReconciler) setValid(
	contract *attestorv1alpha1.AgentContract, status metav1.ConditionStatus, reason, message string,
) {
	apimeta.SetStatusCondition(&contract.Status.Conditions, metav1.Condition{
		Type:               attestorv1alpha1.ConditionContractValid,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: contract.Generation,
	})
}

// writeStatus persists the status and emits an event only when the ContractValid
// condition changed status or reason.
func (r *AgentContractReconciler) writeStatus(
	ctx context.Context, contract *attestorv1alpha1.AgentContract, previous *metav1.Condition,
) error {
	contract.Status.ObservedGeneration = contract.Generation
	if err := r.Status().Update(ctx, contract); err != nil {
		return fmt.Errorf("updating status: %w", err)
	}

	current := apimeta.FindStatusCondition(contract.Status.Conditions, attestorv1alpha1.ConditionContractValid)
	if r.Recorder == nil || current == nil {
		return nil
	}
	if previous != nil && previous.Status == current.Status && previous.Reason == current.Reason {
		return nil
	}
	eventType := corev1.EventTypeNormal
	if current.Status != metav1.ConditionTrue {
		eventType = corev1.EventTypeWarning
	}
	r.Recorder.Eventf(contract, nil, eventType, current.Reason, "VerifyContract", "%s", current.Message)
	return nil
}

// replicasOf reads spec.replicas from a Scale object; a missing value means 0.
func replicasOf(scale *unstructured.Unstructured) int32 {
	v, _, _ := unstructured.NestedInt64(scale.Object, "spec", "replicas")
	return int32(v)
}

func (r *AgentContractReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func durationOr(d *metav1.Duration, fallback time.Duration) time.Duration {
	if d == nil || d.Duration <= 0 {
		return fallback
	}
	return d.Duration
}

// isMissingEndpoint reports errors meaning the referenced endpoint does not exist or
// its kind is unknown or not scalable.
func isMissingEndpoint(err error) bool {
	return apierrors.IsNotFound(err) || apimeta.IsNoMatchError(err) || errors.Is(err, errInvalidEndpointRef)
}

// SetupWithManager sets up the controller with the Manager.
// The endpoint is not owned by the contract, so it is polled via RequeueAfter
// instead of watched.
func (r *AgentContractReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&attestorv1alpha1.AgentContract{}).
		Named("agentcontract").
		Complete(r)
}
