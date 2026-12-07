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
	const spec = "spec"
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
		{"serviceAccountName", podSpec(map[string]any{"serviceAccountName": testAgent}), testAgent, true},
		{"deprecated serviceAccount", podSpec(map[string]any{"serviceAccount": "legacy"}), "legacy", true},
		{"name wins over alias", podSpec(map[string]any{"serviceAccountName": "a", "serviceAccount": "b"}), "a", true},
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
