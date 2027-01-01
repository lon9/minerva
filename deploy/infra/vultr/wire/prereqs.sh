#!/usr/bin/env bash
# shellcheck disable=SC2153 # STATE, PD, IDS, REPO and HERE come from wire.sh
# What each cluster needs before its helmfile, and the post-install bootstrap. Sourced by wire.sh
# (steps `registry-auth`, `prereqs`, `pull-credentials`, `bootstrap`, `apply-bootstrap`); the
# production counterpart
# of what deploy/dev/cluster/{up,stack,storage}.sh do around the Helm releases.
#
# Reads: MINERVA_ACME_EMAIL (required by prereqs), MINERVA_ACME_SERVER (default Let's Encrypt
# production; use its staging directory while rebuilding often), MINERVA_CLOUDFLARE_TOKEN_FILE
# (default ~/.config/minerva/cloudflare.token). The platform's login providers come from
# $STATE/bootstrap/login.env, or from the repository .env (docs/guides/RUNBOOK.md).
# registry-auth reads: MINERVA_IMAGE_REGISTRY (required), MINERVA_REGISTRY_TOKEN_FILE (default
# ~/.config/minerva/ghcr-pull.token, a token that can only read packages) and MINERVA_REGISTRY_USER
# (default: the registry's namespace).

MC_PRODUCTION_ACME=https://acme-v02.api.letsencrypt.org/directory
ACME_SERVER=${MINERVA_ACME_SERVER:-$MC_PRODUCTION_ACME}
CF_TOKEN_FILE=${MINERVA_CLOUDFLARE_TOKEN_FILE:-$HOME/.config/minerva/cloudflare.token}
CREDENTIAL_PROVIDER_DIR=/var/lib/rancher/credentialprovider # k3s' default paths
REGISTRY_TOKEN_FILE=${MINERVA_REGISTRY_TOKEN_FILE:-$HOME/.config/minerva/ghcr-pull.token}
REGISTRIES_FILE=/etc/rancher/k3s/registries.yaml
# The checksum of the file k3s last restarted with: a failed restart is retried.
REGISTRIES_APPLIED=$REGISTRIES_FILE.applied

# dev_stack CLUSTER COMMAND...: run COMMAND with the dev stack's functions (secret generation,
# login overlay) against CLUSTER. Its state (generated passwords and keys) stays in
# $STATE/bootstrap, so a rerun reuses them. A subshell: the script sets its own HERE and ROOT.
dev_stack() (
  local id=$1
  shift
  export DEV_CLUSTER_STATE_DIR=$STATE/bootstrap DEV_CLUSTER_KUBECONFIG
  # The postgres chart runs the session Pooler: point the DSNs at it, not at the primary.
  export DEV_PG_POOLER=1
  DEV_CLUSTER_KUBECONFIG=$(kc "$id")
  STACK_LIB_ONLY=1
  # shellcheck source=../../../dev/cluster/stack.sh
  . "$REPO/deploy/dev/cluster/stack.sh"
  "$@"
)

ensure_namespaces() { # CLUSTER NAMESPACE...
  local id=$1 ns
  shift
  for ns in "$@"; do k "$id" get namespace "$ns" >/dev/null 2>&1 || k "$id" create namespace "$ns" >/dev/null; done
}

manifest_namespaces() { grep -vE '^\s*(#|$)' "$REPO/deploy/dev/cluster/stack-values/$1" | awk '{print $3}' | sort -u; }

# charts/ is gitignored: fetch the upstream charts our wrapper charts depend on.
vendor_charts() {
  local chart url
  for chart in "$@"; do
    for url in $(sed -nE 's/^[[:space:]]*repository:[[:space:]]*(https:[^[:space:]]+).*/\1/p' "$REPO/deploy/helm/$chart/Chart.yaml"); do
      # Also for a chart that is already here: helmfile resolves the dependencies again.
      helm repo add "minerva-$chart" "$url" >/dev/null
    done
    # "ok" on every dependency: a vendored chart of an older version than Chart.yaml names is fetched again.
    if helm dependency list "$REPO/deploy/helm/$chart" | awk 'NR > 1 && NF { n++; if ($NF != "ok") bad = 1 } END { exit !(n && !bad) }'; then continue; fi
    helm dependency build "$REPO/deploy/helm/$chart" >/dev/null
  done
}

