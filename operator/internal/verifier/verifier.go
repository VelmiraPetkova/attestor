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

// Package verifier evaluates the guarantees of an AgentContract against a policy engine.
package verifier

import (
	"context"
	"encoding/json"
	"errors"
)

// ErrUnverifiable marks a result that could not be obtained: the policy engine was
// unreachable, timed out, answered with an error, or the policy is not loaded.
// Callers must treat it as a failure (fail-closed), never as an allow.
var ErrUnverifiable = errors.New("policy unverifiable")

// Input is the document sent to the policy engine for every guarantee.
// Its JSON shape is the contract between Attestor and policy authors.
type Input struct {
	Contract     ContractMeta    `json:"contract"`
	Subject      Subject         `json:"subject"`
	Endpoint     Endpoint        `json:"endpoint"`
	Capabilities []string        `json:"capabilities"`
	Resources    []Resource      `json:"resources"`
	Parameters   json.RawMessage `json:"parameters"`
	Guarantee    string          `json:"guarantee"`
}

// ContractMeta identifies the contract being evaluated.
type ContractMeta struct {
	Name       string `json:"name"`
	Namespace  string `json:"namespace"`
	Generation int64  `json:"generation"`
}

// Subject identifies the agent.
type Subject struct {
	ServiceAccountName string `json:"serviceAccountName,omitempty"`
	ID                 string `json:"id,omitempty"`
}

// Endpoint identifies the capability endpoint.
type Endpoint struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
}

// Resource is a resource the agent may access.
type Resource struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

// Decision is the answer of a policy for one guarantee.
type Decision struct {
	Allow  bool
	Reason string
}

// Verifier evaluates one policy against an input.
// It returns an error wrapping ErrUnverifiable when no trustworthy decision exists.
type Verifier interface {
	Verify(ctx context.Context, policy string, input Input) (Decision, error)
}
