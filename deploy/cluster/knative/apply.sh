#!/usr/bin/env bash
# Installs Knative Serving (serving-core only) on a workload cluster and applies
# the FaaS settings in this directory (ADR-0108). Idempotent. Needs kubectl
# pointed at the workload cluster. Knative's networking layer is deliberately not
# installed: the FunctionReconciler generates the Traefik IngressRoutes itself.
#
# The ConfigMaps are applied server-side with their own field manager so that
# only the keys listed here are owned; the upstream _example documentation key
# and every other setting stay at the Knative default.
#
#   KNATIVE_REPLICAS   Pods of each component (default 1, upstream's). With one, a lost node stops every
#                      Function, also the running ones, until its Pods start elsewhere (6 minutes and more):
#                      the activator refuses requests without an autoscaler. Use 2 on several nodes.
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=../../dev/cluster/versions.env
source "$HERE/../../dev/cluster/versions.env"
BASE=https://github.com/knative/serving/releases/download/$KNATIVE_VERSION

kubectl apply -f "$BASE/serving-crds.yaml"
kubectl wait --for=condition=Established crd/configurations.serving.knative.dev --timeout=60s
kubectl apply -f "$BASE/serving-core.yaml"
kubectl apply --server-side --force-conflicts --field-manager=minerva-faas \
  -f "$HERE/config-features.yaml" \
  -f "$HERE/config-autoscaler.yaml" \
  -f "$HERE/config-observability.yaml"
kubectl apply -f "$HERE/networkpolicy.yaml"
replicas=${KNATIVE_REPLICAS:-1}
[[ $replicas =~ ^[1-9]$ ]] || { echo "KNATIVE_REPLICAS: want 1 to 9, got $replicas" >&2; exit 1; }
if [ "$replicas" -gt 1 ]; then
  # The upstream HPAs own the replicas of these two. Their budgets (80%) would let no Pod of two go,
  # and a node could never be drained.
  for name in activator webhook; do
    kubectl -n knative-serving patch hpa "$name" --type merge -p "{\"spec\":{\"minReplicas\":$replicas}}"
    kubectl -n knative-serving patch pdb "$name-pdb" --type merge -p "{\"spec\":{\"minAvailable\":$((replicas - 1))}}"
  done
  # Leader-elected; both upstream Deployments leave their replicas unset.
  kubectl -n knative-serving scale deploy autoscaler controller --replicas="$replicas"
fi
kubectl -n knative-serving rollout status deploy --timeout=240s
