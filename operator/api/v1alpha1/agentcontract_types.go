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

package v1alpha1

import (
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// ConditionContractValid is True only while every guarantee of the contract is verified
// and the endpoint is serving.
const ConditionContractValid = "ContractValid"

// Reasons used on the ContractValid condition and on guarantee results.
const (
	ReasonAllGuaranteesVerified = "AllGuaranteesVerified"
	ReasonPolicyDenied          = "PolicyDenied"
	ReasonPolicyUnverifiable    = "PolicyUnverifiable"
	ReasonEndpointNotFound      = "EndpointNotFound"
	ReasonPolicyVerified        = "PolicyVerified"

	// ReasonSubjectVerified means the endpoint runs as the subject's ServiceAccount.
	ReasonSubjectVerified = "SubjectVerified"
	// ReasonSubjectNotFound means the subject's ServiceAccount does not exist.
	ReasonSubjectNotFound = "SubjectNotFound"
	// ReasonSubjectMismatch means the endpoint runs as a different ServiceAccount.
	ReasonSubjectMismatch = "SubjectMismatch"
	// ReasonSubjectUnverifiable means the endpoint's identity could not be read, or
	// subject.id is not a Kubernetes SPIFFE ID.
	ReasonSubjectUnverifiable = "SubjectUnverifiable"
)

// AgentContractSpec describes what an agent may do and which guarantees must hold
// for its capability endpoint to stay available.
type AgentContractSpec struct {
	// Subject identifies the agent bound by this contract.
	// +required
	Subject Subject `json:"subject"`

	// EndpointRef points to the workload that serves the agent's capability.
	// It must expose the /scale subresource. It is withdrawn (scaled to 0) when any
	// guarantee is denied or cannot be verified.
	// +required
	EndpointRef EndpointRef `json:"endpointRef"`

	// Capabilities the agent is granted, e.g. "semantic-query".
	// +optional
	// +listType=set
	Capabilities []string `json:"capabilities,omitempty"`

	// Resources the agent may access.
	// +optional
	Resources []ResourceRef `json:"resources,omitempty"`

	// Parameters is free-form data passed unchanged to every policy evaluation.
	// +optional
	// +kubebuilder:pruning:PreserveUnknownFields
	// +kubebuilder:validation:Schemaless
	// +kubebuilder:validation:Type=object
	Parameters *apiextensionsv1.JSON `json:"parameters,omitempty"`

	// Guarantees that must all be verified for the contract to be valid.
	// +required
	// +kubebuilder:validation:MinItems=1
	// +listType=map
	// +listMapKey=name
	Guarantees []Guarantee `json:"guarantees"`

	// Verification tunes how often and how long policies are evaluated.
	// +optional
	Verification Verification `json:"verification,omitzero"`
}

// Subject identifies an agent. At least one field must be set.
// +kubebuilder:validation:XValidation:rule="has(self.serviceAccountName) || has(self.id)",message="one of serviceAccountName or id is required"
type Subject struct {
	// ServiceAccountName is the agent's ServiceAccount in the contract's namespace.
	// +optional
	// +kubebuilder:validation:MinLength=1
	ServiceAccountName string `json:"serviceAccountName,omitempty"`

	// ID is a SPIFFE ID in the Kubernetes format
	// spiffe://<trust-domain>/ns/<namespace>/sa/<serviceaccount>.
	// Attestor verifies the namespace and ServiceAccount it encodes; IDs in any
	// other format cannot be verified and withdraw the endpoint.
	// +optional
	// +kubebuilder:validation:MinLength=1
	ID string `json:"id,omitempty"`
}

// EndpointRef references a scalable resource in the contract's namespace.
type EndpointRef struct {
	// APIVersion of the referenced resource, e.g. "apps/v1".
	// +required
	// +kubebuilder:validation:MinLength=1
	APIVersion string `json:"apiVersion"`

	// Kind of the referenced resource, e.g. "Deployment".
	// +required
	// +kubebuilder:validation:MinLength=1
	Kind string `json:"kind"`

	// Name of the referenced resource.
	// +required
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
}

// ResourceRef names a resource the agent may access.
type ResourceRef struct {
	// Type of the resource, e.g. "semantic-model", "database", "bucket".
	// +required
	// +kubebuilder:validation:MinLength=1
	Type string `json:"type"`

	// Name of the resource.
	// +required
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
}

// Guarantee is a named policy that must allow the contract.
type Guarantee struct {
	// Name identifies the guarantee within the contract, e.g. "pii-access".
	// +required
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// Policy is the policy path evaluated for this guarantee.
	// For OPA this is the package path, e.g. "attestor/pii_access".
	// +required
	// +kubebuilder:validation:MinLength=1
	Policy string `json:"policy"`
}

// Verification configures policy evaluation.
type Verification struct {
	// Interval between verifications. Defaults to 10s.
	// +optional
	Interval *metav1.Duration `json:"interval,omitempty"`

	// Timeout for a single policy evaluation. Defaults to 500ms.
	// +optional
	Timeout *metav1.Duration `json:"timeout,omitempty"`
}

// AgentContractStatus is the observed state of an AgentContract.
type AgentContractStatus struct {
	// ObservedGeneration is the spec generation the status reflects.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// Subject reports whether the endpoint actually runs as the contract's subject.
	// +optional
	Subject SubjectStatus `json:"subject,omitzero"`

	// Endpoint reports the state of the referenced endpoint.
	// +optional
	Endpoint EndpointStatus `json:"endpoint,omitzero"`

	// Guarantees holds the latest result per guarantee.
	// +optional
	// +listType=map
	// +listMapKey=name
	Guarantees []GuaranteeStatus `json:"guarantees,omitempty"`
}

// SubjectStatus is the latest result of the identity check.
type SubjectStatus struct {
	// Verified is true when the endpoint runs as the subject.
	Verified bool `json:"verified"`

	// Reason is a CamelCase reason, e.g. SubjectMismatch.
	// +optional
	Reason string `json:"reason,omitempty"`

	// Message is a human-readable explanation.
	// +optional
	Message string `json:"message,omitempty"`

	// LastChecked is when the identity was last checked.
	// +optional
	LastChecked metav1.Time `json:"lastChecked,omitzero"`
}

// EndpointStatus reports whether the endpoint is withdrawn.
type EndpointStatus struct {
	// Withdrawn is true while the endpoint is scaled to 0 by Attestor.
	// +optional
	Withdrawn bool `json:"withdrawn,omitempty"`

	// OriginalReplicas is the replica count restored when the contract becomes valid again.
	// +optional
	OriginalReplicas *int32 `json:"originalReplicas,omitempty"`
}

// GuaranteeStatus is the latest verification result of one guarantee.
type GuaranteeStatus struct {
	// Name of the guarantee.
	// +required
	Name string `json:"name"`

	// Verified is true when the policy allowed the contract.
	Verified bool `json:"verified"`

	// Reason is a CamelCase reason, e.g. PolicyDenied.
	// +optional
	Reason string `json:"reason,omitempty"`

	// Message is a human-readable explanation.
	// +optional
	Message string `json:"message,omitempty"`

	// LastChecked is when the guarantee was last evaluated.
	// +optional
	LastChecked metav1.Time `json:"lastChecked,omitzero"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Subject",type=string,JSONPath=".spec.subject.serviceAccountName"
// +kubebuilder:printcolumn:name="Endpoint",type=string,JSONPath=".spec.endpointRef.name"
// +kubebuilder:printcolumn:name="Valid",type=string,JSONPath=".status.conditions[?(@.type=='ContractValid')].status"
// +kubebuilder:printcolumn:name="Reason",type=string,JSONPath=".status.conditions[?(@.type=='ContractValid')].reason"
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=".metadata.creationTimestamp"

// AgentContract is the Schema for the agentcontracts API
type AgentContract struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`
	// +required
	Spec AgentContractSpec `json:"spec"`
	// +optional
	Status AgentContractStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// AgentContractList contains a list of AgentContract
type AgentContractList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []AgentContract `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &AgentContract{}, &AgentContractList{})
		return nil
	})
}
