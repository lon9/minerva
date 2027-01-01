#!/usr/bin/env bash
# Makes a workload cluster's kube-apiserver trust the Platform cluster's ServiceAccount tokens
# (docs/todo/multi-cluster-helm-implementation-todo.md, "クラスタ間の配線" 3, production target "C"):
# a Platform Pod then authenticates to the workload cluster with its own projected token (audience
# minerva-workload-api-<cluster id>, rotated by kubelet) instead of a long-lived token minted on the
# workload cluster. The cluster trusts only its own audience, so a token another workload cluster
# received is rejected here (ADR-0147). The workload cluster sees the user
# "platform:system:serviceaccount:<ns>:<sa>" and grants rights to it with ordinary RBAC.
#
# Usage: oidc-trust.sh WORKLOAD_CLUSTER   (kind name, e.g. minerva-dev-wl2). Idempotent.
#   1. the Platform cluster lets anyone read its issuer discovery document and JWKS (the workload
#      apiserver fetches them anonymously, as ADR-0097 requires of every cluster's JWKS),
#   2. the workload control-plane node gets an AuthenticationConfiguration (issuer, discovery URL
#      over the kind docker network, the Platform CA) and kube-apiserver the flag for it; kubelet
#      restarts the static Pod.
# Dev only in this form: the Platform's apiserver address and CA come from the kind node.
set -euo pipefail

WL=${1:?usage: oidc-trust.sh WORKLOAD_CLUSTER}
PLATFORM=${DEV_PLATFORM_CLUSTER:-minerva-dev}
STATE_DIR=${DEV_CLUSTER_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/minerva/dev-cluster}
PLATFORM_KUBECONFIG=${DEV_PLATFORM_KUBECONFIG:-$STATE_DIR/kubeconfig}
WL_KUBECONFIG=$STATE_DIR/kubeconfig-$WL
# shellcheck source=kube-clusters.sh
. "$(dirname "${BASH_SOURCE[0]}")/kube-clusters.sh"
AUDIENCE=$(workload_api_audience "$(kube_cluster_id "$WL")")
NODE=$WL-control-plane
MANIFEST=/etc/kubernetes/manifests/kube-apiserver.yaml
CONFIG=/etc/kubernetes/pki/platform-auth.yaml # /etc/kubernetes/pki is already mounted into the apiserver

KUBECONFIG=$PLATFORM_KUBECONFIG kubectl create clusterrolebinding oidc-discovery-anonymous \
  --clusterrole=system:service-account-issuer-discovery --group=system:unauthenticated \
  --dry-run=client -o yaml | KUBECONFIG=$PLATFORM_KUBECONFIG kubectl apply -f - >/dev/null

issuer=$(KUBECONFIG=$PLATFORM_KUBECONFIG kubectl get --raw /.well-known/openid-configuration |
  sed -n 's/.*"issuer":"\([^"]*\)".*/\1/p')
# The node name, not its docker IP: docker may reassign IPs on restart (the control-plane and worker
# swapped once), and the name is in the apiserver certificate's SANs and resolves on the kind network.
platform_host=$PLATFORM-control-plane
docker inspect "$platform_host" >/dev/null 2>&1 || { echo "Platform node $platform_host not found" >&2; exit 1; }
[ -n "$issuer" ] || { echo "cannot read the Platform issuer" >&2; exit 1; }
ca=$(docker exec "$PLATFORM-control-plane" cat /etc/kubernetes/pki/ca.crt | sed 's/^/      /')

want=$(cat <<YAML
apiVersion: apiserver.config.k8s.io/v1
kind: AuthenticationConfiguration
jwt:
- issuer:
    url: $issuer
    discoveryURL: https://$platform_host:6443/.well-known/openid-configuration
    certificateAuthority: |
$ca
    audiences:
    - $AUDIENCE
  claimMappings:
    username:
      claim: sub
      prefix: "platform:"
YAML
)

current=$(docker exec "$NODE" cat "$CONFIG" 2>/dev/null || true)
flag_present=$(docker exec "$NODE" grep -c -- '--authentication-config=' "$MANIFEST" || true)
if [ "$current" = "$want" ] && [ "$flag_present" -ge 1 ]; then
  echo "==> $WL already trusts $PLATFORM's ServiceAccount tokens"
  exit 0
fi

printf '%s\n' "$want" | docker exec -i "$NODE" sh -c "cat > $CONFIG"
if [ "$flag_present" -lt 1 ]; then
  # The apiserver restarts with the new flag. When only the file changed, the running apiserver
  # reloads it by itself.
  docker exec "$NODE" sed -i "s#^    - --client-ca-file=/etc/kubernetes/pki/ca.crt#    - --authentication-config=$CONFIG\n&#" "$MANIFEST"
  sleep 20
fi

echo "==> waiting for $WL's kube-apiserver"
for _ in $(seq 1 40); do
  if KUBECONFIG=$WL_KUBECONFIG kubectl get --raw /readyz >/dev/null 2>&1; then
    echo "==> $WL trusts $PLATFORM ($issuer, audience $AUDIENCE)"
    exit 0
  fi
  sleep 3
done
echo "$WL's kube-apiserver did not come back" >&2
exit 1
