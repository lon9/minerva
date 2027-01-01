#!/usr/bin/env bash
# Opt-in: install the CloudNativePG operator and the Barman Cloud plugin
# (ADR-0116, ADR-0118) on the dev cluster made by up.sh, for Database Service
# (`make dev FEATURES=database`). Kept out of up.sh so the default cluster's start time
# and resource use do not change.
#
# Host-run (goreman) path only. The Helm stack (`make dev-stack-up`) installs the
# same two charts itself from stack-values/releases.tsv; do not run both on one cluster.
#
# Installs both into cnpg-system, the Orchestrator's default
# PLATFORM_DATABASE_OPERATOR_NAMESPACE. cert-manager (installed by up.sh) must
# be ready first: the operator and the plugin authenticate each other with its
# certificates. Uses up.sh's dedicated kubeconfig.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../../.." && pwd)
# shellcheck source=versions.env
source "$ROOT/deploy/dev/cluster/versions.env"

CLUSTER=${DEV_CLUSTER_NAME:-minerva-dev}
STATE_DIR=${DEV_CLUSTER_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/minerva/dev-cluster}
export KUBECONFIG=${DEV_CLUSTER_KUBECONFIG:-$STATE_DIR/kubeconfig}
NAMESPACE=cnpg-system

for tool in kind kubectl helm; do
  command -v "$tool" >/dev/null || { echo "missing required tool: $tool" >&2; exit 1; }
done
kind get clusters 2>/dev/null | grep -qx "$CLUSTER" ||
  { echo "cluster $CLUSTER is not up; run \`make dev-cluster-up\` first" >&2; exit 1; }

# The upstream charts are vendored into charts/ (not committed), as for flagger.
helm repo add cnpg https://cloudnative-pg.github.io/charts >/dev/null 2>&1 || true
helm repo update cnpg >/dev/null
for chart in cloudnative-pg plugin-barman-cloud; do
  helm dependency build "$ROOT/deploy/helm/$chart" >/dev/null
done

kubectl get namespace "$NAMESPACE" >/dev/null 2>&1 || kubectl create namespace "$NAMESPACE"

kubectl -n cert-manager rollout status deploy/cert-manager-webhook --timeout=120s

# The Phase 0 spikes (scripts/spike/database) installed the upstream charts
# directly as releases `cnpg` and `barman`. Their resources clash with the
# wrapper charts below, so drop them first. Helm keeps the CRDs (resource
# policy) still owned by the old release, so hand those to the new releases
# instead of deleting them. Refuse if a Cluster still exists: removing the operator would orphan it.
for legacy in barman cnpg; do
  if helm status "$legacy" --namespace "$NAMESPACE" >/dev/null 2>&1; then
    if [ -n "$(kubectl get clusters.postgresql.cnpg.io -A -o name 2>/dev/null)" ]; then
      echo "spike release $legacy is installed and Clusters exist; delete them before running this" >&2
      exit 1
    fi
    helm uninstall "$legacy" --namespace "$NAMESPACE" --wait
  fi
done
adopt_crds() { # <old release> <new release>
  # grep exits 1 on a fresh cluster with no such CRDs yet; that is not an error.
  { kubectl get crd -o name | grep -E '\.(postgresql\.cnpg\.io|barmancloud\.cnpg\.io)$' || true; } | while read -r crd; do
    [ "$(kubectl get "$crd" -o jsonpath='{.metadata.annotations.meta\.helm\.sh/release-name}')" = "$1" ] || continue
    kubectl annotate "$crd" --overwrite "meta.helm.sh/release-name=$2" "meta.helm.sh/release-namespace=$NAMESPACE"
  done
}
adopt_crds cnpg cloudnative-pg
adopt_crds barman plugin-barman-cloud

helm upgrade --install cloudnative-pg "$ROOT/deploy/helm/cloudnative-pg" \
  --namespace "$NAMESPACE" --wait --timeout 180s

helm upgrade --install plugin-barman-cloud "$ROOT/deploy/helm/plugin-barman-cloud" \
  --namespace "$NAMESPACE" --wait --timeout 180s

cat <<EOF2

CloudNativePG operator and Barman Cloud plugin ready in namespace $NAMESPACE.
  make dev FEATURES=database (it sets PLATFORM_DATABASE_ENABLED=true), then rerun \`make dev-bootstrap\` once up
EOF2
