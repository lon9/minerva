#!/usr/bin/env bash
# Cross-cluster wiring for the Vultr multi-cluster test environment, run from a workstation after
# `tofu apply` (production counterpart of deploy/dev/cluster/{oidc-trust,kube-clusters}.sh).
#
#   wire.sh install-servers
#                        k3s with embedded etcd on the servers of the combined layout (servers.sh),
#                        one at a time. That layout (Platform and workloads in one cluster) then takes
#                        pre-helm, pull-credentials platform, prereqs platform, the helmfile of
#                        `env platform` and bootstrap; the steps between clusters refuse it.
#                        With `--from-snapshot FILE` the cluster is a lost one, on new machines, from
#                        its decrypted etcd snapshot and the token in the state dir
#   wire.sh kubeconfigs  fetch each cluster's kubeconfig over SSH (server name: api-<id>.<domain>;
#                        cluster, user and context named <id>)
#   wire.sh trust        workload kube-apiservers trust the Platform's ServiceAccount tokens
#   wire.sh registry-auth [CLUSTER...]
#                        every node (or the named ones) can pull our private images
#   wire.sh values       render the Helm values layers: the shared base and Vultr overlay, and each
#                        cluster's own (MINERVA_IMAGE_REGISTRY, required, and MINERVA_IMAGE_TAG
#                        pick our images). On the combined layout, MINERVA_TRACING=1 adds the
#                        Collector and Jaeger and has the services export traces
#   wire.sh secrets      `kube-clusters` Secrets and the workload apiserver CAs (Platform cluster)
#   wire.sh mtls         client certificates and the Platform's server CA to each workload cluster,
#                        and the Namespaces its workload helmfile needs first
#   wire.sh pre-helm     kubeconfigs, trust, registry-auth, values, secrets (everything that needs no
#                        Helm release)
#   wire.sh env CLUSTER  print the exports for `helmfile` against CLUSTER (platform, storage, nats, w1,
#                        ...), and which helmfile it takes
#
# Around the helmfiles (prereqs.sh):
#   wire.sh prereqs CLUSTER           what CLUSTER needs before its helmfile (cert-manager, Secrets,
#                                     certificates; SeaweedFS on the Storage cluster, or on the
#                                     Platform without one; Traefik and the routes on a data cluster;
#                                     Knative on a workload). With dedicated clusters: storage, then
#                                     nats, then platform (it splits the NATS operator's Secrets)
#   wire.sh pull-credentials CLUSTER  the registry credential provider on a workload node
#   wire.sh bootstrap                 trusted ServiceAccounts and permission catalogs (needs an
#                                     Operator CLI login); calls `apply-bootstrap`. With
#                                     MINERVA_BACKUP_ENDPOINT it also sets up the off-cluster replica
#                                     and the audit archive (offcluster.sh)
#
# Before destroying a cluster:
#   wire.sh evidence [CLUSTER...]     Pod logs, resources, events, Prometheus series and node logs of
#                                     every cluster (or the named ones) into the state dir
#
# Checks:
#   wire.sh isolation-values CLUSTER NAMESPACE SAME_NS_HOST:PORT OTHER_ENV_HOST:PORT OWN_FUNCTION
#                     OTHER_NAMESPACE/OTHER_FUNCTION
#                        values of deploy/helm/tenant-isolation-check for an existing Environment
#
# `mtls` needs the Platform's cert-manager (deploy/cluster/cert-manager/values.yaml) installed.
# Every step can be run again. Secrets and kubeconfigs stay in the state dir (mode 0600), never in git.
#
# For a rehearsal without Vultr (README): MINERVA_MC_OUTPUTS is a file shaped like `tofu output -json`,
# and MINERVA_MC_SSH is a command called as `$MINERVA_MC_SSH <cluster> <remote command>` instead of ssh.
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../../../.." && pwd)
INFRA=$(cd "$HERE/.." && pwd)
# shellcheck source=lib.sh
. "$HERE/lib.sh"
# shellcheck source=prereqs.sh
. "$HERE/prereqs.sh"
# shellcheck source=evidence.sh
. "$HERE/evidence.sh"
# shellcheck source=offcluster.sh
. "$HERE/offcluster.sh"
# shellcheck source=servers.sh
. "$HERE/servers.sh"
# shellcheck source=combined.sh
. "$HERE/combined.sh"
# shellcheck source=combined-prereqs.sh
. "$HERE/combined-prereqs.sh"

