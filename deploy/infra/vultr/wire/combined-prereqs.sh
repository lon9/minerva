# shellcheck shell=bash
# shellcheck disable=SC2153 # STATE, PD, OUT, REPO and PLATFORM_ARCH come from wire.sh
# What the combined layout's cluster needs before its helmfile, and its values. Sourced by wire.sh.
#
# Besides what prereqs.sh and offcluster.sh read, prereqs needs MINERVA_BACKUP_ENDPOINT and three files
# with ACCESS_KEY_ID= and ACCESS_SECRET_KEY= lines, one per bucket there:
#   MINERVA_POSTGRES_BACKUP_CREDENTIALS_FILE  both Postgres Clusters (default ~/.config/minerva/postgres-backup.env)
#   MINERVA_ETCD_BACKUP_CREDENTIALS_FILE      etcd snapshots (default ~/.config/minerva/etcd-backup.env)
#   MINERVA_BACKUP_CREDENTIALS_FILE           the replica of tenant data (offcluster.sh)

postgres_backup_file() { echo "${MINERVA_POSTGRES_BACKUP_CREDENTIALS_FILE:-$HOME/.config/minerva/postgres-backup.env}"; }
etcd_backup_file() { echo "${MINERVA_ETCD_BACKUP_CREDENTIALS_FILE:-$HOME/.config/minerva/etcd-backup.env}"; }
replica_backup_file() { echo "${MINERVA_BACKUP_CREDENTIALS_FILE:-$HOME/.config/minerva/backup-destination.env}"; }

# require_combined_inputs: names all that is missing at once, before anything is installed.
require_combined_inputs() {
  local file missing=''
  [ -n "${MINERVA_BACKUP_ENDPOINT:-}" ] || missing+=$'\n  MINERVA_BACKUP_ENDPOINT: an S3 endpoint outside the cluster'
  [ -n "${MINERVA_BACKUP_BUCKET:-}" ] || missing+=$'\n  MINERVA_BACKUP_BUCKET: the bucket of the tenant data replica'
  [ -r "$CF_TOKEN_FILE" ] || missing+=$'\n  '"$CF_TOKEN_FILE: the DNS token"
  for file in seaweedfs seaweedfs-meta; do
    [ -f "$STATE/work/platform/$file.yaml" ] || missing+=$'\n  '"$file.yaml: run 'wire.sh values' first"
  done
  for file in "$(postgres_backup_file)" "$(etcd_backup_file)" "$(replica_backup_file)"; do
    if [ ! -r "$file" ] || [ -z "$(env_value "$file" ACCESS_KEY_ID)" ] || [ -z "$(env_value "$file" ACCESS_SECRET_KEY)" ]; then
      missing+=$'\n  '"$file: ACCESS_KEY_ID= and ACCESS_SECRET_KEY= lines"
    fi
  done
  [ -z "$missing" ] || die "missing, nothing was changed:$missing"
}

# backup_secret NAMESPACE NAME CREDENTIALS_FILE [KUBECTL_CREATE_ARGS...]
backup_secret() {
  local ns=$1 name=$2 file=$3 tmp=$MKTMP
  shift 3
  (
    umask 077
    printf '%s' "$(env_value "$file" ACCESS_KEY_ID)" >"$tmp/id"
    printf '%s' "$(env_value "$file" ACCESS_SECRET_KEY)" >"$tmp/secret"
  )
  apply_created platform -n "$ns" secret generic "$name" --from-file=ACCESS_KEY_ID="$tmp/id" --from-file=ACCESS_SECRET_KEY="$tmp/secret" "$@"
}

# combined_backup_secrets: where the backups go, and the keys made here. They are made once: another
# passphrase would leave the older etcd snapshots unreadable.
combined_backup_secrets() {
  local boot=$STATE/bootstrap
  mkdir -p "$boot"
  [ -s "$boot/etcd-encryption.key" ] || (umask 077; openssl rand -hex 32 | tr -d '\n' >"$boot/etcd-encryption.key")
  [ -s "$boot/seaweedfs-meta.password" ] || (umask 077; openssl rand -hex 24 | tr -d '\n' >"$boot/seaweedfs-meta.password")
  make_tmp
  backup_secret postgres postgres-backup-credentials "$(postgres_backup_file)"
  backup_secret paas-storage seaweedfs-meta-backup-credentials "$(postgres_backup_file)"
  backup_secret kube-system etcd-snapshot-destination "$(etcd_backup_file)" --from-file=ENCRYPTION_KEY="$boot/etcd-encryption.key"
  printf seaweedfs >"$MKTMP/username"
  apply_created platform -n paas-storage secret generic seaweedfs-meta-seaweedfs --type=kubernetes.io/basic-auth \
    --from-file=username="$MKTMP/username" --from-file=password="$boot/seaweedfs-meta.password"
}

