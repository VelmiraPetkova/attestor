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

package verifier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// maxResponseBytes caps how much of an OPA answer is read.
const maxResponseBytes = 1 << 20

// OPA evaluates policies through the OPA REST Data API (POST /v1/data/{path}).
// The policy at {path} must evaluate to an object {"allow": bool, "reason": string}.
type OPA struct {
	// BaseURL of the OPA server, e.g. http://opa.opa-system:8181
	BaseURL string
	// Client is the HTTP client used for requests. Per-call timeouts come from ctx.
	Client *http.Client
}

// NewOPA returns an OPA verifier for baseURL.
func NewOPA(baseURL string) *OPA {
	return &OPA{BaseURL: strings.TrimRight(baseURL, "/"), Client: &http.Client{}}
}

type opaRequest struct {
	Input Input `json:"input"`
}

type opaResponse struct {
	Result *struct {
		Allow  *bool  `json:"allow"`
		Reason string `json:"reason"`
	} `json:"result"`
}

// Verify implements Verifier.
func (o *OPA) Verify(ctx context.Context, policy string, input Input) (Decision, error) {
	endpoint, err := o.dataURL(policy)
	if err != nil {
		return Decision{}, fmt.Errorf("%w: %w", ErrUnverifiable, err)
	}

	body, err := json.Marshal(opaRequest{Input: input})
	if err != nil {
		return Decision{}, fmt.Errorf("%w: encoding input: %w", ErrUnverifiable, err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return Decision{}, fmt.Errorf("%w: %w", ErrUnverifiable, err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := o.Client.Do(req)
	if err != nil {
		return Decision{}, fmt.Errorf("%w: opa unreachable: %w", ErrUnverifiable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return Decision{}, fmt.Errorf("%w: opa returned HTTP %d", ErrUnverifiable, resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return Decision{}, fmt.Errorf("%w: reading opa response: %w", ErrUnverifiable, err)
	}

	var out opaResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return Decision{}, fmt.Errorf("%w: malformed opa response: %w", ErrUnverifiable, err)
	}
	if out.Result == nil {
		return Decision{}, fmt.Errorf("%w: policy %q is undefined (not loaded?)", ErrUnverifiable, policy)
	}
	if out.Result.Allow == nil {
		return Decision{}, fmt.Errorf("%w: policy %q returned no \"allow\" field", ErrUnverifiable, policy)
	}

	return Decision{Allow: *out.Result.Allow, Reason: out.Result.Reason}, nil
}

// dataURL builds {BaseURL}/v1/data/{policy}, escaping each path segment.
func (o *OPA) dataURL(policy string) (string, error) {
	policy = strings.Trim(strings.ReplaceAll(policy, ".", "/"), "/")
	if policy == "" {
		return "", fmt.Errorf("empty policy path")
	}
	segments := strings.Split(policy, "/")
	for i, s := range segments {
		if s == "" {
			return "", fmt.Errorf("invalid policy path %q", policy)
		}
		segments[i] = url.PathEscape(s)
	}
	return o.BaseURL + "/v1/data/" + strings.Join(segments, "/"), nil
}