install_cert_manager() { # CLUSTER
  local version
  version=$(sed -n 's/^CERT_MANAGER_VERSION=//p' "$REPO/deploy/dev/cluster/versions.env")
  log "$1: cert-manager $version"
  KUBECONFIG=$(kc "$1") helm upgrade --install cert-manager cert-manager \
    --repo https://charts.jetstack.io --version "$version" --namespace cert-manager --create-namespace \
    -f "$REPO/deploy/cluster/cert-manager/values.yaml" --wait --timeout 300s >/dev/null
}

# The ClusterIssuer that proves names by DNS-01, and its token. The token goes from its file into
# the Secret only, without the file's newline: cert-manager refuses a token that holds one.
apply_dns01_issuer() { # CLUSTER [ACME_SERVER]
  [ -r "$CF_TOKEN_FILE" ] || die "cannot read the Cloudflare token file $CF_TOKEN_FILE"
  apply_created "$1" -n cert-manager secret generic "$MC_CLOUDFLARE_SECRET" \
    --from-file=api-token=<(tr -d '[:space:]' <"$CF_TOKEN_FILE")
  mc_dns01_issuer "$MINERVA_ACME_EMAIL" "${2:-$ACME_SERVER}" | k "$1" apply -f - >/dev/null
}

wait_certificate() { # CLUSTER NAMESPACE NAME
  k "$1" -n "$2" wait "certificate/$3" --for=condition=Ready --timeout=600s >/dev/null ||
    die "$1: certificate $2/$3 is not Ready (kubectl -n $2 describe certificate $3; check the DNS-01 challenge)"
}

# install_seaweedfs CLUSTER [VALUES_FILE]: storage.sh against CLUSTER. Its admin keys and STS signing
# key stay in $STATE/bootstrap/seaweedfs.env, which the Platform's storage-cell-default Secret is
# made from (provision_secrets). The browser calls S3 from the Console's origin; every other client
# arrives through Traefik, so no node range reaches the S3 port. The Platform's helmfile registers
# the StorageCell.
install_seaweedfs() {
  log "$1: SeaweedFS (paas-storage)"
  DEV_CLUSTER_STATE_DIR=$STATE/bootstrap DEV_CLUSTER_KUBECONFIG=$(kc "$1") ENV_FILE=/dev/null SKIP_STORAGE_CELL=1 \
    CONSOLE_ORIGIN="https://console.$PD" SEAWEEDFS_S3_CLIENT_CIDRS='' SEAWEEDFS_VALUES_FILE=${2:-} \
    SEAWEEDFS_REPLICA_KEY=${MINERVA_BACKUP_ENDPOINT:+1} \
    "$REPO/deploy/dev/cluster/storage.sh"
}

