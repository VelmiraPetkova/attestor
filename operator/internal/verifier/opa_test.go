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
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func testInput() Input {
	return Input{
		Contract:     ContractMeta{Name: "c", Namespace: "ns", Generation: 1},
		Subject:      Subject{ServiceAccountName: "agent-07"},
		Endpoint:     Endpoint{APIVersion: "apps/v1", Kind: "Deployment", Name: "mcp"},
		Capabilities: []string{"semantic-query"},
		Resources:    []Resource{{Type: "semantic-model", Name: "sales-v3"}},
		Parameters:   json.RawMessage(`{}`),
		Guarantee:    "pii-access",
	}
}

func TestOPAVerify(t *testing.T) {
	cases := []struct {
		name           string
		status         int
		body           string
		delay          time.Duration
		wantAllow      bool
		wantReason     string
		wantUnverified bool
	}{
		{name: "allow", status: 200, body: `{"result":{"allow":true}}`, wantAllow: true},
		{name: "deny with reason", status: 200, body: `{"result":{"allow":false,"reason":"no PII"}}`,
			wantReason: "no PII"},
		{name: "undefined policy", status: 200, body: `{}`, wantUnverified: true},
		{name: "missing allow", status: 200, body: `{"result":{"reason":"x"}}`, wantUnverified: true},
		{name: "server error", status: 500, body: `{}`, wantUnverified: true},
		{name: "malformed body", status: 200, body: `not json`, wantUnverified: true},
		{name: "timeout", status: 200, body: `{"result":{"allow":true}}`, delay: 200 * time.Millisecond,
			wantUnverified: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath string
			var gotInput opaRequest
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				_ = json.NewDecoder(r.Body).Decode(&gotInput)
				if tc.delay > 0 {
					time.Sleep(tc.delay)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()

			d, err := NewOPA(srv.URL+"/").Verify(ctx, "attestor/pii_access", testInput())

			if tc.wantUnverified {
				if !errors.Is(err, ErrUnverifiable) {
					t.Fatalf("expected ErrUnverifiable, got decision=%+v err=%v", d, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if d.Allow != tc.wantAllow || d.Reason != tc.wantReason {
				t.Fatalf("got %+v, want allow=%v reason=%q", d, tc.wantAllow, tc.wantReason)
			}
			if gotPath != "/v1/data/attestor/pii_access" {
				t.Fatalf("unexpected path %q", gotPath)
			}
			if gotInput.Input.Subject.ServiceAccountName != "agent-07" || gotInput.Input.Guarantee != "pii-access" {
				t.Fatalf("input not forwarded: %+v", gotInput.Input)
			}
		})
	}
}

func TestOPAUnreachable(t *testing.T) {
	_, err := NewOPA("http://127.0.0.1:1").Verify(context.Background(), "a/b", testInput())
	if !errors.Is(err, ErrUnverifiable) {
		t.Fatalf("expected ErrUnverifiable, got %v", err)
	}
}

func TestDataURL(t *testing.T) {
	o := NewOPA("http://opa:8181")
	cases := map[string]string{
		"attestor/pii_access":   "http://opa:8181/v1/data/attestor/pii_access",
		"attestor.pii_access":   "http://opa:8181/v1/data/attestor/pii_access",
		"/attestor/pii_access/": "http://opa:8181/v1/data/attestor/pii_access",
	}
	for in, want := range cases {
		got, err := o.dataURL(in)
		if err != nil || got != want {
			t.Errorf("dataURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "/", "a//b"} {
		if _, err := o.dataURL(bad); err == nil {
			t.Errorf("dataURL(%q) expected error", bad)
		}
	}
}
