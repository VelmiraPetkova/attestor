#!/usr/bin/env bash
# reset.sh — happy-path reset for Step 1.5
# NOTE: /restore step (POST to policy-verifier /restore) is NOT here yet.
# /restore and /break endpoints are Step 2.1. Pul reset.sh with /restore comes then.
#
# WARNING: Stop the controller before running (pkill -f exe/main, NOT kill <go_run_pid>).
#          After this script completes, restart it with:
#            POLICY_VERIFIER_URL=http://localhost:18081/verify \
#            go run ./cmd/main.go --metrics-bind-address=0 \
#              --health-probe-bind-address=:18082 --leader-elect=false
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DEPLOY="$SCRIPT_DIR/deploy"

echo "=== reset: deleting AgentContract demo ==="
kubectl delete agentcontract demo --ignore-not-found

echo "=== reset: waiting for mcp-server Deployment to be removed ==="
# OwnerReference cascade: deleting AgentContract deletes owned Deployment
kubectl wait --for=delete deployment/mcp-server --timeout=30s 2>/dev/null || true

echo "=== reset: applying sample-contract ==="
kubectl apply -f "$DEPLOY/sample-contract.yaml"

echo "=== reset: done — waiting for ContractValid=True ==="
kubectl wait agentcontract/demo \
  --for=condition=ContractValid=True \
  --timeout=30s

echo "=== reset: ContractValid=True reached ==="
