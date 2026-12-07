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
	"fmt"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	attestorv1alpha1 "github.com/VelmiraPetkova/attestor/operator/api/v1alpha1"
	"github.com/VelmiraPetkova/attestor/operator/internal/verifier"
)

// testAgent is the ServiceAccount the test endpoints run as.
const testAgent = "agent-07"

// testSPIFFEID is the Kubernetes SPIFFE ID of testAgent in the default namespace.
const testSPIFFEID = "spiffe://example.org/ns/default/sa/" + testAgent

// fakeVerifier returns a configurable decision per policy and records the inputs it saw.
type fakeVerifier struct {
	mu        sync.Mutex
	decisions map[string]verifier.Decision
	errs      map[string]error
	inputs    []verifier.Input
}

func newFakeVerifier() *fakeVerifier {
	return &fakeVerifier{decisions: map[string]verifier.Decision{}, errs: map[string]error{}}
}

func (f *fakeVerifier) set(policy string, allow bool, reason string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.errs, policy)
	f.decisions[policy] = verifier.Decision{Allow: allow, Reason: reason}
}

func (f *fakeVerifier) fail(policy string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errs[policy] = fmt.Errorf("%w: opa unreachable", verifier.ErrUnverifiable)
}

func (f *fakeVerifier) Verify(_ context.Context, policy string, input verifier.Input) (verifier.Decision, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inputs = append(f.inputs, input)
	if err, ok := f.errs[policy]; ok {
		return verifier.Decision{}, err
	}
	d, ok := f.decisions[policy]
	if !ok {
		return verifier.Decision{}, fmt.Errorf("%w: policy %q undefined", verifier.ErrUnverifiable, policy)
	}
	return d, nil
}

