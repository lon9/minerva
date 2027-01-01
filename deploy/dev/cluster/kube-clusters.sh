# shellcheck shell=bash
# Sourced by stack.sh and oidc-trust.sh. Lets the Platform services reach the workload clusters
# (ADR-0097, docs/todo/multi-cluster-helm-implementation-todo.md, "クラスタ間の配線" 3): for every cluster in
# DEV_WORKLOAD_CLUSTERS (space separated kind names, e.g. "minerva-dev-wl2") it
#   1. stores `<id>.kubeconfig` (and `default.kubeconfig` for the Platform's own cluster) in a
#      `kube-clusters` Secret in the service's namespace. The workload cluster's kubeconfig carries
#      no credential: its `tokenFile` is the Pod's projected ServiceAccount token for that cluster
#      (audience workload_api_audience, renewed by kubelet), which that cluster's apiserver alone
#      trusts (oidc-trust.sh, ADR-0147) and workload-rbac binds as a User
#      (clusters/<id>/workload-rbac.yaml),
#   2. writes the overlay that sets kubeClusters.secretName/tokenClusterIDs/tokenAudiencePrefix for that release.
# The Platform's own cluster ("default") keeps the in-cluster ServiceAccount: it shares the cluster.
# The cluster id is the kind name without the "minerva-dev-" prefix (same as workload-identity.sh).
# Needs the workload clusters up with workload-rbac installed (`stack.sh workload` there first).

KUBE_CLUSTERS_SECRET=kube-clusters
KUBE_CLUSTERS_MOUNT=/etc/minerva/kubeconfigs
# The charts mount each cluster's projected token under this (kubeClusters.tokenAudiencePrefix).
KUBE_CLUSTERS_TOKEN_DIR=/var/run/secrets/minerva-workload
WORKLOAD_API_AUDIENCE_PREFIX=${DEV_WORKLOAD_API_AUDIENCE_PREFIX:-minerva-workload-api}

kube_cluster_id() { echo "${1#minerva-dev-}"; }

# workload_api_audience ID / workload_token_file ID: what the charts render for cluster ID.
workload_api_audience() { echo "$WORKLOAD_API_AUDIENCE_PREFIX-$1"; }
workload_token_file() { echo "$KUBE_CLUSTERS_TOKEN_DIR/$1/token"; }

wl_kubeconfig() { echo "$STATE_DIR/kubeconfig-$1"; }

# kubeconfig_yaml SERVER CA_FILE_OR_DATA_FLAG TOKEN_FILE: a kubeconfig whose credentials are a file.
kubeconfig_yaml() {
  local server=$1 ca_line=$2 token_file=$3
  cat <<YAML
apiVersion: v1
kind: Config
clusters:
  - name: c
    cluster:
      server: $server
      $ca_line
users:
  - name: u
    user:
      tokenFile: $token_file
contexts:
  - name: c
    context: {cluster: c, user: u}
current-context: c
YAML
}

# workload_token CLUSTER NAMESPACE SERVICEACCOUNT: a long-lived token of that ServiceAccount on the
# workload cluster. Only the JWKS proxy uses it (the Platform has no other way to read a workload
# cluster's JWKS, see write_project_admin_clusters_overlay).
workload_token() {
  local cluster=$1 ns=$2 sa=$3 kc secret=platform-token-$3 token=""
  kc=$(wl_kubeconfig "$cluster")
  KUBECONFIG=$kc kubectl -n "$ns" get serviceaccount "$sa" >/dev/null 2>&1 ||
    { echo "serviceaccount $ns/$sa missing on $cluster: run 'DEV_CLUSTER_NAME=$cluster stack.sh workload' first" >&2; return 1; }
  KUBECONFIG=$kc kubectl -n "$ns" apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Secret
metadata:
  name: $secret
  annotations: {kubernetes.io/service-account.name: $sa}
type: kubernetes.io/service-account-token
YAML
  local i
  for i in $(seq 1 20); do
    token=$(KUBECONFIG=$kc kubectl -n "$ns" get secret "$secret" -o jsonpath='{.data.token}' | base64 -d)
    [ -n "$token" ] && break
    sleep 1
  done
  [ -n "$token" ] || { echo "no token issued for $ns/$sa on $cluster" >&2; return 1; }
  printf '%s' "$token"
}

