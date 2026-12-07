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
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestTemplateServiceAccount(t *testing.T) {
	const (
		spec   = "spec"
		saName = "serviceAccountName"
	)
	podSpec := func(fields map[string]any) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			spec: map[string]any{"template": map[string]any{spec: fields}},
		}}
	}
	cases := []struct {
		name   string
		obj    *unstructured.Unstructured
		want   string
		wantOK bool
	}{
		{saName, podSpec(map[string]any{saName: testAgent}), testAgent, true},
		{"deprecated serviceAccount", podSpec(map[string]any{"serviceAccount": "legacy"}), "legacy", true},
		{"name wins over alias", podSpec(map[string]any{saName: "a", "serviceAccount": "b"}), "a", true},
		{"unset means default", podSpec(map[string]any{}), "default", true},
		{"no pod template", &unstructured.Unstructured{Object: map[string]any{spec: map[string]any{}}}, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := templateServiceAccount(tc.obj)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("templateServiceAccount() = %q, %v; want %q, %v", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestParseSPIFFEID(t *testing.T) {
	cases := []struct {
		id     string
		ns, sa string
		ok     bool
	}{
		{"spiffe://example.org/ns/team-a/sa/agent-07", "team-a", testAgent, true},
		{"spiffe://cluster.local/ns/team-b/sa/reader", "team-b", "reader", true},
		{"spiffe://example.org/agent-07", "", "", false},
		{"spiffe://example.org/ns/team-a/sa/agent-07/extra", "", "", false},
		{"spiffe://example.org/ns//sa/agent-07", "", "", false},
		{"spiffe:///ns/team-a/sa/agent-07", "", "", false},
		{"spiffe://example.org/sa/agent-07/ns/team-a", "", "", false},
		{"https://example.org/ns/team-a/sa/agent-07", "", "", false},
		{"", "", "", false},
	}
	for _, tc := range cases {
		ns, sa, ok := parseSPIFFEID(tc.id)
		if ns != tc.ns || sa != tc.sa || ok != tc.ok {
			t.Errorf("parseSPIFFEID(%q) = %q, %q, %v; want %q, %q, %v", tc.id, ns, sa, ok, tc.ns, tc.sa, tc.ok)
		}
	}
}
