#!/usr/bin/env bash
# Install the registry credential provider (ADR-0132, KEP-4412) on every node of a dev cluster:
# the kubelet hands each Pod's pull-only ServiceAccount token to the plugin, which presents it
# to registry-admin's /token as the Basic password of "project-agent-token". Replaces the
# static registry-kubelet-* credentials in containerd's config.
#
# Usage: credential-provider.sh [CLUSTER_NAME ...]   (default: DEV_CLUSTER_NAME or minerva-dev)
# Env:   DEV_PULL_AUDIENCE  audience of the pull token; must equal iam-admin's
#                           workloadIdentity.pullAudience (default: minerva-registry-pull)
#        DEV_PULL_MATCH_IMAGES  space-separated matchImages patterns (default: zot hosts)
# Needs Kubernetes v1.34+ nodes. Idempotent; the kubelet restarts only when its config changed.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../../.." && pwd)
AUDIENCE=${DEV_PULL_AUDIENCE:-minerva-registry-pull}
MATCH_IMAGES=${DEV_PULL_MATCH_IMAGES:-"zot.registry.svc.cluster.local:5000 *:5000 *:30500"}
PLUGIN_DIR=/usr/local/bin
PLUGIN_NAME=registry-credential-provider
CONFIG_PATH=/etc/kubernetes/credential-provider.yaml
FLAGS_ENV=/var/lib/kubelet/kubeadm-flags.env

if [ "$#" -gt 0 ]; then CLUSTERS=("$@"); else CLUSTERS=("${DEV_CLUSTER_NAME:-minerva-dev}"); fi

BIN=$(mktemp -d)/$PLUGIN_NAME
trap 'rm -rf "$(dirname "$BIN")"' EXIT
(cd "$ROOT" && CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o "$BIN" ./cmd/registry-credential-provider)

provider_config() {
  echo "apiVersion: kubelet.config.k8s.io/v1"
  echo "kind: CredentialProviderConfig"
  echo "providers:"
  echo "  - name: $PLUGIN_NAME"
  echo "    apiVersion: credentialprovider.kubelet.k8s.io/v1"
  echo "    matchImages:"
  for m in $MATCH_IMAGES; do echo "      - \"$m\""; done
  echo "    defaultCacheDuration: 5m"
  echo "    tokenAttributes:"
  echo "      serviceAccountTokenAudience: $AUDIENCE"
  echo "      cacheType: Token"
  echo "      requireServiceAccount: true"
}

for cluster in "${CLUSTERS[@]}"; do
  # The kubelet may request the audience only if the node is allowed to (verb on a resource named
  # after the audience; resourceNames is rejected by the API server).
  kubectl --context "kind-$cluster" apply -f - <<YAML
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: minerva:node-pull-token-audience
rules:
  - apiGroups: [""]
    resources: ["$AUDIENCE"]
    verbs: ["request-serviceaccounts-token-audience"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: minerva:node-pull-token-audience
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: minerva:node-pull-token-audience
subjects:
  - apiGroup: rbac.authorization.k8s.io
    kind: Group
    name: system:nodes
YAML

  for node in $(kind get nodes --name "$cluster"); do
    before=$(docker exec "$node" sh -c "md5sum $CONFIG_PATH $FLAGS_ENV $PLUGIN_DIR/$PLUGIN_NAME 2>/dev/null" || true)
    docker cp "$BIN" "$node:$PLUGIN_DIR/$PLUGIN_NAME"
    docker exec "$node" chmod 0755 "$PLUGIN_DIR/$PLUGIN_NAME"
    provider_config | docker exec -i "$node" sh -c "cat > $CONFIG_PATH"
    # The kubelet takes these as flags, not KubeletConfiguration fields: put them in
    # kubeadm-flags.env (idempotent: strip, then add before the closing quote).
    docker exec "$node" sed -i -E \
      -e 's# --image-credential-provider-[a-z-]+=[^ "]*##g' \
      -e "s#\"\$# --image-credential-provider-config=$CONFIG_PATH --image-credential-provider-bin-dir=$PLUGIN_DIR\"#" "$FLAGS_ENV"
    after=$(docker exec "$node" sh -c "md5sum $CONFIG_PATH $FLAGS_ENV $PLUGIN_DIR/$PLUGIN_NAME")
    if [ "$before" != "$after" ]; then
      echo "==> $node: credential provider installed, restarting kubelet"
      docker exec "$node" systemctl restart kubelet
    else
      echo "==> $node: credential provider already installed"
    fi
  done
done
