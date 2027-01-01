#!/usr/bin/env bash
# Opt-in: install kube-state-metrics (the chart's own values, so the label allowlist
# is the production one) on the dev cluster made by up.sh. Together with the
# Prometheus release up.sh already installs (stack.sh infra, which carries
# deploy/helm/prometheus/rules/project-usage-rules.yml) it is what the per-Project
# compute usage rules (ADR-0123) are checked against in
# e2e/devcluster/usage_rules_test.go; run it only when working on Metering.
#
# kube-state-metrics goes to kube-system, which is the Namespace the Prometheus
# chart's default scrape target and the e2e expect. Do not upgrade the `prometheus`
# release here: up.sh owns it, and a helm upgrade with the chart defaults would drop
# its stack-values and cannot shrink its PVC. Uses up.sh's dedicated kubeconfig.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../../.." && pwd)

CLUSTER=${DEV_CLUSTER_NAME:-minerva-dev}
STATE_DIR=${DEV_CLUSTER_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/minerva/dev-cluster}
export KUBECONFIG=${DEV_CLUSTER_KUBECONFIG:-$STATE_DIR/kubeconfig}

for tool in kind kubectl helm; do
  command -v "$tool" >/dev/null || { echo "missing required tool: $tool" >&2; exit 1; }
done
kind get clusters 2>/dev/null | grep -qx "$CLUSTER" ||
  { echo "cluster $CLUSTER is not up; run \`make dev-cluster-up\` first" >&2; exit 1; }

helm dependency build "$ROOT/deploy/helm/kube-state-metrics" >/dev/null
helm upgrade --install kube-state-metrics "$ROOT/deploy/helm/kube-state-metrics" \
  --namespace kube-system --wait --timeout 180s

cat <<EOF2

usage metrics stack ready (kube-state-metrics in kube-system; Prometheus in monitoring comes from up.sh).
  verify the rules: make test-dev-cluster (e2e/devcluster/usage_rules_test.go)
EOF2
