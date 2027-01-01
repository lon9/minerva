#!/usr/bin/env bash
# Opt-in: install the workload log stack (VictoriaLogs + the Fluent Bit
# log-collector, ADR-0079) on the dev cluster made by up.sh. Kept out of up.sh
# so the default cluster's start time and resource use do not change; run it
# only when working on workload logs (`minerva workloads logs`).
#
# Installs into the `monitoring` namespace, which is where workloadobs-admin
# looks for VictoriaLogs by default. Uses up.sh's dedicated kubeconfig.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../../.." && pwd)
# shellcheck source=versions.env
source "$ROOT/deploy/dev/cluster/versions.env"

CLUSTER=${DEV_CLUSTER_NAME:-minerva-dev}
STATE_DIR=${DEV_CLUSTER_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/minerva/dev-cluster}
export KUBECONFIG=${DEV_CLUSTER_KUBECONFIG:-$STATE_DIR/kubeconfig}
NAMESPACE=monitoring

for tool in kind kubectl helm; do
  command -v "$tool" >/dev/null || { echo "missing required tool: $tool" >&2; exit 1; }
done
kind get clusters 2>/dev/null | grep -qx "$CLUSTER" ||
  { echo "cluster $CLUSTER is not up; run \`make dev-cluster-up\` first" >&2; exit 1; }

kubectl get namespace "$NAMESPACE" >/dev/null 2>&1 || kubectl create namespace "$NAMESPACE"

helm upgrade --install victorialogs "$ROOT/deploy/helm/victorialogs" \
  --namespace "$NAMESPACE" \
  --set image.tag="$VICTORIALOGS_VERSION" \
  --set persistence.size=2Gi \
  --wait --timeout 180s

helm upgrade --install log-collector "$ROOT/deploy/helm/log-collector" \
  --namespace "$NAMESPACE" \
  --set image.tag="$FLUENT_BIT_VERSION" \
  --set victorialogs.host="victorialogs.$NAMESPACE.svc" \
  --wait --timeout 180s

# OPS-04: the Control Plane's own logs go to a separate VictoriaLogs, so tenant
# log queries (workloadobs-admin -> victorialogs) can never reach them and their
# retention and disk are independent. Same chart, different release names.
helm upgrade --install victorialogs-cp "$ROOT/deploy/helm/victorialogs" \
  --namespace "$NAMESPACE" \
  --set service.name=victorialogs-cp \
  --set 'networkPolicy.ingressFrom[0].podLabels.app=log-collector-cp' \
  --set 'networkPolicy.ingressFrom[1].podLabels.app=prometheus' \
  --set image.tag="$VICTORIALOGS_VERSION" \
  --set persistence.size=2Gi \
  --wait --timeout 180s

helm upgrade --install log-collector-cp "$ROOT/deploy/helm/log-collector" \
  --namespace "$NAMESPACE" \
  --set name=log-collector-cp \
  --set image.tag="$FLUENT_BIT_VERSION" \
  --set victorialogs.host="victorialogs-cp.$NAMESPACE.svc" \
  --set namespaceGlob='*' \
  --set 'excludeNamespaceGlobs={env-*,kube-system,local-path-storage}' \
  --wait --timeout 180s

cat <<EOF2

workload log stack and Control Plane log stack (victorialogs-cp) ready in namespace $NAMESPACE.
  start workloadobs-admin: goreman start \$(DEV_PROCS) workloadobs-admin (KUBECONFIG=$KUBECONFIG)
EOF2