STATE=${MINERVA_MC_STATE:-${XDG_STATE_HOME:-$HOME/.local/state}/minerva/vultr-mc}
# Each workload cluster trusts <prefix>-<its id> (mc_workload_audience).
AUDIENCE_PREFIX=${MINERVA_WORKLOAD_API_AUDIENCE_PREFIX:-minerva-workload-api}
MTLS_MANIFEST=$REPO/deploy/cluster/cert-manager/workload-mtls.yaml
KUBE_CLUSTERS_TSV=$REPO/deploy/dev/cluster/stack-values/kube-clusters.tsv
AUTH_CONFIG=/etc/rancher/k3s/platform-auth.yaml
K3S_CONFIG=/etc/rancher/k3s/config.yaml
LAYOUT=split # load_outputs reads it

# Scratch dir for key material, removed on any exit.
TMPS=()
make_tmp() { MKTMP=$(mktemp -d); chmod 700 "$MKTMP"; TMPS+=("$MKTMP"); } # sets MKTMP (not in a subshell, or TMPS is lost)
cleanup() { [ "${#TMPS[@]}" -eq 0 ] || rm -rf "${TMPS[@]}"; }
trap cleanup EXIT

log() { printf '==> %s\n' "$*" >&2; }
die() { printf 'wire.sh: %s\n' "$*" >&2; exit 1; }

load_outputs() {
  command -v jq >/dev/null || die "jq is required"
  if [ -n "${MINERVA_MC_OUTPUTS:-}" ]; then
    OUT=$(cat "$MINERVA_MC_OUTPUTS")
  else
    # From inside the directory: mise picks tofu's version from its mise.toml.
    OUT=$(cd "$INFRA" && tofu output -json) || die "tofu output failed: apply first"
  fi
  PD=$(jq -er .platform_domain.value <<<"$OUT") || die "no platform_domain output: apply first"
  IDS=$(jq -r '.workload_cluster_ids.value[]' <<<"$OUT")
  LAYOUT=$(jq -r '.layout.value // "split"' <<<"$OUT")
  PLATFORM_ARCH=$(jq -er .nodes.value.platform.arch <<<"$OUT") || die "this installation has no Platform node (the wiring needs one)"
  case $LAYOUT in
    split) [ -n "$IDS" ] || die "this installation has no workload cluster" ;;
    combined) [ -z "$IDS" ] || die "the combined layout runs the workloads on the Platform cluster: it has no workload clusters" ;;
    *) die "layout $LAYOUT: want split or combined" ;;
  esac
  # The dedicated Storage and NATS clusters (ADR-0149, ADR-0150), if any: their presence is what
  # switches the renderers (data.sh) from the co-located layout.
  MC_STORAGE_ID=$(role_id storage) MC_NATS_ID=$(role_id nats)
  DATA_IDS=$(echo $MC_STORAGE_ID $MC_NATS_ID)
  MC_STORAGE_IP= MC_NATS_IP=
  [ -z "$MC_STORAGE_ID" ] || MC_STORAGE_IP=$(node "$MC_STORAGE_ID" ip) || die "no ip output for $MC_STORAGE_ID"
  [ -z "$MC_NATS_ID" ] || MC_NATS_IP=$(node "$MC_NATS_ID" ip) || die "no ip output for $MC_NATS_ID"
  mkdir -p "$STATE"
  chmod 700 "$STATE"
}