install_longhorn() {
  log "platform: Longhorn $MC_LONGHORN_VERSION"
  make_tmp
  mc_longhorn_values >"$MKTMP/longhorn.yaml"
  helm --kubeconfig "$(kc platform)" upgrade --install longhorn longhorn --repo https://charts.longhorn.io \
    --version "$MC_LONGHORN_VERSION" -n longhorn-system --create-namespace -f "$MKTMP/longhorn.yaml" --wait --timeout 15m >/dev/null
  # One default class. If a k3s upgrade marks its own again, Kubernetes takes the newer one: Longhorn's.
  k platform annotate storageclass local-path storageclass.kubernetes.io/is-default-class=false --overwrite >/dev/null
}

# sync_release NAME: one release of the helmfile ahead of the others.
sync_release() { (eval "$(step_env platform)" && helmfile -f "$REPO/deploy/helmfile/helmfile.yaml.gotmpl" -l "name=$1" sync); }

# The filer's metadata Postgres needs its operator, and SeaweedFS needs that Postgres.
install_combined_storage() {
  sync_release cloudnative-pg
  sync_release plugin-barman-cloud
  log "platform: seaweedfs-meta (the filer's metadata)"
  # The chart's Job waits for the new Postgres: give it the time a first install takes, not 280 seconds.
  helm --kubeconfig "$(kc platform)" upgrade --install seaweedfs-meta "$REPO/deploy/helm/postgres" -n paas-storage \
    -f "$STATE/work/platform/seaweedfs-meta.yaml" --set revokePublicConnect.timeoutSeconds=840 --timeout 15m >/dev/null
  k platform -n paas-storage wait cluster/seaweedfs-meta --for=condition=Ready --timeout=900s >/dev/null ||
    die "seaweedfs-meta is not Ready (kubectl -n paas-storage describe cluster seaweedfs-meta)"
  install_seaweedfs platform "$STATE/work/platform/seaweedfs.yaml"
}

# apply_oidc_proxy: the jwks_url of the cluster list (mc_combined_values project-admin). The apiserver
# gives its keys only to a caller with a token; this Pod passes on those public keys alone.
apply_oidc_proxy() {
  local image
  image=$(sed -n 's/^KUBECTL_IMAGE=//p' "$REPO/deploy/dev/cluster/versions.env")
  sed "s|KUBECTL_IMAGE|$image|" "$REPO/deploy/dev/cluster/k8s-oidc-proxy.yaml" | k platform apply -f - >/dev/null
  k platform -n iam rollout status deploy/k8s-oidc-proxy --timeout=300s >/dev/null
}

# combined_nats_tenant: the Secrets of the tenant NATS, with copies of its operator's two keys in the
# saved keys: nothing else outside the cluster has them. A cluster without them gets them back first,
# because the generator would make another operator, whom the existing accounts do not trust.
combined_nats_tenant() {
  local name file key
  mkdir -p "$STATE/bootstrap"
  for name in operator operator-identity; do
    file=$STATE/bootstrap/nats-$name.json
    if [ -s "$file" ] && ! k platform -n pubsub get secret "$name" >/dev/null 2>&1; then
      log "platform: the saved NATS key $name"
      k platform create -f "$file" >/dev/null
    fi
  done
  dev_stack platform pre_install_nats_tenant
  for name in operator operator-identity; do
    key=$(k platform -n pubsub get secret "$name" -o json) || die "no Secret pubsub/$name to keep a copy of"
    # Through a new file: an interrupted run must not leave half a key in place of a good copy.
    (umask 077; jq --arg name "$name" '{apiVersion: "v1", kind: "Secret", metadata: {name: $name, namespace: "pubsub", labels: .metadata.labels}, type: (.type // "Opaque"), data}' \
      <<<"$key" >"$STATE/bootstrap/nats-$name.json.new")
    mv "$STATE/bootstrap/nats-$name.json.new" "$STATE/bootstrap/nats-$name.json"
  done
}

