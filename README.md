# Attestor

A Kubernetes controller that treats an autonomous agent's capability as a contract: the capability endpoint exists only while the contract is verifiably valid.

The control loop maintains a bidirectional equivalence at all times:

```
ContractValid = True   ⟺   capability endpoint is serving
ContractValid = False  ⟺   capability endpoint is withdrawn
```

When a policy guarantee becomes unverifiable, the controller withdraws the endpoint — with no `kubectl apply` to the `AgentContract`.

## How it works

An `AgentContract` names an agent (`subject`), the workload that serves its capability
(`endpointRef` — any resource with a `/scale` subresource), and the `guarantees` that must
hold. Every `verification.interval` (default 10s) the controller asks OPA to evaluate each
guarantee with the contract as input:

- the endpoint must run as the subject's ServiceAccount (checked by Attestor itself)
- all guarantees allowed → endpoint serves (restored to its original replica count)
- any guarantee denied, undefined, unreachable or timed out → endpoint scaled to 0 (fail-closed)

```yaml
apiVersion: attestor.io/v1alpha1
kind: AgentContract
metadata:
  name: sales-agent
spec:
  subject:
    serviceAccountName: agent-07
  endpointRef:
    apiVersion: apps/v1
    kind: Deployment
    name: sales-mcp
  resources:
    - type: semantic-model
      name: sales-v3
  guarantees:
    - name: pii-access
      policy: attestor/pii_access   # evaluated at OPA /v1/data/attestor/pii_access
```

The operator reads the OPA address from `--opa-url` (or `OPA_URL`). The full API and the
policy input/output contract are described in [docs/design/api-v1alpha1.md](docs/design/api-v1alpha1.md);
example policies live in [policies/examples](policies/examples).

## Repository layout

| Path | Contents |
|---|---|
| `operator/` | Kubebuilder project — `AgentContract` CRD + reconcile controller + OPA verifier |
| `policies/` | Example Rego policies for contract guarantees |
| `docs/` | Design documents |
| `policy-verifier/` | Legacy demo stub (superseded by OPA; moves to the demo repo) |
| `mcp-server/` | Minimal MCP server — `semantic_query` tool over DuckDB |
| `agent-client/` | Thin MCP poll client — shows live endpoint state every 3 s |
| `model/` | Synthetic sales data + concept→SQL mapping |
| `deploy/` | Kubernetes manifests |
| `demo/` | Demo scripts (watch, break, restore, reset) |

## Status

Prototype. The controller is generic (any scalable endpoint, OPA-backed guarantees).
The demo components (`mcp-server/`, `agent-client/`, `model/`, `deploy/`) will move to a
separate demo repository.

## License

Apache 2.0 — copyright 2026 Velmira Georgieva. See [LICENSE](LICENSE).