node() { jq -er --arg id "$1" --arg key "$2" '.nodes.value[$id][$key]' <<<"$OUT"; }
# private_ip_of CLUSTER: its VPC address, or nothing (the output may be empty, Phase 1c).
private_ip_of() { local v; v=$(node "$1" private_ip 2>/dev/null) || v=; [ "$v" = null ] || printf '%s\n' "$v"; }
# role_id ROLE: the one cluster of that role, or nothing (Tofu allows at most one of each).
role_id() { jq -r --arg role "$1" '.nodes.value | to_entries[] | select(.value.role == $role) | .key' <<<"$OUT"; }
# client_ids: the clusters the firewall admits to the data clusters' entrances (Tofu's
# data_client_ids): the Platform and every workload node, bare ones included.
client_ids() { jq -r '.nodes.value | to_entries[] | select(.value.role == "platform" or .value.role == "workload") | .key' <<<"$OUT"; }
# admin_cidrs: MINERVA_MC_ADMIN_CIDRS, the workstation's ranges (the tfvars' admin_cidrs, which is no
# tofu output), space separated.
admin_cidrs() {
  local cidr
  for cidr in ${MINERVA_MC_ADMIN_CIDRS:-}; do
    [[ $cidr =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}/[0-9]{1,2}$ ]] || die "MINERVA_MC_ADMIN_CIDRS: $cidr is not an IPv4 CIDR"
    printf '%s\n' "$cidr"
  done
}
# role_of CLUSTER: platform, storage, nats or workload.
role_of() {
  case $1 in
    platform) echo platform ;;
    "${MC_STORAGE_ID:-}") echo storage ;;
    "${MC_NATS_ID:-}") echo nats ;;
    *) echo workload ;;
  esac
}
kc() { echo "$STATE/kubeconfig-$1"; }
k() { local id=$1; shift; kubectl --kubeconfig "$(kc "$id")" "$@"; }

ssh_node() {
  local id=$1; shift
  if [ -n "${MINERVA_MC_SSH:-}" ]; then
    "$MINERVA_MC_SSH" "$id" "$@"
    return
  fi
  local target
  target=$(jq -r --arg id "$id" '(.servers.value // [])[] | select(.name == $id) | .ssh' <<<"$OUT")
  [ -n "$target" ] || target=ubuntu@$(node "$id" ip)
  # The reserved address outlives a recreated VM, whose host key then differs: remove its line from
  # $STATE/known_hosts after replacing an instance.
  ssh -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile="$STATE/known_hosts" \
    -o ConnectTimeout=10 "$target" "$@"
}

ca_data() { k "$1" config view --raw --minify -o jsonpath='{.clusters[0].cluster.certificate-authority-data}'; }
issuer_of() { k "$1" get --raw /.well-known/openid-configuration | jq -er .issuer; }

# cluster_nodes CLUSTER: the names ssh_node takes for its nodes. Only the combined layout has several.
cluster_nodes() { if [ "$LAYOUT" = combined ]; then server_names; else echo "$1"; fi; }
# restart_k3s CLUSTER NODE: and wait until it serves again, so that a caller's loop stops one at a time.
restart_k3s() {
  ssh_node "$2" "sudo systemctl restart k3s" </dev/null
  log "$2: waiting for kube-apiserver"
  if [ "$LAYOUT" = combined ]; then wait_server "$2"; else wait_apiserver "$1"; fi
}

step_kubeconfigs() {
  local id raw node
  for id in platform ${DATA_IDS:-} $IDS; do
    if [ "$LAYOUT" = combined ]; then
      node=$(cluster_nodes "$id" | head -n 1)
    else
      node=$id
      log "$id: waiting for cloud-init (k3s)"
      wait_cloud_init "$id"
    fi
    raw=$(ssh_node "$node" "sudo cat /etc/rancher/k3s/k3s.yaml" </dev/null)
    # Named after the cluster, so that two of them can share one KUBECONFIG (prereqs_platform).
    (umask 077; printf '%s\n' "$raw" | sed "s#https://127.0.0.1:6443#https://api-$id.$PD:6443#" | mc_rename_kubeconfig "$id" >"$(kc "$id")")
    log "$id: kubeconfig $(kc "$id")"
    log "$id: waiting for the node to become Ready (Cilium)"
    wait_node_ready "$id"
  done
}

# A node created a moment ago does not answer SSH yet: ssh then exits 255, which says nothing of
# cloud-init and is retried (with the waits of wait_node_ready).
wait_cloud_init() {
  local id=$1 rc
  for _ in $(seq 1 "${MINERVA_MC_NODE_WAIT_TRIES:-60}"); do
    rc=0
    ssh_node "$id" "cloud-init status --wait" </dev/null >/dev/null || rc=$?
    case $rc in
      0) return 0 ;;
      255) sleep "${MINERVA_MC_NODE_WAIT_DELAY:-3}" ;;
      *) die "$id: cloud-init failed; see /var/log/cloud-init-output.log" ;;
    esac
  done
  die "$id: SSH did not answer; check the address, the firewall and known_hosts"
}

