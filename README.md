# Attestor

A Kubernetes controller that treats an autonomous agent's capability as a contract: the capability endpoint exists only while the contract is verifiably valid.

The control loop maintains a bidirectional equivalence at all times:

```
ContractValid = True   ⟺   capability endpoint is serving
ContractValid = False  ⟺   capability endpoint is withdrawn
```

When a policy guarantee becomes unverifiable, the controller withdraws the endpoint — with no `kubectl apply` to the `AgentContract`.

## Repository layout

| Path | Contents |
|---|---|
| `operator/` | Kubebuilder project — `AgentContract` CRD + reconcile controller |
| `policy-verifier/` | Minimal HTTP service: `GET /verify` (stub; `POST /break` and `/restore` in Phase 2) |
| `mcp-server/` | Minimal MCP server — `semantic_query` tool over DuckDB |
| `agent-client/` | Thin MCP poll client — shows live endpoint state every 3 s |
| `model/` | Synthetic sales data + concept→SQL mapping |
| `deploy/` | Kubernetes manifests |
| `demo/` | Demo scripts (watch, break, restore, reset) |

## Status

Prototype / conference demo. Phase 1 (happy path) complete. Phase 2 (fail-closed cycle) not yet started.

## License

Apache 2.0 — copyright 2026 Velmira Georgieva. See [LICENSE](LICENSE).
