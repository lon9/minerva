# shellcheck shell=bash
# The off-cluster replica (OPS-03, ADR-0137), sourced by wire.sh. Opt-in: with
# MINERVA_BACKUP_ENDPOINT, `wire.sh bootstrap` turns the tenant audit archive on and installs
# backup-replicator, which copies the database backups and the archives to that bucket.
#
#   MINERVA_BACKUP_ENDPOINT          S3 endpoint outside the cluster, e.g. https://s3.example.com
#   MINERVA_BACKUP_REGION            its region, e.g. ap-northeast-1 (AWS needs it; default none)
#   MINERVA_BACKUP_BUCKET            bucket there (object lock and lifecycle are its own settings)
#   MINERVA_BACKUP_CREDENTIALS_FILE  ACCESS_KEY_ID= and ACCESS_SECRET_KEY= lines of a key that may
#                                    read, list and write but not delete (default ~/.config/minerva/backup-destination.env)
#
# The passphrase of the replica and the key that signs audit manifests are made once, in
# $STATE/bootstrap, and kept: keep a copy elsewhere, the replica cannot be read without the former.
# The same MINERVA_BACKUP_ENDPOINT must be set for `wire.sh prereqs` of the cluster that runs
# SeaweedFS, which then makes the read-only key the replicator reads with.

MC_REPLICA_NS=paas-storage
MC_ARCHIVE_SIGNING_SECRET=audit-archive-signing-key
MC_ARCHIVE_PUBLIC_KEYS=audit-archive-public-keys
MC_TRAEFIK_WEB=traefik.traefik.svc.cluster.local:8000
MC_TRAEFIK_INTERNAL=traefik-internal.traefik.svc.cluster.local:8001

backup_configured() { [ -n "${MINERVA_BACKUP_ENDPOINT:-}" ]; }

# env_value FILE KEY: the value of the first KEY= line, without a Windows line end.
env_value() { sed -n "s/^$2=//p" "$1" | head -1 | tr -d '\r'; }