prereqs_platform() {
  local ns=paas-storage
  [ -z "${MC_STORAGE_ID:-}" ] || ns=
  # shellcheck disable=SC2046
  ensure_namespaces platform paas-system $ns $(manifest_namespaces releases-platform.tsv)
  install_cert_manager platform
  apply_dns01_issuer platform
  vendor_charts cloudnative-pg plugin-barman-cloud kube-state-metrics traefik

  if [ -n "${MC_STORAGE_ID:-}" ]; then
    # SeaweedFS is the Storage cluster's; its keys must exist before the Secrets below are made.
    [ -f "$STATE/bootstrap/seaweedfs.env" ] || die "run 'wire.sh prereqs $MC_STORAGE_ID' first (it creates SeaweedFS's keys)"
  else
    install_seaweedfs platform
  fi

  log "platform: Secrets"
  dev_stack platform provision_secrets
  dev_stack platform ensure_alertmanager_webhook_secret
  dev_stack platform ensure_alertmanager_bridge_secrets
  dev_stack platform write_login_overlay
  dev_stack platform write_github_app_overlay
  dev_stack platform pre_install_valkey
  if [ -n "${MC_NATS_ID:-}" ]; then
    split_nats_secrets
  else
    dev_stack platform pre_install_nats_tenant
  fi
  merge_bootstrap
  [ -f "$STATE/work/platform/bootstrap/iam-admin.yaml" ] ||
    log "WARNING: no login provider (write $STATE/bootstrap/login.env and rerun): nobody can sign in, so no bootstrap"

  if [ -n "${MC_NATS_ID:-}" ]; then
    # nats.<domain> is the NATS cluster's public address now, which public DNS already gives: the
    # rewrite to the Platform's own nats-tenant Service (the co-located layout) must not stay.
    if k platform -n kube-system get configmap coredns-custom >/dev/null 2>&1; then
      log "platform: removing the tenant NATS name override (coredns-custom)"
      k platform -n kube-system delete configmap coredns-custom >/dev/null
      restart_coredns platform
    fi
    return
  fi
  log "platform: tenant NATS certificate (DNS-01) and name"
  mc_nats_certificate "$PD" | k platform apply -f - >/dev/null
  wait_certificate platform nats-tenant nats-tenant
  mc_platform_coredns "$PD" | k platform apply -f - >/dev/null
  restart_coredns platform
}

restart_coredns() {
  k "$1" -n kube-system rollout restart deploy/coredns >/dev/null
  k "$1" -n kube-system rollout status deploy/coredns --timeout=120s >/dev/null
}

# split_nats_secrets: the NATS operator's material for a dedicated NATS cluster (stack.sh
# bootstrap_nats_cluster_secrets on Kind). nats-tenant-auth (auth.conf, operator.jwt) goes to the NATS
# cluster; the keys and nats-system-creds stay in the Platform. The kubeconfigs name their contexts
# after the clusters (step_kubeconfigs), so both fit in one KUBECONFIG.
split_nats_secrets() {
  log "platform: NATS operator Secrets (auth to $MC_NATS_ID, keys and system creds here)"
  ensure_namespaces platform pubsub
  ensure_namespaces "$MC_NATS_ID" nats-tenant
  (cd "$REPO" && mkdir -p tmp && KUBECONFIG="$(kc platform):$(kc "$MC_NATS_ID")" flock tmp/air-build.lock \
    go run ./scripts/pubsub-dev-nats -production -kube-context platform -tenant-kube-context "$MC_NATS_ID" \
    -namespace pubsub -tenant-namespace nats-tenant -auth-secret nats-tenant-auth -creds-secret nats-system-creds)
}

# install_data_traefik CLUSTER: the upstream Traefik chart (the version the Platform's wraps) as the
# entrance of a data cluster: S3 on the Storage cluster, /federate on both.
install_data_traefik() {
  local version
  version=$(sed -n 's/^TRAEFIK_CHART_VERSION=//p' "$REPO/deploy/dev/cluster/versions.env")
  log "$1: Traefik $version (websecure on the node's 443)"
  KUBECONFIG=$(kc "$1") helm upgrade --install traefik traefik --repo https://traefik.github.io/charts \
    --version "$version" --namespace traefik --create-namespace -f <(mc_data_traefik_values) \
    --wait --timeout 300s >/dev/null
}

# apply_federate_route CLUSTER: /federate for the Platform's addresses only.
apply_federate_route() {
  local sources
  mapfile -t sources < <(mc_cidrs "$(node platform ip)" "$(private_ip_of platform)")
  mc_federate_route "$1" "$PD" "${sources[@]}" | k "$1" apply -f - >/dev/null
}

