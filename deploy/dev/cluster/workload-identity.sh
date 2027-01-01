#!/usr/bin/env bash
# Registers the dev clusters with Project Service (ADR-0097) by writing their list to a JSON file
# and PROJECT_ADMIN_CLUSTERS_FILE (its path) into .env, so Workload Identity (IAM Admin's token exchange and WorkloadIdentityBinding RPCs)
# knows which issuers' tokens to accept. Run by `make dev-cluster-up`; safe to rerun.
#
# The Platform cluster (minerva-dev) is always registered as "default". Further workload-only
# clusters (DEV_CLUSTER_ROLE=workload) are listed in DEV_WORKLOAD_CLUSTERS, space separated
# (e.g. "minerva-dev-wl2"); each gets the id with the "minerva-dev-" prefix removed ("wl2") and
# its own JWKS proxy port, 8119, 8120, ... in list order. Fill-first placement follows the order.
#
# An API server's JWKS endpoint needs credentials but jwks_url must be readable without them, so
# the Go services reach it through `kubectl proxy` (Procfile: k8s-oidc-proxy on 8118,
# k8s-oidc-proxy-extra for the others) which adds the kubeconfig's.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../../.." && pwd)
STATE_DIR=${DEV_CLUSTER_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/minerva/dev-cluster}
ENV_FILE=${ENV_FILE:-$ROOT/.env}
DEFAULT_CLUSTER=minerva-dev
BASE_PROXY_PORT=8118

# cluster_entry <kubeconfig> <id> <proxy port>: one element of the cluster list file.
cluster_entry() {
  local kubeconfig=$1 id=$2 port=$3 issuer api_server
  issuer=$(KUBECONFIG=$kubeconfig kubectl get --raw /.well-known/openid-configuration | sed -n 's/.*"issuer":"\([^"]*\)".*/\1/p')
  api_server=$(KUBECONFIG=$kubeconfig kubectl config view --minify -o jsonpath='{.clusters[0].cluster.server}')
  if [ -z "$issuer" ] || [ -z "$api_server" ]; then
    echo "could not read the OIDC issuer or API server URL of cluster $id ($kubeconfig)" >&2
    return 1
  fi
  printf '{"id":"%s","arch":"amd64","api_server_url":"%s","oidc_issuer":"%s","jwks_url":"http://localhost:%s/openid/v1/jwks"}' "$id" "$api_server" "$issuer" "$port"
}

entries=$(cluster_entry "${DEV_CLUSTER_KUBECONFIG:-$STATE_DIR/kubeconfig}" default "$BASE_PROXY_PORT")
port=$BASE_PROXY_PORT
for name in ${DEV_WORKLOAD_CLUSTERS:-}; do
  port=$((port + 1))
  id=${name#"$DEFAULT_CLUSTER"-}
  entries="$entries,$(cluster_entry "$STATE_DIR/kubeconfig-$name" "$id" "$port")"
done
clusters="[$entries]"

CLUSTERS_FILE=${PROJECT_ADMIN_CLUSTERS_FILE_PATH:-$STATE_DIR/project-admin-clusters.json}
mkdir -p "$(dirname "$CLUSTERS_FILE")"
printf '%s\n' "$clusters" >"$CLUSTERS_FILE"

if [ -f "$ENV_FILE" ]; then
  if grep -q "^PROJECT_ADMIN_CLUSTERS_FILE=" "$ENV_FILE"; then
    sed -i.bak "s|^PROJECT_ADMIN_CLUSTERS_FILE=.*|PROJECT_ADMIN_CLUSTERS_FILE=${CLUSTERS_FILE}|" "$ENV_FILE" && rm -f "$ENV_FILE.bak"
  else
    printf 'PROJECT_ADMIN_CLUSTERS_FILE=%s\n' "$CLUSTERS_FILE" >>"$ENV_FILE"
  fi
  echo "clusters written to $CLUSTERS_FILE (project-admin reads the file again within a minute, no restart needed)"
  # A cluster other than "default" registers as STANDBY and takes no Project yet (ADR-0146).
  [ -z "${DEV_WORKLOAD_CLUSTERS:-}" ] || echo "to place Projects on the others, record-verification and set-state ACTIVE each (docs/guides/RUNBOOK.md \"Cluster states\")"
else
  echo "$ENV_FILE not found, so PROJECT_ADMIN_CLUSTERS_FILE was not written: $CLUSTERS_FILE holds $clusters"
fi
