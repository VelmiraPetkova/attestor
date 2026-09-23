/*
Copyright 2026.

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
	"fmt"
	"io"
	"net/http"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	attestorv1alpha1 "github.com/attestor/operator/api/v1alpha1"
)

// VerifyResult holds the response from the policy verifier.
type VerifyResult struct {
	Verified bool
	Version  string
	Hash     string
	Reason   string
}

// AgentContractReconciler reconciles a AgentContract object
type AgentContractReconciler struct {
	client.Client
	Scheme            *runtime.Scheme
	Recorder          record.EventRecorder
	PolicyVerifierURL string
}

// +kubebuilder:rbac:groups=attestor.io,resources=agentcontracts,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=attestor.io,resources=agentcontracts/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=attestor.io,resources=agentcontracts/finalizers,verbs=update
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch

func (r *AgentContractReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var contract attestorv1alpha1.AgentContract
	if err := r.Get(ctx, req.NamespacedName, &contract); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	result, err := r.verifyPolicy(ctx)

	if err != nil || !result.Verified {
		reason, msg := policyFailReason(err, result)
		if endpointErr := r.removeEndpoint(ctx, &contract); endpointErr != nil {
			return ctrl.Result{}, endpointErr
		}
		r.setContractValid(ctx, &contract, metav1.ConditionFalse, reason, msg)
	} else {
		if endpointErr := r.ensureEndpoint(ctx, &contract); endpointErr != nil {
			return ctrl.Result{}, endpointErr
		}
		r.setContractValid(ctx, &contract, metav1.ConditionTrue, "AllGuaranteesVerified",
			fmt.Sprintf("pii-access verified (hash: %s)", result.Hash))
	}

	return ctrl.Result{RequeueAfter: 2 * time.Second}, nil
}

// verifyPolicy calls policy-verifier with a 500ms timeout.
// Any network error, non-200 response, or timeout returns an error (treated as unverifiable).
func (r *AgentContractReconciler) verifyPolicy(ctx context.Context) (VerifyResult, error) {
	type verifyResp struct {
		Verified bool   `json:"verified"`
		Version  string `json:"version"`
		Hash     string `json:"hash"`
		Reason   string `json:"reason"`
	}

	httpClient := &http.Client{Timeout: 500 * time.Millisecond}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.PolicyVerifierURL, nil)
	if err != nil {
		return VerifyResult{}, err
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return VerifyResult{}, fmt.Errorf("policy-verifier unreachable: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return VerifyResult{}, fmt.Errorf("policy-verifier returned %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return VerifyResult{}, fmt.Errorf("reading response: %w", err)
	}

	var vr verifyResp
	if err := json.Unmarshal(body, &vr); err != nil {
		return VerifyResult{}, fmt.Errorf("parsing response: %w", err)
	}

	return VerifyResult{Verified: vr.Verified, Version: vr.Version, Hash: vr.Hash, Reason: vr.Reason}, nil
}

// ensureEndpoint creates the MCP Deployment (replicas=1) if absent, or patches replicas
// back to 1 if it was scaled down.
func (r *AgentContractReconciler) ensureEndpoint(ctx context.Context, contract *attestorv1alpha1.AgentContract) error {
	log := logf.FromContext(ctx)
	replicas := int32(1)

	existing := &appsv1.Deployment{}
	err := r.Get(ctx, types.NamespacedName{Name: "mcp-server", Namespace: contract.Namespace}, existing)

	if apierrors.IsNotFound(err) {
		deploy := r.buildMCPDeployment(contract, replicas)
		if err := ctrl.SetControllerReference(contract, deploy, r.Scheme); err != nil {
			return err
		}
		log.Info("creating MCP Deployment")
		return r.Create(ctx, deploy)
	}
	if err != nil {
		return err
	}

	if existing.Spec.Replicas == nil || *existing.Spec.Replicas != replicas {
		patch := client.MergeFrom(existing.DeepCopy())
		existing.Spec.Replicas = &replicas
		log.Info("patching MCP Deployment replicas back to 1")
		return r.Patch(ctx, existing, patch)
	}
	return nil
}

// removeEndpoint scales the MCP Deployment to replicas=0 (preserves audit trail).
func (r *AgentContractReconciler) removeEndpoint(ctx context.Context, contract *attestorv1alpha1.AgentContract) error {
	existing := &appsv1.Deployment{}
	err := r.Get(ctx, types.NamespacedName{Name: "mcp-server", Namespace: contract.Namespace}, existing)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}

	zero := int32(0)
	if existing.Spec.Replicas != nil && *existing.Spec.Replicas == zero {
		return nil
	}

	patch := client.MergeFrom(existing.DeepCopy())
	existing.Spec.Replicas = &zero
	return r.Patch(ctx, existing, patch)
}

// setContractValid calls apimeta.SetStatusCondition and emits a Kubernetes Event.
// lastTransitionTime is only updated when the status actually changes (standard condition semantics).
func (r *AgentContractReconciler) setContractValid(ctx context.Context, contract *attestorv1alpha1.AgentContract, status metav1.ConditionStatus, reason, message string) {
	log := logf.FromContext(ctx)

	apimeta.SetStatusCondition(&contract.Status.Conditions, metav1.Condition{
		Type:               attestorv1alpha1.ConditionContractValid,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: contract.Generation,
	})

	if err := r.Status().Update(ctx, contract); err != nil {
		log.Error(err, "failed to update status")
		return
	}

	if r.Recorder != nil {
		r.Recorder.Event(contract, corev1.EventTypeNormal, reason, message)
	}
}

func (r *AgentContractReconciler) buildMCPDeployment(contract *attestorv1alpha1.AgentContract, replicas int32) *appsv1.Deployment {
	hostPathDir := corev1.HostPathDirectory
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "mcp-server",
			Namespace: contract.Namespace,
			Labels:    map[string]string{"app": "mcp-server"},
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{"app": "mcp-server"},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{"app": "mcp-server"},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:            "mcp-server",
						Image:           "mcp-server:latest",
						ImagePullPolicy: corev1.PullNever,
						Ports:           []corev1.ContainerPort{{ContainerPort: 8080}},
						Env: []corev1.EnvVar{{
							Name:  "MAPPING_FILE",
							Value: "/config/mapping.yaml",
						}},
						VolumeMounts: []corev1.VolumeMount{
							{Name: "data", MountPath: "/data"},
							{Name: "config", MountPath: "/config"},
						},
					}},
					Volumes: []corev1.Volume{
						{
							Name: "data",
							VolumeSource: corev1.VolumeSource{
								HostPath: &corev1.HostPathVolumeSource{
									Path: "/model/data",
									Type: &hostPathDir,
								},
							},
						},
						{
							Name: "config",
							VolumeSource: corev1.VolumeSource{
								HostPath: &corev1.HostPathVolumeSource{
									Path: "/model",
									Type: &hostPathDir,
								},
							},
						},
					},
				},
			},
		},
	}
}

func policyFailReason(err error, result VerifyResult) (string, string) {
	if err != nil {
		return "PolicyUnverifiable", fmt.Sprintf("policy-verifier error: %v", err)
	}
	return "PolicyDenied", fmt.Sprintf("policy denied: %s", result.Reason)
}

// SetupWithManager sets up the controller with the Manager.
func (r *AgentContractReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&attestorv1alpha1.AgentContract{}).
		Owns(&appsv1.Deployment{}).
		Named("agentcontract").
		Complete(r)
}