# A data cluster's common part: cert-manager with DNS-01 (Caddy is not there, but its 80 stays
# closed: the firewall opens only the entrance), Traefik, /federate and the Alertmanager's webhook.
prereqs_data_common() { # CLUSTER NAMESPACE...
  local id=$1
  shift
  ensure_namespaces "$id" traefik monitoring "$@"
  install_cert_manager "$id"
  # s3., nats. and federate-*. are verified with the system roots by the Platform's services and the
  # workloads, which a staging certificate fails: always production (a handful of names, far below
  # its rate limits), whatever MINERVA_ACME_SERVER says.
  apply_dns01_issuer "$id" "$MC_PRODUCTION_ACME"
  install_data_traefik "$id"
  apply_federate_route "$id"
  # This cluster's own Alertmanager sends straight to the receiver (the Platform's webhook).
  dev_stack "$id" ensure_alertmanager_webhook_secret
}

prereqs_storage() { # CLUSTER
  local id=$1
  prereqs_data_common "$id" paas-storage
  install_seaweedfs "$id" "$REPO/deploy/cluster/storage-cluster/seaweedfs-values.yaml"
  log "$id: S3 entrance s3.$PD (DNS-01)"
  mc_storage_ingress "$PD" | k "$id" apply -f - >/dev/null
  wait_certificate "$id" traefik storage-s3
  wait_certificate "$id" traefik federate
}

prereqs_nats() { # CLUSTER
  local id=$1
  prereqs_data_common "$id" nats-tenant
  log "$id: tenant NATS certificate nats.$PD (DNS-01)"
  mc_nats_certificate "$PD" | k "$id" apply -f - >/dev/null
  wait_certificate "$id" nats-tenant nats-tenant
  wait_certificate "$id" traefik federate
  # Its auth Secret comes from the Platform's prereqs (split_nats_secrets), before this helmfile.
}

prereqs_workload() { # CLUSTER
  local id=$1
  # shellcheck disable=SC2046
  ensure_namespaces "$id" paas-system $(manifest_namespaces releases-workload.tsv) \
    $(grep -vE '^\s*(#|$)' "$KUBE_CLUSTERS_TSV" | awk '{print $2}' | sort -u)
  install_cert_manager "$id"
  apply_dns01_issuer "$id"
  log "$id: tenant wildcard *.$id.apps.$PD (DNS-01) and the custom domain issuer"
  mc_apps_certificate "$id.apps.$PD" | k "$id" apply -f - >/dev/null
  sed -e "s#__ACME_EMAIL__#$MINERVA_ACME_EMAIL#" -e "s#https://acme-v02.api.letsencrypt.org/directory#$ACME_SERVER#" \
    "$REPO/deploy/cluster/cert-manager/custom-domains-clusterissuer.yaml" | k "$id" apply -f - >/dev/null
  wait_certificate "$id" traefik apps-wildcard
  # Placeholders until `bootstrap` stores each client: the Pods start, and the releases that cannot
  # become Ready without it are not waited for (deploy/helmfile).
  dev_stack "$id" ensure_secret_if_absent paas-system orchestrator-notification-hydra-client "secret=bootstrap-placeholder"
  dev_stack "$id" ensure_secret_if_absent build build-hydra-client "secret=bootstrap-placeholder"
  dev_stack "$id" ensure_secret_if_absent database database-admin-hydra-client "secret=bootstrap-placeholder"
  dev_stack "$id" ensure_secret_if_absent function function-trigger-dispatcher-hydra-client "secret=bootstrap-placeholder"
  # This cluster's own Alertmanager sends straight to the receiver (no bridge here).
  dev_stack "$id" ensure_alertmanager_webhook_secret
  vendor_charts cloudnative-pg plugin-barman-cloud kube-state-metrics traefik flagger
  log "$id: Knative Serving"
  KUBECONFIG=$(kc "$id") "$REPO/deploy/cluster/knative/apply.sh"
}

step_prereqs() {
  local id=${1:?usage: wire.sh prereqs CLUSTER}
  [ -f "$(kc "$id")" ] || die "no kubeconfig for $id: run 'wire.sh kubeconfigs' first"
  : "${MINERVA_ACME_EMAIL:?set MINERVA_ACME_EMAIL to the ACME contact address}"
  case $LAYOUT:$(role_of "$id") in
    combined:platform) prereqs_combined ;;
    *:platform) prereqs_platform ;;
    *:storage) prereqs_storage "$id" ;;
    *:nats) prereqs_nats "$id" ;;
    *) prereqs_workload "$id" ;;
  esac
  log "$id: ready for helmfile"
}