require_backup_destination() {
  local file=${MINERVA_BACKUP_CREDENTIALS_FILE:-$HOME/.config/minerva/backup-destination.env}
  BACKUP_ENDPOINT=${MINERVA_BACKUP_ENDPOINT:-}
  BACKUP_BUCKET=${MINERVA_BACKUP_BUCKET:-}
  [[ $BACKUP_ENDPOINT =~ ^https?://[A-Za-z0-9._:/-]+$ ]] || die "MINERVA_BACKUP_ENDPOINT is not a URL: $BACKUP_ENDPOINT"
  [[ ${MINERVA_BACKUP_REGION:-} =~ ^[a-z0-9-]*$ ]] || die "MINERVA_BACKUP_REGION is not a region: $MINERVA_BACKUP_REGION"
  [[ $BACKUP_BUCKET =~ ^[a-z0-9.-]+$ ]] || die "set MINERVA_BACKUP_BUCKET to the bucket at MINERVA_BACKUP_ENDPOINT"
  [ -r "$file" ] || die "cannot read the destination's credentials file $file"
  BACKUP_ACCESS_KEY=$(env_value "$file" ACCESS_KEY_ID)
  BACKUP_SECRET_KEY=$(env_value "$file" ACCESS_SECRET_KEY)
  [ -n "$BACKUP_ACCESS_KEY" ] && [ -n "$BACKUP_SECRET_KEY" ] ||
    die "$file must hold ACCESS_KEY_ID= and ACCESS_SECRET_KEY= lines"
}

# make_offcluster_keys: the replica's passphrase and the audit signing key pair, once. A new
# passphrase would leave the replica unreadable, a new signing key the older manifests unverifiable.
make_offcluster_keys() (
  umask 077
  mkdir -p "$STATE/bootstrap"
  cd "$STATE/bootstrap"
  if [ ! -s backup-encryption.key ]; then
    openssl rand -hex 32 | tr -d '\n' >backup-encryption.key
    log "made the replica's passphrase $PWD/backup-encryption.key: keep a copy outside this machine"
  fi
  [ -s audit-archive-signing.pem ] || openssl genpkey -algorithm ed25519 -out audit-archive-signing.pem
  openssl pkey -in audit-archive-signing.pem -pubout -out audit-archive-public.pem
)

# prepare_offcluster: before bootstrap.sh, everything its `apply-bootstrap` sync and the replicator
# need: the Secrets, the public keys and audit-admin's values that turn the archive on.
prepare_offcluster() {
  backup_configured || return 0
  local env=$STATE/bootstrap/seaweedfs.env source_key source_secret tmp overlay
  require_backup_destination
  source_key=$(env_value "$env" BACKUP_REPLICA_ACCESS_KEY)
  source_secret=$(env_value "$env" BACKUP_REPLICA_SECRET_KEY)
  [ -n "$source_key" ] && [ -n "$source_secret" ] ||
    die "SeaweedFS has no read-only replica key: run 'wire.sh prereqs ${MC_STORAGE_ID:-platform}' again with MINERVA_BACKUP_ENDPOINT set"
  make_offcluster_keys

  make_tmp
  tmp=$MKTMP
  printf '%s' "$source_key" >"$tmp/source-id"
  printf '%s' "$source_secret" >"$tmp/source-secret"
  printf '%s' "$BACKUP_ACCESS_KEY" >"$tmp/destination-id"
  printf '%s' "$BACKUP_SECRET_KEY" >"$tmp/destination-secret"
  ensure_namespaces platform "$MC_REPLICA_NS" audit
  apply_created platform -n "$MC_REPLICA_NS" secret generic backup-replicator-source \
    --from-file=ACCESS_KEY_ID="$tmp/source-id" --from-file=ACCESS_SECRET_KEY="$tmp/source-secret"
  apply_created platform -n "$MC_REPLICA_NS" secret generic backup-replicator-destination \
    --from-file=ACCESS_KEY_ID="$tmp/destination-id" --from-file=ACCESS_SECRET_KEY="$tmp/destination-secret" \
    --from-file=ENCRYPTION_KEY="$STATE/bootstrap/backup-encryption.key"
  apply_created platform -n audit secret generic "$MC_ARCHIVE_SIGNING_SECRET" \
    --from-file=signing.pem="$STATE/bootstrap/audit-archive-signing.pem"
  apply_created platform -n audit configmap "$MC_ARCHIVE_PUBLIC_KEYS" \
    --from-file=public-keys.pem="$STATE/bootstrap/audit-archive-public.pem"

  overlay=$STATE/bootstrap/stack-secrets/overlays/audit-admin/archive.yaml
  mkdir -p "$(dirname "$overlay")"
  # Storage's tenant RPC is on the public entryPoint, IAM's platform RPC on the internal one.
  cat >"$overlay" <<YAML
archive:
  storageAddr: $MC_TRAEFIK_WEB
  iamPlatformAdminAddr: $MC_TRAEFIK_INTERNAL
  publicKeys: {configMapName: $MC_ARCHIVE_PUBLIC_KEYS, key: public-keys.pem}
archiveJob:
  enabled: true
  signingKeySecretRef: {name: $MC_ARCHIVE_SIGNING_SECRET, key: signing.pem}
YAML
}

# install_backup_replicator: after bootstrap.sh, which made its ServiceAccount's client. The chart
# is in no helmfile: an installation without a destination has no replicator.
install_backup_replicator() {
  backup_configured || return 0
  local client source values=$STATE/work/platform/backup-replicator.yaml buckets=sys-database-backups,postgres-backups
  # There the platform Postgres archives straight to the destination (deploy/examples/platform/postgres.yaml).
  [ "$LAYOUT" != combined ] || buckets=sys-database-backups
  require_backup_destination
  client=$(secret_field platform "$MC_REPLICA_NS" backup-replicator-hydra-client client-id)
  [ -n "$client" ] || die "no Hydra client for backup-replicator in $MC_REPLICA_NS"
  source=http://seaweedfs-s3.$MC_REPLICA_NS.svc:8333
  [ -z "${MC_STORAGE_ID:-}" ] || source=https://s3.$PD
  mkdir -p "$(dirname "$values")"
  cat >"$values" <<YAML
clusterName: platform
source:
  endpointURL: "$source"
  credentialsSecret: backup-replicator-source
  buckets: [$buckets]
auditArchives:
  enabled: true
  internalURL: http://$MC_TRAEFIK_INTERNAL
  hydra:
    tokenURL: http://hydra-public.hydra.svc.cluster.local:4444/oauth2/token
    clientID: "$client"
    clientSecretRef: {name: backup-replicator-hydra-client, key: client-secret}
destination:
  endpointURL: "$BACKUP_ENDPOINT"
  region: "${MINERVA_BACKUP_REGION:-}"
  bucket: "$BACKUP_BUCKET"
  credentialsSecret: backup-replicator-destination
YAML
  helm --kubeconfig "$(kc platform)" upgrade --install backup-replicator "$REPO/deploy/helm/backup-replicator" \
    -n "$MC_REPLICA_NS" -f "$values"
}
