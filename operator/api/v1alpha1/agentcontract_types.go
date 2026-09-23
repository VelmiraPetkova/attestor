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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

const ConditionContractValid = "ContractValid"

type AgentContractSpec struct {
	Subject      string      `json:"subject"`
	Capabilities []string    `json:"capabilities"`
	Data         DataRef     `json:"data"`
	Guarantees   []Guarantee `json:"guarantees"`
}

type DataRef struct {
	SemanticModel string `json:"semanticModel"`
}

type Guarantee struct {
	Policy string `json:"policy"`
}

type AgentContractStatus struct {
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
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