# cloud-init is done once k3s is installed, while k3s is still installing Cilium. Retried, because
# `kubectl wait --all` fails at once while no node is registered yet.
wait_node_ready() {
  local id=$1
  for _ in $(seq 1 "${MINERVA_MC_NODE_WAIT_TRIES:-60}"); do
    if k "$id" wait --for=condition=Ready node --all --timeout=5s >/dev/null 2>&1; then return 0; fi
    sleep "${MINERVA_MC_NODE_WAIT_DELAY:-3}"
  done
  die "$id: the node did not become Ready (kubectl get pods -n kube-system: check Cilium)"
}

wait_apiserver() {
  local id=$1
  for _ in $(seq 1 60); do
    if k "$id" get --raw /readyz >/dev/null 2>&1; then return 0; fi
    sleep 3
  done
  die "$id: kube-apiserver did not come back"
}

step_trust() {
  local id issuer discovery ca audience want cur configured
  issuer=$(issuer_of platform) || die "cannot read the Platform issuer"
  discovery=https://api-platform.$PD:6443/.well-known/openid-configuration
  ca=$(ca_data platform | base64 -d)
  for id in $IDS; do
    audience=$(mc_workload_audience "$AUDIENCE_PREFIX" "$id")
    want=$(mc_auth_config "$issuer" "$discovery" "$ca" "$audience")
    cur=$(ssh_node "$id" "sudo cat $AUTH_CONFIG 2>/dev/null || true" </dev/null)
    configured=$(ssh_node "$id" "sudo grep -c -- authentication-config= $K3S_CONFIG || true" </dev/null)
    if [ "$cur" = "$want" ] && [ "$configured" -ge 1 ]; then
      log "$id already trusts the Platform"
      continue
    fi
    printf '%s\n' "$want" | ssh_node "$id" "sudo sh -c 'umask 077; cat > $AUTH_CONFIG'"
    if [ "$configured" -lt 1 ]; then
      # config.yaml ends with the kube-apiserver-arg list (cloud-init.yaml.tftpl; a tofu test pins this).
      printf '  - authentication-config=%s\n' "$AUTH_CONFIG" | ssh_node "$id" "sudo tee -a $K3S_CONFIG >/dev/null"
    fi
    ssh_node "$id" "sudo systemctl restart k3s" </dev/null
    log "$id: waiting for kube-apiserver"
    wait_apiserver "$id"
    log "$id trusts the Platform ($issuer, audience $audience)"
  done
}

# Our images have no safe default: the dev stack's name for them (lib.sh MC_DEV_IMAGE_REGISTRY) is
# another account's namespace on ghcr.io, whose images the nodes would then run.
require_image_registry() {
  IMAGE_REGISTRY=${MINERVA_IMAGE_REGISTRY:?set MINERVA_IMAGE_REGISTRY to where our images are, e.g. ghcr.io/<owner>/minerva}
  [ "$IMAGE_REGISTRY" != "$MC_DEV_IMAGE_REGISTRY" ] ||
    die "MINERVA_IMAGE_REGISTRY: $MC_DEV_IMAGE_REGISTRY belongs to another account"
}