var _ = Describe("AgentContract Controller", func() {
	const namespace = "default"

	var (
		fake       *fakeVerifier
		recorder   *events.FakeRecorder
		reconciler *AgentContractReconciler
		contractNN types.NamespacedName
		deployNN   types.NamespacedName
		counter    int
	)

	newDeployment := func(name string, replicas int32, serviceAccount string) *appsv1.Deployment {
		labels := map[string]string{"app": name}
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
			Spec: appsv1.DeploymentSpec{
				Replicas: new(replicas),
				Selector: &metav1.LabelSelector{MatchLabels: labels},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: labels},
					Spec: corev1.PodSpec{
						ServiceAccountName: serviceAccount,
						Containers:         []corev1.Container{{Name: "mcp", Image: "mcp:test"}},
					},
				},
			},
		}
	}

	newContract := func(name, endpoint string, policies ...string) *attestorv1alpha1.AgentContract {
		guarantees := make([]attestorv1alpha1.Guarantee, 0, len(policies))
		for _, p := range policies {
			guarantees = append(guarantees, attestorv1alpha1.Guarantee{Name: p, Policy: "attestor/" + p})
		}
		return &attestorv1alpha1.AgentContract{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
			Spec: attestorv1alpha1.AgentContractSpec{
				Subject:      attestorv1alpha1.Subject{ServiceAccountName: testAgent},
				EndpointRef:  attestorv1alpha1.EndpointRef{APIVersion: "apps/v1", Kind: "Deployment", Name: endpoint},
				Capabilities: []string{"semantic-query"},
				Resources:    []attestorv1alpha1.ResourceRef{{Type: "semantic-model", Name: "sales-v3"}},
				Guarantees:   guarantees,
			},
		}
	}

	reconcileOnce := func() reconcile.Result {
		res, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: contractNN})
		Expect(err).NotTo(HaveOccurred())
		return res
	}

	getContract := func() *attestorv1alpha1.AgentContract {
		c := &attestorv1alpha1.AgentContract{}
		Expect(k8sClient.Get(ctx, contractNN, c)).To(Succeed())
		return c
	}

	replicas := func() int32 {
		d := &appsv1.Deployment{}
		Expect(k8sClient.Get(ctx, deployNN, d)).To(Succeed())
		return *d.Spec.Replicas
	}

	validCondition := func() *metav1.Condition {
		return apimeta.FindStatusCondition(getContract().Status.Conditions, attestorv1alpha1.ConditionContractValid)
	}

	BeforeEach(func() {
		counter++
		fake = newFakeVerifier()
		recorder = events.NewFakeRecorder(20)
		reconciler = &AgentContractReconciler{
			Client:   k8sClient,
			Scheme:   k8sClient.Scheme(),
			Recorder: recorder,
			Verifier: fake,
			Now:      func() time.Time { return time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC) },
		}
		contractNN = types.NamespacedName{Name: fmt.Sprintf("contract-%d", counter), Namespace: namespace}
		deployNN = types.NamespacedName{Name: fmt.Sprintf("mcp-%d", counter), Namespace: namespace}
		sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: testAgent, Namespace: namespace}}
		Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, sa))).To(Succeed())
		Expect(k8sClient.Create(ctx, newDeployment(deployNN.Name, 3, testAgent))).To(Succeed())
	})

	// recreateDeployment replaces the endpoint with one running as another ServiceAccount.
	recreateDeployment := func(serviceAccount string) {
		d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: deployNN.Name, Namespace: namespace}}
		Expect(k8sClient.Delete(ctx, d)).To(Succeed())
		Expect(k8sClient.Create(ctx, newDeployment(deployNN.Name, 3, serviceAccount))).To(Succeed())
	}

	AfterEach(func() {
		c := &attestorv1alpha1.AgentContract{ObjectMeta: metav1.ObjectMeta{Name: contractNN.Name, Namespace: namespace}}
		Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, c))).To(Succeed())
		d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: deployNN.Name, Namespace: namespace}}
		Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, d))).To(Succeed())
	})

	It("keeps the endpoint serving while every guarantee is verified", func() {
		fake.set("attestor/pii-access", true, "ok")
		fake.set("attestor/freshness", true, "fresh")
		Expect(k8sClient.Create(ctx,
			newContract(contractNN.Name, deployNN.Name, "pii-access", "freshness"))).To(Succeed())

		res := reconcileOnce()

		Expect(res.RequeueAfter).To(Equal(DefaultInterval))
		Expect(replicas()).To(Equal(int32(3)))
		cond := validCondition()
		Expect(cond).NotTo(BeNil())
		Expect(cond.Status).To(Equal(metav1.ConditionTrue))
		Expect(cond.Reason).To(Equal(attestorv1alpha1.ReasonAllGuaranteesVerified))
		c := getContract()
		Expect(c.Status.Endpoint.Withdrawn).To(BeFalse())
		Expect(c.Status.Guarantees).To(HaveLen(2))
		for _, g := range c.Status.Guarantees {
			Expect(g.Verified).To(BeTrue(), "guarantee %s", g.Name)
		}
	})

	It("withdraws on denial and restores the original replica count", func() {
		fake.set("attestor/pii-access", false, "no PII for agent-07")
		Expect(k8sClient.Create(ctx, newContract(contractNN.Name, deployNN.Name, "pii-access"))).To(Succeed())

		reconcileOnce()

		Expect(replicas()).To(Equal(int32(0)))
		c := getContract()
		Expect(c.Status.Endpoint.Withdrawn).To(BeTrue())
		Expect(c.Status.Endpoint.OriginalReplicas).To(Equal(new(int32(3))))
		cond := validCondition()
		Expect(cond.Status).To(Equal(metav1.ConditionFalse))
		Expect(cond.Reason).To(Equal(attestorv1alpha1.ReasonPolicyDenied))
		Expect(cond.Message).To(ContainSubstring("no PII for agent-07"))

		By("re-enforcing zero when someone scales the endpoint up while invalid")
		d := &appsv1.Deployment{}
		Expect(k8sClient.Get(ctx, deployNN, d)).To(Succeed())
		d.Spec.Replicas = new(int32(2))
		Expect(k8sClient.Update(ctx, d)).To(Succeed())
		reconcileOnce()
		Expect(replicas()).To(Equal(int32(0)))
		Expect(getContract().Status.Endpoint.OriginalReplicas).To(Equal(new(int32(3))))

		By("restoring once the policy allows again")
		fake.set("attestor/pii-access", true, "")
		reconcileOnce()
		Expect(replicas()).To(Equal(int32(3)))
		Expect(getContract().Status.Endpoint.Withdrawn).To(BeFalse())
		Expect(validCondition().Status).To(Equal(metav1.ConditionTrue))
	})

	It("emits events only when ContractValid changes", func() {
		drain := func() []string {
			var out []string
			for {
				select {
				case e := <-recorder.Events:
					out = append(out, e)
				default:
					return out
				}
			}
		}
		fake.set("attestor/pii-access", false, "no PII for agent-07")
		Expect(k8sClient.Create(ctx, newContract(contractNN.Name, deployNN.Name, "pii-access"))).To(Succeed())

		reconcileOnce()
		evts := drain()
		Expect(evts).To(HaveLen(1))
		Expect(evts[0]).To(ContainSubstring("Warning"))
		Expect(evts[0]).To(ContainSubstring(attestorv1alpha1.ReasonPolicyDenied))
		Expect(evts[0]).To(ContainSubstring("no PII for agent-07"))

		By("staying silent while nothing changes")
		reconcileOnce()
		Expect(drain()).To(BeEmpty())

		By("emitting a Normal event on recovery")
		fake.set("attestor/pii-access", true, "")
		reconcileOnce()
		evts = drain()
		Expect(evts).To(HaveLen(1))
		Expect(evts[0]).To(ContainSubstring("Normal"))
		Expect(evts[0]).To(ContainSubstring(attestorv1alpha1.ReasonAllGuaranteesVerified))
	})

	It("fails closed when a policy cannot be verified", func() {
		fake.set("attestor/pii-access", false, "denied")
		fake.fail("attestor/freshness")
		Expect(k8sClient.Create(ctx,
			newContract(contractNN.Name, deployNN.Name, "pii-access", "freshness"))).To(Succeed())

		reconcileOnce()

		Expect(replicas()).To(Equal(int32(0)))
		cond := validCondition()
		Expect(cond.Reason).To(Equal(attestorv1alpha1.ReasonPolicyUnverifiable))
		Expect(getContract().Status.Guarantees).To(HaveLen(2))
	})

	It("fails closed when no verifier is configured", func() {
		reconciler.Verifier = nil
		Expect(k8sClient.Create(ctx, newContract(contractNN.Name, deployNN.Name, "pii-access"))).To(Succeed())

		reconcileOnce()

		Expect(replicas()).To(Equal(int32(0)))
		Expect(validCondition().Reason).To(Equal(attestorv1alpha1.ReasonPolicyUnverifiable))
	})

	It("reports a missing endpoint without erroring", func() {
		fake.set("attestor/pii-access", true, "")
		Expect(k8sClient.Create(ctx, newContract(contractNN.Name, "does-not-exist", "pii-access"))).To(Succeed())

		res := reconcileOnce()

		Expect(res.RequeueAfter).To(Equal(DefaultInterval))
		cond := validCondition()
		Expect(cond.Status).To(Equal(metav1.ConditionFalse))
		Expect(cond.Reason).To(Equal(attestorv1alpha1.ReasonEndpointNotFound))
	})

	It("honours a custom interval and passes the contract to the policy", func() {
		fake.set("attestor/pii-access", true, "")
		c := newContract(contractNN.Name, deployNN.Name, "pii-access")
		c.Spec.Verification.Interval = &metav1.Duration{Duration: 30 * time.Second}
		c.Spec.Subject.ID = testSPIFFEID
		Expect(k8sClient.Create(ctx, c)).To(Succeed())

		res := reconcileOnce()

		Expect(res.RequeueAfter).To(Equal(30 * time.Second))
		Expect(fake.inputs).NotTo(BeEmpty())
		in := fake.inputs[len(fake.inputs)-1]
		Expect(in.Subject.ServiceAccountName).To(Equal(testAgent))
		Expect(in.Subject.ID).To(Equal(testSPIFFEID))
		Expect(in.Endpoint.Name).To(Equal(deployNN.Name))
		Expect(in.Resources).To(ConsistOf(verifier.Resource{Type: "semantic-model", Name: "sales-v3"}))
		Expect(in.Guarantee).To(Equal("pii-access"))
		Expect(string(in.Parameters)).To(Equal("{}"))
	})

	It("withdraws when the endpoint runs as another ServiceAccount", func() {
		fake.set("attestor/pii-access", true, "")
		recreateDeployment("someone-else")
		Expect(k8sClient.Create(ctx, newContract(contractNN.Name, deployNN.Name, "pii-access"))).To(Succeed())

		reconcileOnce()

		Expect(replicas()).To(Equal(int32(0)))
		cond := validCondition()
		Expect(cond.Status).To(Equal(metav1.ConditionFalse))
		Expect(cond.Reason).To(Equal(attestorv1alpha1.ReasonSubjectMismatch))
		Expect(cond.Message).To(ContainSubstring(`"someone-else"`))
		c := getContract()
		Expect(c.Status.Subject.Verified).To(BeFalse())
		Expect(c.Status.Guarantees).To(HaveLen(1))
		Expect(c.Status.Guarantees[0].Verified).To(BeTrue(), "policies still run and report")

		By("restoring once the endpoint runs as the subject again")
		recreateDeployment(testAgent)
		reconcileOnce()
		Expect(replicas()).To(Equal(int32(3)))
		Expect(validCondition().Status).To(Equal(metav1.ConditionTrue))
		Expect(getContract().Status.Subject.Reason).To(Equal(attestorv1alpha1.ReasonSubjectVerified))
	})

	It("withdraws when the subject's ServiceAccount does not exist", func() {
		fake.set("attestor/pii-access", true, "")
		recreateDeployment("ghost")
		c := newContract(contractNN.Name, deployNN.Name, "pii-access")
		c.Spec.Subject.ServiceAccountName = "ghost"
		Expect(k8sClient.Create(ctx, c)).To(Succeed())

		reconcileOnce()

		Expect(replicas()).To(Equal(int32(0)))
		Expect(validCondition().Reason).To(Equal(attestorv1alpha1.ReasonSubjectNotFound))
	})

	It("treats the default ServiceAccount as a real identity", func() {
		fake.set("attestor/pii-access", true, "")
		recreateDeployment("")
		Expect(k8sClient.Create(ctx, newContract(contractNN.Name, deployNN.Name, "pii-access"))).To(Succeed())

		reconcileOnce()

		cond := validCondition()
		Expect(cond.Reason).To(Equal(attestorv1alpha1.ReasonSubjectMismatch))
		Expect(cond.Message).To(ContainSubstring(`"default"`))
	})

	It("verifies the ServiceAccount encoded in a SPIFFE ID", func() {
		fake.set("attestor/pii-access", true, "")
		c := newContract(contractNN.Name, deployNN.Name, "pii-access")
		c.Spec.Subject = attestorv1alpha1.Subject{ID: testSPIFFEID}
		Expect(k8sClient.Create(ctx, c)).To(Succeed())

		reconcileOnce()

		Expect(replicas()).To(Equal(int32(3)))
		Expect(validCondition().Status).To(Equal(metav1.ConditionTrue))
		Expect(getContract().Status.Subject.Reason).To(Equal(attestorv1alpha1.ReasonSubjectVerified))

		By("withdrawing when the endpoint runs as another ServiceAccount")
		recreateDeployment("someone-else")
		reconcileOnce()
		Expect(replicas()).To(Equal(int32(0)))
		Expect(validCondition().Reason).To(Equal(attestorv1alpha1.ReasonSubjectMismatch))
	})

	DescribeTable("withdraws when the subject cannot be trusted",
		func(subject attestorv1alpha1.Subject, reason string) {
			fake.set("attestor/pii-access", true, "")
			c := newContract(contractNN.Name, deployNN.Name, "pii-access")
			c.Spec.Subject = subject
			Expect(k8sClient.Create(ctx, c)).To(Succeed())

			reconcileOnce()

			Expect(replicas()).To(Equal(int32(0)))
			Expect(validCondition().Reason).To(Equal(reason))
			Expect(getContract().Status.Subject.Verified).To(BeFalse())
		},
		Entry("non-Kubernetes SPIFFE ID",
			attestorv1alpha1.Subject{ID: "spiffe://example.org/agent-07"},
			attestorv1alpha1.ReasonSubjectUnverifiable),
		Entry("not a SPIFFE ID",
			attestorv1alpha1.Subject{ID: "agent-07@example.org"},
			attestorv1alpha1.ReasonSubjectUnverifiable),
		Entry("SPIFFE ID from another namespace",
			attestorv1alpha1.Subject{ID: "spiffe://example.org/ns/other/sa/" + testAgent},
			attestorv1alpha1.ReasonSubjectMismatch),
		Entry("SPIFFE ID and serviceAccountName disagree",
			attestorv1alpha1.Subject{ServiceAccountName: testAgent, ID: "spiffe://example.org/ns/default/sa/other"},
			attestorv1alpha1.ReasonSubjectMismatch),
	)

	It("rejects a contract without a subject", func() {
		c := newContract(contractNN.Name, deployNN.Name, "pii-access")
		c.Spec.Subject = attestorv1alpha1.Subject{}
		err := k8sClient.Create(ctx, c)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected validation error, got %v", err)
	})

	It("rejects a subject with only empty identities", func() {
		c := newContract(contractNN.Name, deployNN.Name, "pii-access")
		c.Spec.Subject = attestorv1alpha1.Subject{}
		u, err := runtime.DefaultUnstructuredConverter.ToUnstructured(c)
		Expect(err).NotTo(HaveOccurred())
		obj := &unstructured.Unstructured{Object: u}
		obj.SetGroupVersionKind(attestorv1alpha1.GroupVersion.WithKind("AgentContract"))
		Expect(unstructured.SetNestedField(obj.Object, "", "spec", "subject", "serviceAccountName")).To(Succeed())
		err = k8sClient.Create(ctx, obj)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected validation error, got %v", err)
	})

	It("ignores contracts that no longer exist", func() {
		_, err := reconciler.Reconcile(ctx, reconcile.Request{
			NamespacedName: types.NamespacedName{Name: "gone", Namespace: namespace},
		})
		Expect(err).NotTo(HaveOccurred())
	})
})