# require_registry_auth: sets REGISTRY_HOST, REGISTRY_USER and REGISTRY_TOKEN, or stops.
require_registry_auth() {
  require_image_registry
  REGISTRY_HOST=${IMAGE_REGISTRY%%/*}
  [[ $IMAGE_REGISTRY == */* && $REGISTRY_HOST == *[.:]* ]] ||
    die "MINERVA_IMAGE_REGISTRY must start with a registry host and name a namespace: $IMAGE_REGISTRY"
  REGISTRY_USER=${MINERVA_REGISTRY_USER:-}
  if [ -z "$REGISTRY_USER" ]; then
    REGISTRY_USER=${IMAGE_REGISTRY#*/}
    REGISTRY_USER=${REGISTRY_USER%%/*}
  fi
  [[ $REGISTRY_USER =~ ^[A-Za-z0-9_.-]+$ ]] || die "MINERVA_REGISTRY_USER is not a user name: $REGISTRY_USER"
  [ -r "$REGISTRY_TOKEN_FILE" ] || die "cannot read the registry token file $REGISTRY_TOKEN_FILE"
  REGISTRY_TOKEN=$(cat "$REGISTRY_TOKEN_FILE")
  [[ $REGISTRY_TOKEN =~ ^[A-Za-z0-9_.-]+$ ]] || die "$REGISTRY_TOKEN_FILE must hold one token and nothing else"
}

# Our images are private: containerd gets a token for their registry host, and only that one (tenant
# images come from registry.<domain> with each Pod's own token, step_pull_credentials). containerd
# uses it for any Pod's pull from that host, tenant Pods included. The token reaches the node on
# stdin, so it is in no command line, and it never enters the Tofu state or cloud-init.
step_registry_auth() {
  local id node config want ids
  require_registry_auth
  ids=${*:-platform $IDS}
  for id in $ids; do
    [[ " platform ${IDS//$'\n'/ } " == *" $id "* ]] || die "no cluster $id in this installation"
    [ -f "$(kc "$id")" ] || die "no kubeconfig for $id: run 'wire.sh kubeconfigs' first"
  done
  config=$(mc_registries_config "$REGISTRY_HOST" "$REGISTRY_USER" "$REGISTRY_TOKEN")
  want=$(printf '%s\n' "$config" | sha256sum | cut -d' ' -f1)
  for id in $ids; do
    for node in $(cluster_nodes "$id"); do
      if [ "$(ssh_node "$node" "sudo cat $REGISTRIES_APPLIED 2>/dev/null || true" </dev/null)" = "$want" ]; then
        log "$node already has the credentials for $REGISTRY_HOST"
        continue
      fi
      printf '%s\n' "$config" | ssh_node "$node" "sudo sh -c 'umask 077; cat > $REGISTRIES_FILE && chmod 600 $REGISTRIES_FILE'"
      restart_k3s "$id" "$node"
      printf '%s\n' "$want" | ssh_node "$node" "sudo sh -c 'umask 077; cat > $REGISTRIES_APPLIED'"
      log "$node: pulls from $REGISTRY_HOST as $REGISTRY_USER"
    done
  done
}

# The kubelet's registry credential provider (ADR-0132): tenant images are pulled with the Pod's own
# token. k3s configures its kubelet from these paths (seen on k3s v1.37.0 arm64).
step_pull_credentials() {
  local id=${1:?usage: wire.sh pull-credentials CLUSTER} arch tmp changed node
  [ "$id" != platform ] || [ "$LAYOUT" = combined ] || die "the Platform runs no tenant Pods"
  arch=$(node "$id" arch) || die "no arch output for $id"
  make_tmp
  tmp=$MKTMP
  log "$id: building registry-credential-provider for linux/$arch"
  (cd "$REPO" && mkdir -p tmp && flock tmp/air-build.lock env CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
    go build -trimpath -ldflags='-s -w' -o "$tmp/registry-credential-provider" ./cmd/registry-credential-provider)
  mc_pull_credential_config "$PD" >"$tmp/config.yaml"
  for node in $(cluster_nodes "$id"); do
    changed=$(ssh_node "$node" "cd $CREDENTIAL_PROVIDER_DIR 2>/dev/null && cat config.yaml bin/registry-credential-provider | sha256sum || true" </dev/null)
    if [ "$changed" = "$(cat "$tmp/config.yaml" "$tmp/registry-credential-provider" | sha256sum)" ]; then
      log "$node: credential provider already installed"
      continue
    fi
    ssh_node "$node" "sudo mkdir -p $CREDENTIAL_PROVIDER_DIR/bin" </dev/null
    ssh_node "$node" "sudo sh -c 'cat > $CREDENTIAL_PROVIDER_DIR/bin/registry-credential-provider && chmod 755 $CREDENTIAL_PROVIDER_DIR/bin/registry-credential-provider'" <"$tmp/registry-credential-provider"
    ssh_node "$node" "sudo sh -c 'cat > $CREDENTIAL_PROVIDER_DIR/config.yaml'" <"$tmp/config.yaml"
    restart_k3s "$id" "$node"
  done
  # The kubelet may ask for the pull audience only if the node is allowed to.
  k "$id" apply -f - >/dev/null <<YAML
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: minerva:node-pull-token-audience
rules:
  - apiGroups: [""]
    resources: ["$MC_PULL_AUDIENCE"]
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
  log "$id: registry credential provider installed"
}

# merge_bootstrap: what the bootstrap learned, as the helmfiles' last values layer.
merge_bootstrap() {
  local overlays=$STATE/bootstrap/stack-secrets/overlays id
  mc_merge_overlays "$overlays" "$STATE/work/platform/bootstrap"
  for id in $IDS; do
    mc_merge_overlays "$overlays/clusters/$id" "$STATE/work/$id/bootstrap"
  done
}

# apply_bootstrap: bootstrap.sh calls this where the dev stack reruns `stack.sh up`.
step_apply_bootstrap() {
  merge_bootstrap
  (eval "$(step_env platform)" && helmfile -f "$REPO/deploy/helmfile/$(cluster_helmfile platform)" sync)
}

# The dev stack's bootstrap (trusted ServiceAccounts, their Hydra clients, permission catalogs)
# against the Platform. Needs a signed-in Platform Operator on the CLI profile:
#   minerva-operator config profiles create vultr --url https://console.<domain>
#   kubectl -n traefik port-forward svc/traefik-internal 8001:8001   (keep it running)
#   minerva-operator auth login --profile vultr
step_bootstrap() {
  local id
  mkdir -p "$STATE/bootstrap"
  for id in $IDS; do ln -sf "$(kc "$id")" "$STATE/bootstrap/kubeconfig-$id"; done
  # Before the sync bootstrap.sh runs, so audit-admin starts with the archive on.
  prepare_offcluster
  DEV_BACKUP_REPLICATOR=${MINERVA_BACKUP_ENDPOINT:+1} \
  DEV_CLUSTER_STATE_DIR=$STATE/bootstrap DEV_CLUSTER_KUBECONFIG=$(kc platform) \
    DEV_CLUSTER_CLI_PROFILE=${MINERVA_OPERATOR_PROFILE:-vultr} DEV_WORKLOAD_CLUSTERS=$IDS \
    DEV_ACTIVATE_CLUSTERS=0 BOOTSTRAP_APPLY=$HERE/wire.sh "$REPO/deploy/dev/cluster/bootstrap.sh"
  merge_bootstrap
  install_backup_replicator
  [ "$LAYOUT" != combined ] || { log "done"; return; }
  log "done; run the workload helmfiles (again) so they read the new client ids, then check and activate each workload cluster (README)"
}