# joined_beyond_tofu: the clusters of the values directory that tofu does not know, which only
# `clusters join` can have added.
joined_beyond_tofu() {
  local file id out=
  for file in "$STATE"/work/*/connection.yaml; do
    [ -e "$file" ] || continue
    id=$(basename "$(dirname "$file")")
    case " platform $(echo ${DATA_IDS:-} $IDS) " in *" $id "*) ;; *) out+=" $id" ;; esac
  done
  echo "${out# }"
}

# step_values: the values of every cluster, with what the bootstrap saved as the last layer. helmfile
# skips a layer that is missing, so without it every release would get its placeholder client back.
step_values() {
  if [ "$LAYOUT" = combined ]; then step_values_combined; else step_values_clusters; fi
  merge_bootstrap
}

step_values_clusters() {
  # `clusters join` takes the NATS cluster's layers from the directory of this name.
  [ -z "${MC_NATS_ID:-}" ] || [ "$MC_NATS_ID" = nats ] || die "name the NATS cluster 'nats' in terraform.tfvars, not $MC_NATS_ID"
  local id entries=() issuer arch registry tag ip ips=() limits clients=() cluster_cidrs=() admins joined
  require_image_registry
  # Resolved first: without every node's address, tenant egress would reach all of its ports.
  for id in platform $IDS; do
    ip=$(node "$id" ip) || die "no ip output for $id"
    ips+=("$ip")
  done
  # Who connects to the NATS cluster's client port, by either address (Phase 1c: which one it sees).
  # The public addresses of the Platform and the workload clusters are the list `clusters join` keeps;
  # the private ones and those of the other nodes (bare ones) are this script's own.
  for id in platform $IDS; do
    mapfile -t -O "${#cluster_cidrs[@]}" cluster_cidrs < <(mc_cidrs "$(node "$id" ip)")
  done
  for id in $(client_ids); do
    ip=
    case " platform $(echo $IDS) " in *" $id "*) ;; *) ip=$(node "$id" ip) ;; esac
    mapfile -t -O "${#clients[@]}" clients < <(mc_cidrs "$ip" "$(private_ip_of "$id")")
  done
  admins=$(admin_cidrs) || exit 1
  [ -z "$admins" ] || mapfile -t -O "${#clients[@]}" clients <<<"$admins"
  limits=$(mc_egress_port_limits "${ips[@]}")
  registry=$IMAGE_REGISTRY
  tag=${MINERVA_IMAGE_TAG:-$MC_DEV_IMAGE_TAG}
  # Only base/ and shared/ are cleared: `clusters join` keeps connection files and layers here.
  rm -rf "$STATE/work/base" "$STATE/work/shared"
  mc_render_shared "$STATE/work" "$PD" "$registry" "$tag"
  joined=$(joined_beyond_tofu)
  [ -z "$joined" ] ||
    log "join added $joined: the generated layers are left as join wrote them (run clusters join again to render them)"
  for id in $IDS; do
    issuer=$(issuer_of "$id") || die "cannot read the issuer of $id"
    arch=$(node "$id" arch) || die "no arch output for $id"
    entries+=("$id=$arch=$issuer")
    MC_EGRESS_PORT_LIMITS=$limits MC_SKIP_GENERATED=$joined MC_GENERATED_DIR=$STATE/work/$id/generated \
      mc_render_cluster "$id" "$STATE/work/$id/values" "$PD" "$arch"
  done
  MC_AUDIENCE_PREFIX=$AUDIENCE_PREFIX MC_SKIP_GENERATED=$joined MC_GENERATED_DIR=$STATE/work/platform/generated \
    mc_render_cluster platform "$STATE/work/platform/values" "$PD" "$PLATFORM_ARCH" "${entries[@]}"
  for id in ${DATA_IDS:-}; do
    MC_CLUSTER_CIDRS="${cluster_cidrs[*]}" MC_SKIP_GENERATED=$joined MC_GENERATED_DIR=$STATE/work/$id/generated \
      mc_render_data_cluster "$id" "$(role_of "$id")" "$STATE/work/$id/values" "${clients[@]}"
  done
  log "values under $STATE/work, images $registry/*:$tag (use: wire.sh env <cluster>)"
}

# The tenant isolation check's values (tofu's addresses, plus the Environment under test and what
# it has: a peer in its Namespace, a Pod of another Environment, and one Function in each).
step_isolation_values() {
  local usage="usage: wire.sh isolation-values CLUSTER NAMESPACE SAME_NS_HOST:PORT OTHER_ENV_HOST:PORT OWN_FUNCTION OTHER_NAMESPACE/OTHER_FUNCTION"
  [ $# -eq 6 ] || die "$usage"
  local id=$1 ns=$2 same=$3 other=$4 own=$5 foreign=$6 w target ip ppriv nip npriv file found=
  [ "$LAYOUT:$id" != combined:platform ] || found=1
  for w in $IDS; do [ "$w" = "$id" ] && found=1; done
  [ -n "$found" ] || die "$id is not a workload cluster ($(echo $IDS))"
  for target in "$same" "$other"; do
    [[ $target =~ ^[A-Za-z0-9.-]+:[0-9]+$ ]] || die "$target: want HOST:PORT. $usage"
  done
  [[ $foreign =~ ^[a-z0-9-]+/[a-z0-9-]+$ ]] || die "$foreign: want NAMESPACE/FUNCTION. $usage"
  [ "${foreign%%/*}" != "$ns" ] || die "$foreign: the other Function must be in another Environment"
  if [ "$LAYOUT" = combined ]; then
    file=$STATE/work/$id/tenant-isolation-check.yaml
    mkdir -p "$(dirname "$file")"
    mc_combined_isolation_values "$PD" "$(combined_public_ips) $(combined_private_ips)" "$ns" "$same" "$other" "$own" "$foreign" >"$file"
    isolation_check_usage "$id" "$ns" "$file"
    return
  fi
  ip=$(node platform ip) && nip=$(node "$id" ip) || die "tofu outputs lack a node address"
  ppriv=$(private_ip_of platform) npriv=$(private_ip_of "$id")
  [ -n "$ppriv" ] && [ -n "$npriv" ] || log "$id: no VPC address in the outputs, so the VPC path is not probed: check it by hand"
  file=$STATE/work/$id/tenant-isolation-check.yaml
  mkdir -p "$(dirname "$file")"
  mc_isolation_values "$PD" "$ip" "$ppriv" "$nip" "$npriv" "$ns" "$same" "$other" "$own" "$foreign" >"$file"
  isolation_check_usage "$id" "$ns" "$file"
}
isolation_check_usage() { # CLUSTER NAMESPACE VALUES_FILE
  log "$1: $3"
  log "run: helm --kubeconfig $(kc "$1") upgrade --install isolation-check $REPO/deploy/helm/tenant-isolation-check -n $2 -f $3"
  log "then: helm --kubeconfig $(kc "$1") test isolation-check -n $2 --logs --timeout 10m"
}

# apply_created CLUSTER KUBECTL_CREATE_ARGS...: create or update, so a step can run again.
apply_created() {
  local id=$1; shift
  k "$id" create "$@" --dry-run=client -o yaml | k "$id" apply -f - >/dev/null
}

step_secrets() {
  local release ns id tmp args
  make_tmp
  tmp=$MKTMP
  : >"$tmp/cluster-cas.pem"
  for id in $IDS; do
    mc_kubeconfig "https://api-$id.$PD:6443" "$(ca_data "$id")" "$(mc_token_file "$id")" >"$tmp/$id.kubeconfig"
    ca_data "$id" | base64 -d >>"$tmp/cluster-cas.pem"
  done
  while read -r release ns _; do
    args=()
    for id in $IDS; do args+=("--from-file=$id.kubeconfig=$tmp/$id.kubeconfig"); done
    apply_created platform namespace "$ns"
    apply_created platform -n "$ns" secret generic "$MC_KUBE_CLUSTERS_SECRET" "${args[@]}"
    log "$release: Secret $ns/$MC_KUBE_CLUSTERS_SECRET"
  done < <(grep -vE '^\s*(#|$)' "$KUBE_CLUSTERS_TSV")
  apply_created platform namespace iam
  apply_created platform -n iam configmap "$MC_CLUSTER_CA" --from-file=ca.crt="$tmp/cluster-cas.pem"
  log "iam-admin: ConfigMap iam/$MC_CLUSTER_CA (the workload apiservers' CAs)"
}

secret_field() { # cluster ns secret jsonpath-key
  k "$1" -n "$2" get secret "$3" -o "jsonpath={.data.$4}" | base64 -d
}

step_mtls() {
  local id tmp target ns
  make_tmp
  tmp=$MKTMP
  apply_created platform namespace traefik
  for id in $IDS; do
    sed -e "s#minerva\.example#$PD#g" -e "s#__CLUSTER_ID__#$id#g" "$MTLS_MANIFEST" | k platform apply -f - >/dev/null
    k platform -n cert-manager wait "certificate/workload-client-$id" --for=condition=Ready --timeout=120s >/dev/null
    k platform -n traefik wait certificate/minerva-workload-mtls --for=condition=Ready --timeout=120s >/dev/null
    (
      umask 077
      secret_field platform cert-manager "workload-client-$id" 'tls\.crt' >"$tmp/client.crt"
      secret_field platform cert-manager "workload-client-$id" 'tls\.key' >"$tmp/client.key"
      secret_field platform traefik minerva-workload-mtls 'ca\.crt' >"$tmp/server-ca.crt"
    )
    for target in iam:iam-nodeagent-backend-tls traefik:otlp-client-tls; do
      apply_created "$id" namespace "${target%%:*}"
      apply_created "$id" -n "${target%%:*}" secret generic "${target#*:}" \
        --from-file=tls.crt="$tmp/client.crt" --from-file=tls.key="$tmp/client.key" --from-file=ca.crt="$tmp/server-ca.crt"
    done
    for ns in $MC_WORKLOAD_RBAC_NAMESPACES; do
      apply_created "$id" namespace "$ns"
    done
    # The controllers verify the workload entryPoint with the same server CA (public certificate).
    for ns in $MC_PLATFORM_CA_NAMESPACES; do
      apply_created "$id" namespace "$ns"
      apply_created "$id" -n "$ns" configmap "$MC_PLATFORM_CA" --from-file=ca.crt="$tmp/server-ca.crt"
    done
    log "$id: client certificate and server CA delivered (renew before 1 year; the copy does not auto-update)"
  done
}

# cluster_helmfile CLUSTER: the file under deploy/helmfile that installs it.
cluster_helmfile() { if [ "$LAYOUT" = combined ]; then echo helmfile.yaml.gotmpl; else echo "$(role_of "$1")-cluster.yaml.gotmpl"; fi; }

step_env() {
  local id=${1:?usage: wire.sh env CLUSTER}
  [ -f "$(kc "$id")" ] || die "no kubeconfig for $id: run 'wire.sh kubeconfigs' first"
  local file
  file=$(cluster_helmfile "$id")
  printf 'export KUBECONFIG=%q\n' "$(kc "$id")"
  # The Platform leaves the Tenant NATS to a dedicated NATS cluster (deploy/helmfile).
  if [ "$id" = platform ] && [ -n "${MC_NATS_ID:-}" ]; then
    printf 'export MINERVA_DEDICATED_NATS_CLUSTER=%q\n' "$MC_NATS_ID"
  else
    printf 'unset MINERVA_DEDICATED_NATS_CLUSTER\n'
  fi
  # The Collector is installed exactly when the rendered values export traces to it (combined.sh). The
  # other layouts always install it.
  if [ "$LAYOUT" = combined ]; then
    if grep -qs '^otlpEndpoint:' "$STATE/work/$id/values/iam-admin.yaml"; then
      printf 'export MINERVA_TRACING=1\n'
    else
      printf 'unset MINERVA_TRACING\n'
    fi
  fi
  # $STATE/work is also the values directory `clusters join` takes.
  printf 'export MINERVA_GENERATED_VALUES_DIR=%q\n' "$STATE/work/$id/generated"
  printf 'export MINERVA_BASE_VALUES_DIR=%q\n' "$STATE/work/base"
  printf 'export MINERVA_VALUES_DIR=%q\n' "$STATE/work/shared"
  printf 'export MINERVA_CLUSTER_VALUES_DIR=%q\n' "$STATE/work/$id/values"
  printf 'export MINERVA_BOOTSTRAP_VALUES_DIR=%q\n' "$STATE/work/$id/bootstrap"
  printf '# helmfile -f %s/deploy/helmfile/%s sync\n' "$REPO" "$file"
}

usage() { sed -n '2,/^set -euo/p' "${BASH_SOURCE[0]}" | sed '$d'; exit 2; }

main() {
  local step=${1:-}
  case $step in
    install-servers | kubeconfigs | trust | registry-auth | values | secrets | mtls | pre-helm | env | prereqs | pull-credentials | bootstrap | apply-bootstrap | isolation-values | evidence) load_outputs ;;
    *) usage ;;
  esac
  case $LAYOUT:$step in
    split:*) ;;
    combined:trust | combined:secrets | combined:mtls) die "$step wires separate clusters: the combined layout has one" ;;
  esac
  case $step in
    install-servers) shift; step_install_servers "$@" ;;
    kubeconfigs) step_kubeconfigs ;;
    trust) step_trust ;;
    registry-auth) shift; step_registry_auth "$@" ;;
    values) step_values ;;
    secrets) step_secrets ;;
    mtls) step_mtls ;;
    # Checked first, so a missing token or registry stops it before any node changes.
    pre-helm)
      require_registry_auth
      step_kubeconfigs
      if [ "$LAYOUT" = combined ]; then step_registry_auth; step_values; else step_trust; step_registry_auth; step_values; step_secrets; fi
      ;;
    env) shift; step_env "$@" ;;
    prereqs) shift; step_prereqs "$@" ;;
    pull-credentials) shift; step_pull_credentials "$@" ;;
    bootstrap) step_bootstrap ;;
    apply-bootstrap) step_apply_bootstrap ;;
    isolation-values) shift; step_isolation_values "$@" ;;
    evidence) shift; step_evidence "$@" ;;
  esac
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then main "$@"; fi
