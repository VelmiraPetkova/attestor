# AgentContract API — v1alpha1 (generic controller)

Status: **Draft** · Author: Velmira Georgieva

## Goal

Attestor must work for any agent capability endpoint, not only for the conference
demo. The controller therefore **references** an existing workload instead of creating
one, asks a **pluggable policy engine** (OPA first) whether every guarantee of the
contract holds, and withdraws the endpoint (fail-closed) when any guarantee is denied
or cannot be verified.

```
ContractValid = True   ⟺   endpoint is serving (original replicas restored)
ContractValid = False  ⟺   endpoint is withdrawn (scaled to 0)
```

## Non-goals (for now)

- Per-request enforcement. That belongs to a gateway/sidecar on the data plane
  (OPA, agentgateway, …). Attestor works on the control plane.
- Network-level withdrawal (NetworkPolicy / HTTPRoute removal). Planned as a second
  withdrawal strategy.
- Policy engines other than OPA. The `Verifier` interface allows adding them later.

## API

```yaml
apiVersion: attestor.io/v1alpha1
kind: AgentContract
metadata:
  name: sales-agent
  namespace: team-a
spec:
  subject:                       # at least one of the two is required
    serviceAccountName: agent-07 # Kubernetes identity in the contract's namespace
    id: spiffe://example.org/ns/team-a/sa/agent-07   # Kubernetes SPIFFE ID (ns/<namespace>/sa/<name>)
  endpointRef:                   # the capability that is withdrawn on violation
    apiVersion: apps/v1          # any resource with a /scale subresource
    kind: Deployment
    name: sales-mcp
  capabilities: [semantic-query]
  resources:
    - type: semantic-model
      name: sales-v3
  parameters: {}                 # free-form data passed to every policy
  guarantees:
    - name: pii-access
      policy: attestor/pii_access      # OPA package path (data.attestor.pii_access)
    - name: data-freshness
      policy: attestor/data_freshness
  verification:
    interval: 10s                # default 10s
    timeout: 500ms               # default 500ms, per policy evaluation
status:
  observedGeneration: 3
  conditions:
    - type: ContractValid        # True only if every guarantee is verified
      status: "False"
      reason: PolicyDenied       # AllGuaranteesVerified | PolicyDenied | PolicyUnverifiable | EndpointNotFound | Subject*
  subject:
    verified: true
    reason: SubjectVerified    # SubjectNotFound | SubjectMismatch | SubjectUnverifiable
    message: endpoint runs as ServiceAccount "agent-07"
  endpoint:
    withdrawn: true
    originalReplicas: 3
  guarantees:
    - name: pii-access
      verified: false
      reason: PolicyDenied
      message: "subject agent-07 may not read PII from sales-v3"
      lastChecked: "2026-12-04T10:00:00Z"
```

### Decisions

1. **`endpointRef` + `/scale`.** Works with any scalable resource (Deployment,
   StatefulSet, custom resources with a scale subresource). The controller creates
   nothing and sets **no owner reference** on the target, so deleting a contract never
   deletes someone else's workload.
2. **Restore to the original size.** Before withdrawing, the controller records the
   current replica count in `status.endpoint.originalReplicas` and restores exactly
   that number. If it is unknown (e.g. status was lost), it restores to 1.
3. **Subject = ServiceAccount and/or free-form ID.** `serviceAccountName` binds the
   contract to a Kubernetes identity; `id` leaves room for SPIFFE IDs or external
   identities. At least one is required (CEL validation).
4. **Generic data model.** The demo-specific `data.semanticModel` is replaced by
   `resources` (typed references) and `parameters` (free-form object).
5. **One aggregate condition.** Condition types must be a fixed set, so per-guarantee
   results live in `status.guarantees`, and `ContractValid` is the AND of all of them.
6. **Events only on transitions.** No event spam every reconcile.
7. **OPA location is operator configuration** (`--opa-url`), not part of each contract.
   A `PolicyProvider` CRD can be introduced once more than one engine exists.
8. **Breaking change within v1alpha1.** The project is a prototype without external
   users; no conversion webhook.

## Subject identity check

A contract is only meaningful if the endpoint really runs as the agent it names.
Before trusting the policy results, Attestor resolves the subject to **one
ServiceAccount** and checks that the endpoint runs as it.

**Resolving the subject**

| Subject | Resolves to | Failure reason |
|---|---|---|
| `serviceAccountName` only | that ServiceAccount | — |
| `id` only | the ServiceAccount encoded in the SPIFFE ID | `SubjectUnverifiable` if the ID is not in the Kubernetes format; `SubjectMismatch` if its namespace is not the contract's |
| both | the same ServiceAccount, if they agree | `SubjectMismatch` if they name different ServiceAccounts |

The Kubernetes SPIFFE format is `spiffe://<trust-domain>/ns/<namespace>/sa/<serviceaccount>`,
used by SPIRE's default template and by Istio. IDs in any other format cannot be
verified by Attestor, so they withdraw the endpoint: a subject that was not checked
never counts as verified. The policies only see the ID written in the contract, so
they cannot verify it either.

**Checking the endpoint**

| Check | Failure reason |
|---|---|
| the ServiceAccount exists in the contract's namespace | `SubjectNotFound` |
| the endpoint's pod template (`spec.template.spec`) runs as it; an unset value counts as `default` | `SubjectMismatch` |
| the endpoint can be read and has a pod template | `SubjectUnverifiable` |

**Not covered yet:** checking the trust domain, and SPIFFE IDs in custom formats
(SPIRE `ClusterSPIFFEID` templates other than the default). Reading SPIRE's
registration entries would cover both.

Any failure withdraws the endpoint. The policies are still evaluated and reported in
`status.guarantees`, but the condition reason is the identity failure, because the
policies were evaluated for an agent that is not the one actually running.

The result is in `status.subject`. Reading the endpoint needs `get` on its kind; the
operator ships with RBAC for Deployments, StatefulSets and ReplicaSets. Other scalable
kinds report `SubjectUnverifiable` until RBAC for them is added.

## Policy contract (Attestor ⇄ OPA)

For every guarantee, Attestor sends:

```
POST {opa-url}/v1/data/{policy}
{
  "input": {
    "contract":     {"name": "...", "namespace": "...", "generation": 3},
    "subject":      {"serviceAccountName": "...", "id": "..."},
    "endpoint":     {"apiVersion": "apps/v1", "kind": "Deployment", "name": "..."},
    "capabilities": ["..."],
    "resources":    [{"type": "...", "name": "..."}],
    "parameters":   {},
    "guarantee":    "pii-access"
  }
}
```

The policy must return an object:

```json
{"result": {"allow": true, "reason": "optional explanation"}}
```

| OPA answer | Outcome |
|---|---|
| `allow: true` | guarantee verified |
| `allow: false` | `PolicyDenied` → withdraw |
| no `result` (package missing, bundle not loaded) | `PolicyUnverifiable` → withdraw |
| network error, timeout, non-200, malformed body | `PolicyUnverifiable` → withdraw |

External facts (e.g. how old the data is) are the policy's concern: OPA bundle data or
`http.send`. Attestor only supplies the contract.

## Example policy

See [`policies/examples`](../../policies/examples).