apply_knative() { KNATIVE_REPLICAS=2 KUBECONFIG=$(kc platform) "$REPO/deploy/cluster/knative/apply.sh"; }

prereqs_combined() {
  require_combined_inputs
  # shellcheck disable=SC2046
  ensure_namespaces platform paas-system paas-storage $(manifest_namespaces releases.tsv)
  install_cert_manager platform
  apply_dns01_issuer platform
  vendor_charts cloudnative-pg plugin-barman-cloud kube-state-metrics traefik flagger
  install_longhorn
  combined_backup_secrets
  install_combined_storage

  log "platform: Secrets"
  dev_stack platform provision_secrets
  dev_stack platform ensure_alertmanager_webhook_secret
  dev_stack platform ensure_alertmanager_heartbeat_secret
  dev_stack platform ensure_alertmanager_bridge_secrets
  dev_stack platform write_login_overlay
  dev_stack platform write_github_app_overlay
  dev_stack platform pre_install_valkey
  combined_nats_tenant
  merge_bootstrap
  [ -f "$STATE/work/platform/bootstrap/iam-admin.yaml" ] ||
    log "WARNING: no login provider (write $STATE/bootstrap/login.env and rerun): nobody can sign in, so no bootstrap"

  log "platform: certificates of tenant NATS and *.apps.$PD (DNS-01), and the custom domain issuer"
  mc_nats_certificate "$PD" | k platform apply -f - >/dev/null
  mc_apps_certificate "apps.$PD" | k platform apply -f - >/dev/null
  sed -e "s#__ACME_EMAIL__#$MINERVA_ACME_EMAIL#" -e "s#https://acme-v02.api.letsencrypt.org/directory#$ACME_SERVER#" \
    "$REPO/deploy/cluster/cert-manager/custom-domains-clusterissuer.yaml" | k platform apply -f - >/dev/null
  wait_certificate platform nats-tenant nats-tenant
  wait_certificate platform traefik apps-wildcard
  mc_platform_coredns "$PD" | k platform apply -f - >/dev/null
  restart_coredns platform
  # That name is the Service itself, which no Environment's own rules open.
  k platform apply -f "$REPO/deploy/dev/cluster/tenant-nats-egress.yaml" >/dev/null

  log "platform: the signing keys of the cluster's ServiceAccounts, for IAM"
  apply_oidc_proxy

  log "platform: Knative Serving"
  apply_knative
  log "keep copies of $STATE/bootstrap outside this machine and the cluster (docs/guides/production-install.md, 3)"
}

# output_list JQ_PATH: the strings of an optional list, space separated.
output_list() { jq -r "[$1 // [] | .[]] | join(\" \")" <<<"$OUT"; }
combined_public_ips() { jq -r '[.servers.value[].public_ip // empty] | join(" ")' <<<"$OUT"; }
combined_private_ips() { jq -r '[.servers.value[].private_ip] | join(" ")' <<<"$OUT"; }

step_values_combined() {
  require_image_registry
  [ -n "${MINERVA_BACKUP_ENDPOINT:-}" ] || die "set MINERVA_BACKUP_ENDPOINT to the S3 endpoint outside the cluster"
  rm -rf "$STATE/work/base" "$STATE/work/shared"
  MC_LB_MANAGEMENT=$(output_list .load_balancers.value.management) MC_LB_TENANT=$(output_list .load_balancers.value.tenant) \
    MC_NODE_PUBLIC_IPS=$(combined_public_ips) MC_NODE_PRIVATE_IPS=$(combined_private_ips) MC_BACKUP_ENDPOINT=$MINERVA_BACKUP_ENDPOINT MC_BACKUP_REGION=${MINERVA_BACKUP_REGION:-} \
    MC_POSTGRES_BACKUP_BUCKET=${MINERVA_POSTGRES_BACKUP_BUCKET:-} \
    mc_render_combined "$STATE/work" "$PD" "$IMAGE_REGISTRY" "${MINERVA_IMAGE_TAG:-$MC_DEV_IMAGE_TAG}" "$PLATFORM_ARCH" ||
    die "the values were not rendered (load_balancers in the outputs: servers.sh)"
  log "values under $STATE/work (use: wire.sh env platform)"
}