# write_kube_clusters_overlays: the whole step. Without DEV_WORKLOAD_CLUSTERS it removes the overlays,
# so the services fall back to the in-cluster "default" cluster.
write_kube_clusters_overlays() {
  local release ns sa cluster id kc ca server ids out
  local manifest=$VALUES/kube-clusters.tsv
  while read -r release ns _; do
    out=$OVERLAYS/$release/kube-clusters.yaml
    if [ -z "${DEV_WORKLOAD_CLUSTERS:-}" ]; then rm -f "$out"; continue; fi
    mkdir -p "$OVERLAYS/$release"
    local args=(
      "default.kubeconfig=$(kubeconfig_yaml https://kubernetes.default.svc \
        'certificate-authority: /var/run/secrets/kubernetes.io/serviceaccount/ca.crt' \
        /var/run/secrets/kubernetes.io/serviceaccount/token)"
    )
    ids="    - default"
    for cluster in $DEV_WORKLOAD_CLUSTERS; do
      id=$(kube_cluster_id "$cluster")
      kc=$(wl_kubeconfig "$cluster")
      # Reached over the kind docker network, by the control-plane container name (a SAN of its certificate).
      server="https://$cluster-control-plane:6443"
      ca=$(KUBECONFIG=$kc kubectl config view --raw --minify -o jsonpath='{.clusters[0].cluster.certificate-authority-data}')
      args+=(
        "$id.kubeconfig=$(kubeconfig_yaml "$server" "certificate-authority-data: $ca" "$(workload_token_file "$id")")"
      )
      ids+=$'\n'"    - $id"
    done
    ensure_namespace "$ns"
    ensure_secret "$ns" "$KUBE_CLUSTERS_SECRET" "${args[@]}"
    printf 'kubeClusters:\n  secretName: %s\n  tokenAudiencePrefix: %s\n  tokenClusterIDs:\n%s\n' \
      "$KUBE_CLUSTERS_SECRET" "$WORKLOAD_API_AUDIENCE_PREFIX" "$ids" >"$out"
  done < <(grep -vE '^\s*(#|$)' "$manifest")
}

# write_project_admin_clusters_overlay: registers every workload cluster with project-admin (ADR-0097,
# Workload Identity) next to "default". For each it starts a JWKS proxy in the Platform cluster
# (k8s-oidc-proxy-workload.yaml; the Platform cannot reach the API server's JWKS without
# credentials) and reads the cluster's issuer, which kind.yaml makes unique per cluster. The
# overlay replaces the whole `clusters` list, so it names "default" too. Without
# DEV_WORKLOAD_CLUSTERS it is removed. Run before project-admin is installed (pre_install_project_admin).
write_project_admin_clusters_overlay() {
  local out=$OVERLAYS/project-admin/clusters.yaml cluster id kc ca server issuer token entries=""
  if [ -z "${DEV_WORKLOAD_CLUSTERS:-}" ]; then rm -f "$out"; return 0; fi
  mkdir -p "$OVERLAYS/project-admin"
  for cluster in $DEV_WORKLOAD_CLUSTERS; do
    id=$(kube_cluster_id "$cluster")
    kc=$(wl_kubeconfig "$cluster")
    server="https://$cluster-control-plane:6443"
    ca=$(KUBECONFIG=$kc kubectl config view --raw --minify -o jsonpath='{.clusters[0].cluster.certificate-authority-data}')
    issuer=$(KUBECONFIG=$kc kubectl get --raw /.well-known/openid-configuration | sed -n 's/.*"issuer":"\([^"]*\)".*/\1/p')
    [ -n "$issuer" ] || { echo "could not read the OIDC issuer of cluster $id" >&2; return 1; }
    token=$(workload_token "$cluster" application application-admin)
    ensure_secret iam "k8s-oidc-proxy-$id" \
      "kubeconfig=$(kubeconfig_yaml "$server" "certificate-authority-data: $ca" /etc/k8s-oidc/token)" \
      "token=$token"
    sed -e "s|CLUSTER_ID|$id|g" -e "s|KUBECTL_IMAGE|$KUBECTL_IMAGE|g" "$HERE/k8s-oidc-proxy-workload.yaml" | kubectl apply -f - >/dev/null
    kubectl -n iam rollout status "deploy/k8s-oidc-proxy-$id" --timeout=120s
    entries+=$(printf '\n  - id: %s\n    arch: amd64\n    api_server_url: %s\n    oidc_issuer: %s\n    jwks_url: http://k8s-oidc-proxy-%s.iam.svc.cluster.local:8118/openid/v1/jwks' \
      "$id" "$server" "$issuer" "$id")
  done
  printf 'clusters:\n  - id: default\n    arch: amd64\n    api_server_url: https://kubernetes.default.svc.cluster.local\n    oidc_issuer: https://kubernetes.default.svc.cluster.local\n    jwks_url: http://k8s-oidc-proxy.iam.svc.cluster.local:8118/openid/v1/jwks%s\n' "$entries" >"$out"
}
