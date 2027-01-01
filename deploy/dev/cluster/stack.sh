#!/usr/bin/env bash
# Install the control-plane stack (docs/todo/kind-stack-implementation-todo.md) onto the
# kind dev cluster with Helm only: `stack.sh up` (default), `infra` (just the cluster base
# the host-run stack needs: CRDs, Traefik, Flagger), `workload` (only the workload-cluster
# releases, for a second kind cluster: DEV_CLUSTER_NAME=minerva-dev-wl2 stack.sh workload),
# `storage` (SeaweedFS onto a cluster that serves as the separate Storage cluster, DEV_STORAGE_CLUSTER),
# `nats` (the Tenant NATS onto a cluster that serves as the separate NATS cluster, DEV_NATS_CLUSTER),
# `down` or `forward`.
#
# What is installed, in which order and with which values is data, not code:
# stack-values/releases.tsv (order; releases-workload.tsv for `workload`) and
# stack-values/<release>.yaml (values; clusters/<cluster>/<release>.yaml layered on top).
# Credentials are generated once into the gitignored state directory and only
# ever reach the cluster as Secrets; values files hold Secret names, never values.
# Idempotent: every step is `helm upgrade --install` / `kubectl apply`.
#
# Uses the dedicated kubeconfig of up.sh and never touches the default one.
set -euo pipefail

# BASH_SOURCE, not $0: with STACK_LIB_ONLY=1 another script sources this one for its functions
# (deploy/infra/vultr/wire/prereqs.sh reuses the secret generation).
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)
HERE=$ROOT/deploy/dev/cluster
VALUES=$HERE/stack-values
CLUSTER=${DEV_CLUSTER_NAME:-minerva-dev}
# The cluster's id as the Platform knows it (kube-clusters.sh, workload-identity.sh): the name without
# the minerva-dev- prefix. stack-values/clusters/<id>/ holds its values.
CLUSTER_ID=${CLUSTER#minerva-dev-}
STATE_DIR=${DEV_CLUSTER_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/minerva/dev-cluster}
# Same naming as up.sh: the default cluster keeps the historical path, every other has its own.
if [ "$CLUSTER" = minerva-dev ]; then kubeconfig_name=kubeconfig; else kubeconfig_name=kubeconfig-$CLUSTER; fi
export KUBECONFIG=${DEV_CLUSTER_KUBECONFIG:-$STATE_DIR/$kubeconfig_name}
NODES=("$CLUSTER-control-plane" "$CLUSTER-worker")
# Which manifest the release helpers read, and which optional features (comma separated; only
# database) the workload manifest's 4th column may ask for. Knative is not one: the orchestrator's
# pre-install hook always installs it.
MANIFEST=releases.tsv
WORKLOAD_FEATURES=${WORKLOAD_FEATURES:-}
SECRETS_DIR=$STATE_DIR/stack-secrets
# shellcheck source=versions.env
. "$HERE/versions.env"
IMAGE_REGISTRY=${IMAGE_REGISTRY:-ghcr.io/minerva}
IMAGE_TAG=${IMAGE_TAG:-0.1.0}
# The tenant default hostnames are <slug>.<APPS_DOMAIN>; localtest.me resolves to 127.0.0.1.
APPS_DOMAIN=${APPS_DOMAIN:-apps.localtest.me}
# DEV_TRACING=1 installs jaeger and otel-collector and makes every service export its spans. Off by
# default: Jaeger alone holds about 500MB. Set it on every `up` (and `workload`) that should keep it.
TRACING_RELEASES="otel-collector jaeger"
# The otel-collector Service (monitoring); passed as otlpEndpoint to every chart that takes one.
OTLP_ENDPOINT=http://otel-collector.monitoring.svc.cluster.local:4317
# Namespaces owned by someone else (up.sh, kube); `down` must not delete them.
KEEP_NAMESPACES=" kube-system default traefik paas-system paas-storage storage registry "

if [ -z "${STACK_LIB_ONLY:-}" ]; then
  for tool in kubectl helm docker kind openssl; do
    command -v "$tool" >/dev/null || { echo "missing required tool: $tool" >&2; exit 1; }
  done
  kubectl cluster-info >/dev/null 2>&1 || { echo "dev cluster not reachable; run 'make dev-cluster-up' first" >&2; exit 1; }
fi
umask 077
mkdir -p "$SECRETS_DIR"

# release chart namespace, comment lines skipped. A line with a 4th column (a feature) is listed
# only when WORKLOAD_FEATURES contains it.
releases() {
  grep -vE '^\s*(#|$)' "$VALUES/$MANIFEST" | while read -r name chart ns feature; do
    # The Tenant NATS lives in another cluster (`stack.sh nats`); the Platform only dials it.
    if [ "$name" = nats-tenant ] && [ -n "${DEV_NATS_CLUSTER:-}" ]; then continue; fi
    if [ -z "${DEV_TRACING:-}" ] && [[ " $TRACING_RELEASES " == *" $name "* ]]; then continue; fi
    if [ -z "$feature" ] || [[ ",$WORKLOAD_FEATURES," == *",$feature,"* ]]; then echo "$name $chart $ns"; fi
  done
}

# secret_value ID: a random value, generated once and kept in the state dir so a
# re-run reuses it (a regenerated DB password would no longer match its role).
secret_value() {
  local f=$SECRETS_DIR/$1
  [ -s "$f" ] || openssl rand -hex 24 >"$f"
  cat "$f"
}

# master_key ID: 32 random bytes, base64 (the format IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF wants).
master_key() {
  local f=$SECRETS_DIR/master-key-$1
  [ -s "$f" ] || openssl rand -base64 32 >"$f"
  cat "$f"
}

ensure_namespace() { kubectl get namespace "$1" >/dev/null 2>&1 || kubectl create namespace "$1" >/dev/null; }

# apply_secret NS NAME TYPE KEY=VALUE...: values go through files, not argv.
apply_secret() {
  local ns=$1 name=$2 type=$3 d kv k
  shift 3
  d=$(mktemp -d)
  local args=()
  for kv in "$@"; do
    k=${kv%%=*}
    printf '%s' "${kv#*=}" >"$d/$k"
    args+=("--from-file=$k=$d/$k")
  done
  kubectl -n "$ns" create secret generic "$name" --type="$type" "${args[@]}" --dry-run=client -o yaml |
    kubectl apply -f - >/dev/null
  rm -r "$d"
}
ensure_secret() { local ns=$1 name=$2; shift 2; apply_secret "$ns" "$name" Opaque "$@"; }
# ensure_secret_if_absent NS NAME KEY=VALUE...: a placeholder that a later bootstrap
# step replaces; a re-run must not overwrite what that step stored.
ensure_secret_if_absent() {
  kubectl -n "$1" get secret "$2" >/dev/null 2>&1 || ensure_secret "$@"
}
ensure_basic_auth() { apply_secret "$1" "$2" kubernetes.io/basic-auth "username=$3" "password=$(secret_value "$4")"; }
ensure_configmap() { :; }

# seaweedfs_value KEY: a value storage.sh generated into the state dir (`make dev-cluster-up`).
seaweedfs_value() {
  local v
  v=$(sed -n "s/^$1=//p" "$STATE_DIR/seaweedfs.env" 2>/dev/null)
  [ -n "$v" ] || { echo "$1 missing from $STATE_DIR/seaweedfs.env; rerun 'make dev-cluster-up'" >&2; exit 1; }
  printf '%s' "$v"
}

# DEV_PG_POOLER=1 sends every service through the postgres chart's PgBouncer Pooler (session mode, so
# LISTEN and advisory locks keep working); write_postgres_pooler_overlay enables it on the release.
PG_HOST=postgres-rw.postgres.svc.cluster.local:5432
# DEV_PG_TX_POOLER=1 (implies DEV_PG_POOLER) also enables the transaction-mode Pooler and sends iam-authz,
# the pilot service that uses no LISTEN, advisory lock or SET, through it (scalability-design 4.2).
[ -n "${DEV_PG_TX_POOLER:-}" ] && DEV_PG_POOLER=1
[ -n "${DEV_PG_POOLER:-}" ] && PG_HOST=postgres-pooler-rw.postgres.svc.cluster.local:5432
# pg_tx_dsn DB: like pg_dsn but through the tx Pooler; pgx's prepared-statement cache needs cache_describe there.
pg_tx_dsn() { echo "postgres://$1:$(secret_value "pg-$1")@postgres-pooler-tx-rw.postgres.svc.cluster.local:5432/$1?sslmode=require&default_query_exec_mode=cache_describe"; }
# pg_direct_dsn DB: like pg_dsn but straight to the primary, bypassing every Pooler (for LISTEN).
pg_direct_dsn() { echo "postgres://$1:$(secret_value "pg-$1")@postgres-rw.postgres.svc.cluster.local:5432/$1?sslmode=require"; }
# pg_dsn DB: the DSN of the DB's own role (password from the postgres-<db> Secret).
pg_dsn() { echo "postgres://$1:$(secret_value "pg-$1")@$PG_HOST/$1?sslmode=require"; }

# clickhouse_users_xml: the three least-privilege audit users with generated
# passwords (deploy/dev/compose/clickhouse/users.d/audit_users.xml carries the grants).
clickhouse_users_xml() {
  local src=$ROOT/deploy/dev/compose/clickhouse/users.d/audit_users.xml u out
  out=$(cat "$src")
  for u in audit_runtime audit_prune audit_migrate; do
    out=${out//<password>$u<\/password>/<password>$(secret_value "ch-$u")<\/password>}
  done
  printf '%s' "$out"
}

# ch_dsn USER [PATH]: the native-protocol DSN of a generated ClickHouse user.
ch_dsn() { echo "clickhouse://$1:$(secret_value "ch-$1")@clickhouse.clickhouse.svc.cluster.local:9000${2:-}"; }

# TX_SERVICES: "<release> <namespace> <db> <values key holding the DSN refs>" for the services that run
# on the transaction-mode Pooler. They migrate in a separate Job (golang-migrate takes a session advisory
# lock, ADR-0143), so each keeps its session <db>-database Secret as the migrate URL and runtime uses <db>-tx-database.
TX_SERVICES=(
  "organization-admin organization organization migrationJob"
  "ai-admin ai ai migrationJob"
  "secret-admin secret secret migrationJob"
  "manifest-admin manifest manifest migrationJob"
  "routing-admin routing routing migrationJobConfig"
  "pubsub-admin pubsub pubsub migrationJobConfig"
  "iam-admin iam iam migrationJob"
  "audit-writer audit audit runtimeOnly"
  "hydra hydra hydra hydraDsn"
)
ensure_tx_database_secrets() {
  [ -n "${DEV_PG_TX_POOLER:-}" ] || return 0
  local rel ns db _k
  for e in "${TX_SERVICES[@]}"; do
    read -r rel ns db _k <<<"$e"
    ensure_secret "$ns" "$db-tx-database" "url=$(pg_tx_dsn "$db")"
  done
}

provision_secrets() {
  # Postgres: one login role per database; the chart reads postgres-<db>.
  # The platform Postgres' backup key: static, scoped to its own bucket (see the postgres chart's `backup`).
  ensure_secret postgres postgres-backup-s3 "ACCESS_KEY_ID=$(seaweedfs_value POSTGRES_BACKUP_ACCESS_KEY)" "ACCESS_SECRET_KEY=$(seaweedfs_value POSTGRES_BACKUP_SECRET_KEY)"
  ensure_basic_auth postgres postgres-iam iam pg-iam
  ensure_basic_auth postgres postgres-project project pg-project
  ensure_basic_auth postgres postgres-organization organization pg-organization
  ensure_basic_auth postgres postgres-audit audit pg-audit
  ensure_basic_auth postgres postgres-notification notification pg-notification
  ensure_basic_auth postgres postgres-routing routing pg-routing
  ensure_basic_auth postgres postgres-pubsub pubsub pg-pubsub
  ensure_basic_auth postgres postgres-metering metering pg-metering
  ensure_basic_auth postgres postgres-ai ai pg-ai
  ensure_basic_auth postgres postgres-secret secret pg-secret
  ensure_basic_auth postgres postgres-manifest manifest pg-manifest
  ensure_basic_auth postgres postgres-hydra hydra pg-hydra

  ensure_secret iam iam-database "url=$(pg_dsn iam)"
  [ -z "${DEV_PG_TX_POOLER:-}" ] || ensure_secret iam iam-authz-database "url=$(pg_tx_dsn iam)"
  ensure_secret iam iam-admin-master-key "key=$(master_key iam-admin)"

  # IAM Admin's own Hydra client needs an authenticated Platform Operator to create
  # (Phase 2). Until then the chart gets a placeholder, so the rest of the stack installs.
  ensure_secret_if_absent iam iam-admin-hydra-client "secret=bootstrap-placeholder"
  # The Hydra jwt-bearer client IAM Admin exchanges projected tokens with: its secret is
  # generated here and bootstrap.sh registers the client with it (no Operator login needed).
  ensure_secret iam workload-identity-exchanger "secret=$(secret_value workload-identity-exchanger)"

  ensure_tx_database_secrets
  ensure_secret notification notification-database "url=$(pg_dsn notification)"
  [ -z "${DEV_PG_POOLER:-}" ] || ensure_secret notification notification-listen-database "url=$(pg_direct_dsn notification)"
  ensure_secret_if_absent notification notification-admin-hydra-client "secret=bootstrap-placeholder"
  ensure_secret_if_absent notification notification-worker-hydra-client "secret=bootstrap-placeholder"
  # Seals the webhook URLs of notification destinations (ADR-0135). notification-worker opens them
  # for delivery with the same key, so one Secret in the namespace serves both.
  ensure_secret notification notification-destination-master-key "key=$(master_key notification-destination)"
  ensure_secret_if_absent paas-system orchestrator-notification-hydra-client "secret=bootstrap-placeholder"

  ensure_secret organization organization-database "url=$(pg_dsn organization)"
  ensure_secret_if_absent organization organization-admin-hydra-client "secret=bootstrap-placeholder"

  ensure_secret project project-database "url=$(pg_dsn project)"
  ensure_secret_if_absent project project-admin-hydra-client "secret=bootstrap-placeholder"

  ensure_secret_if_absent storage storage-admin-hydra-client "secret=bootstrap-placeholder"
  ensure_secret_if_absent audit audit-admin-hydra-client "secret=bootstrap-placeholder"

  # Application execution platform: trusted ServiceAccounts, created by bootstrap.sh.
  # build-admin and build-controller share the Build Service's one client.
  ensure_secret_if_absent config config-admin-hydra-client "secret=bootstrap-placeholder"
  ensure_secret_if_absent application application-admin-hydra-client "secret=bootstrap-placeholder"
  ensure_secret_if_absent release release-admin-hydra-client "secret=bootstrap-placeholder"
  ensure_secret_if_absent build build-hydra-client "secret=bootstrap-placeholder"
  ensure_secret_if_absent workloadobs workloadobs-admin-hydra-client "secret=bootstrap-placeholder"
  # database-admin and database-backup-credentials authenticate as one ServiceAccount (the
  # backup bucket is named after the verified service, ADR-0092).
  ensure_secret_if_absent database database-admin-hydra-client "secret=bootstrap-placeholder"
  # kv-admin: a trusted ServiceAccount of its own (state lives in the KVStore CRDs and Secrets).
  ensure_secret_if_absent kv kv-admin-hydra-client "secret=bootstrap-placeholder"
  # workspace-admin: a trusted ServiceAccount of its own (state lives in the Workspace CRDs).
  ensure_secret_if_absent workspace workspace-admin-hydra-client "secret=bootstrap-placeholder"
  # metering-admin: its own database role (db/metering is Postgres) and trusted ServiceAccount.
  ensure_secret metering metering-database "url=$(pg_dsn metering)"
  ensure_secret_if_absent metering metering-admin-hydra-client "secret=bootstrap-placeholder"

  # ai-admin: its own database role (its migration Job owns the schema), the master key that seals
  # stored provider API keys, and a trusted ServiceAccount.
  ensure_secret ai ai-database "url=$(pg_dsn ai)"
  ensure_secret ai ai-admin-master-key "key=$(master_key ai-admin)"
  ensure_secret_if_absent ai ai-admin-hydra-client "secret=bootstrap-placeholder"

  # secret-admin: its own database role, a master key shared with no other service (it seals the
  # secret values, ADR-0153), and a trusted ServiceAccount that sends its audit events.
  ensure_secret secret secret-database "url=$(pg_dsn secret)"
  ensure_secret secret secret-admin-master-key "key=$(master_key secret-admin)"
  ensure_secret_if_absent secret secret-admin-hydra-client "secret=bootstrap-placeholder"

  # manifest-admin: its own database role (registered templates) and a trusted ServiceAccount
  # that sends its audit events.
  ensure_secret manifest manifest-database "url=$(pg_dsn manifest)"
  ensure_secret_if_absent manifest manifest-admin-hydra-client "secret=bootstrap-placeholder"

  # pubsub-admin: its own database role (its migration Job owns the schema) and trusted
  # ServiceAccount. The Tenant NATS Secrets come from pre_install_nats_tenant.
  ensure_secret pubsub pubsub-database "url=$(pg_dsn pubsub)"
  ensure_secret_if_absent pubsub pubsub-admin-hydra-client "secret=bootstrap-placeholder"

  # routing-admin: its own database role (its migration Job owns the schema) and trusted
  # ServiceAccount. routing-controller has no credentials: it only talks to the apiserver.
  ensure_secret routing routing-database "url=$(pg_dsn routing)"
  ensure_secret_if_absent routing routing-admin-hydra-client "secret=bootstrap-placeholder"

  # function-admin and the trigger dispatcher: trusted ServiceAccounts, one client each. Neither
  # has a database (state lives in the Function CRDs).
  ensure_secret_if_absent function function-admin-hydra-client "secret=bootstrap-placeholder"
  ensure_secret_if_absent function function-trigger-dispatcher-hydra-client "secret=bootstrap-placeholder"

  # registry-admin signs docker tokens with an EC key; zot verifies them with its certificate.
  # Generated once: a new key invalidates outstanding tokens.
  local key=$SECRETS_DIR/registry-token-key.pem cert=$SECRETS_DIR/registry-token-cert.pem
  if [ ! -s "$key" ] || [ ! -s "$cert" ]; then
    openssl ecparam -name prime256v1 -genkey -noout -out "$key"
    openssl req -new -x509 -key "$key" -out "$cert" -days 3650 -subj "/CN=minerva-dev-registry"
  fi
  ensure_secret registry registry-token-key "tls.key=$(cat "$key")"
  ensure_secret registry zot-token-cert "tls.crt=$(cat "$cert")"
  ensure_secret_if_absent registry registry-admin-hydra-client "secret=bootstrap-placeholder"
  # zot's sidecar reads a copy of registry-admin's client; bootstrap.sh fills both.
  ensure_secret_if_absent registry registry-hydra-client "client-id=bootstrap-placeholder" "client-secret=bootstrap-placeholder"

  ensure_secret audit audit-database "url=$(pg_dsn audit)"
  ensure_secret audit audit-clickhouse-dsn \
    "runtime=$(ch_dsn audit_runtime /audit)" "migrate=$(ch_dsn audit_migrate)"

  # SeaweedFS's admin identity is generated by up.sh (storage.sh) into seaweedfs.env.
  # shellcheck source=/dev/null
  ( source "$STATE_DIR/seaweedfs.env"
    ensure_secret storage storage-cell-default \
      "s3-access-key=$S3_ACCESS_KEY" "s3-secret-key=$S3_SECRET_KEY" \
      "sts-access-key=$S3_ACCESS_KEY" "sts-secret-key=$S3_SECRET_KEY" "sts-role-arn=arn:aws:iam::role/TenantAccess" )

  ensure_secret hydra hydra-database "dsn=$(pg_dsn hydra)&max_conns=5&max_idle_conns=5"
  ensure_secret hydra hydra-system "secret=$(secret_value hydra-system)"

  ensure_secret clickhouse clickhouse-users "users.xml=$(clickhouse_users_xml)"
  ensure_secret clickhouse clickhouse-ddl "password=$(secret_value ch-audit_migrate)"
}

# kind load docker-image, skipped when the nodes already hold this build. kind's own
# "already present" check compares Docker's image ID with containerd's; under Docker's
# containerd image store the former is the manifest digest and the latter the config
# digest, so it never matches and every run re-imports every image. Record the local ID
# that was last loaded instead (a rebuild changes it) and also require the image on
# every node, so a recreated cluster loads again.
load_image() {
  local ref=$1 id stamp node missing=
  id=$(docker image inspect --format '{{.Id}}' "$ref")
  stamp=$STATE_DIR/loaded-images/$CLUSTER/${ref//[\/:]/_}
  if [ "$(cat "$stamp" 2>/dev/null)" = "$id" ]; then
    for node in "${NODES[@]}"; do
      docker exec "$node" crictl inspecti "$ref" >/dev/null 2>&1 || missing=1
    done
    [ -z "$missing" ] && return 0
  fi
  kind load docker-image "$ref" --name "$CLUSTER"
  mkdir -p "${stamp%/*}" && printf '%s' "$id" >"$stamp"
}

# Images the values files ask for from $IMAGE_REGISTRY: build the missing ones
# (serialised, AGENTS.md) and load them into the kind nodes.
load_images() {
  local chart svc ref
  while read -r _ chart _; do
    # zot is upstream's image; only its credentials sidecar is ours (below).
    [ "$chart" = zot ] && continue
    # One values file may name several of our images (function: admin and dispatcher; orchestrator
    # also names the Function invoker, by functionInvokerImage).
    while read -r svc; do
      ref=$IMAGE_REGISTRY/$svc:$IMAGE_TAG
      if [ -n "${FORCE_BUILD:-}" ] || ! docker image inspect "$ref" >/dev/null 2>&1; then
        (cd "$ROOT" && mkdir -p tmp && flock tmp/air-build.lock make "image-$svc" IMAGE_REGISTRY="$IMAGE_REGISTRY" IMAGE_TAG="$IMAGE_TAG")
      fi
      load_image "$ref"
    done < <(sed -nE "s#^[[:space:]]*(repository|functionInvokerImage):[[:space:]]+$IMAGE_REGISTRY/([a-z0-9-]+)(:[^[:space:]]+)?[[:space:]]*\$#\2#p" "$VALUES/$chart.yaml" 2>/dev/null | sort -u)
  done < <(releases)
  # zot's credentials sidecar (ADR-0093): its Makefile target is not image-<chart>.
  ref=$IMAGE_REGISTRY/registry-s3-credentials:$IMAGE_TAG
  if [ -n "${FORCE_BUILD:-}" ] || ! docker image inspect "$ref" >/dev/null 2>&1; then
    (cd "$ROOT" && mkdir -p tmp && flock tmp/air-build.lock make image-registry-s3-credentials \
      REGISTRY_S3_CREDENTIALS_IMAGE="$ref")
  fi
  load_image "$ref"
  load_build_images
}

# Build Pods run upstream images pinned by digest in build-controller.yaml (ADR-0091);
# pull them into the nodes' containerd here so a Build never waits on a registry.
# `kind load` is not used: it imports a multi-arch image under its platform manifest's
# digest, so a reference pinned to the index digest would not match and pull anyway.
# buildpacksRunImage is not pulled: `crane pull` fetches it inside the Build Pod.
load_build_images() {
  local ref node
  while read -r ref; do
    for node in "${NODES[@]}"; do
      docker exec "$node" crictl pull "$ref" >/dev/null
    done
  done < <(
    sed -nE 's/^[[:space:]]+(buildkit|buildpacks|git|push)Image:[[:space:]]+(\S+).*/\2/p' "$VALUES/build-controller.yaml"
    # The Function builder: `image:` under functionBuildpacks (its run image is fetched in the Pod).
    awk '/^[[:space:]]+functionBuildpacks:/ {f=1; next} f && /^[[:space:]]+image:/ {print $2; exit}' "$VALUES/build-controller.yaml"
  )
}

# Values that only exist after the stack runs (a ServiceAccount's Hydra client id,
# the login provider) are layered on as $OVERLAYS/<release>/*.yaml, last. They are
# written by write_login_overlay below and by bootstrap.sh; no secret is ever in
# them (those are Secrets).
OVERLAYS=$SECRETS_DIR/overlays
# shellcheck source=kube-clusters.sh
. "$HERE/kube-clusters.sh"

# write_login_overlay: when $STATE_DIR/login.env exists (mode 0600, written by hand;
# see docs/guides/RUNBOOK.md), write an iam-admin values overlay that enables the external
# login providers and the bootstrap Operator. Each client secret reaches the cluster
# only as its own Secret (iam-login-google, iam-login-github). Writes nothing without
# the file, so the stack still installs (without a usable login).
# Without login.env, the repo's .env (the host dev setup) is the fallback: its
# IAM_ADMIN_LOGIN_PROVIDERS client ids, LOGIN_*_CLIENT_SECRET and
# IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL are reused. Each provider's redirect URL
# (http://localhost:8000/iam/login/callback) must be registered at the provider.
# Expected keys: BOOTSTRAP_OPERATOR_EMAIL (and BOOTSTRAP_OPERATOR_PROVIDER when
# more than one provider is set), plus at least one provider pair:
# LOGIN_GOOGLE_CLIENT_ID/LOGIN_GOOGLE_CLIENT_SECRET (OIDC) and/or
# LOGIN_GITHUB_CLIENT_ID/LOGIN_GITHUB_CLIENT_SECRET (a GitHub OAuth App, ADR-0120).
# dotenv_login_vars prints shell assignments for the LOGIN_*/BOOTSTRAP_OPERATOR_EMAIL
# keys derived from the repo .env. Only the needed keys are read (the file is never
# sourced) and values are shell-quoted.
dotenv_login_vars() {
  python3 -I - "$ROOT/.env" <<'PY'
import json, shlex, sys

env = {}
for line in open(sys.argv[1], encoding="utf-8"):
    line = line.strip()
    if not line or line.startswith("#") or "=" not in line:
        continue
    k, v = line.split("=", 1)
    env[k.strip()] = v.strip().strip("'\"")

def emit(k, v):
    if v:
        print(f"{k}={shlex.quote(v)}")

try:
    providers = json.loads(env.get("IAM_ADMIN_LOGIN_PROVIDERS", "[]"))
except ValueError:
    providers = []
for p in providers:
    pid = p.get("id", "").upper()
    if pid in ("GOOGLE", "GITHUB") and p.get("client_id"):
        emit(f"LOGIN_{pid}_CLIENT_ID", p["client_id"])
        emit(f"LOGIN_{pid}_CLIENT_SECRET", env.get(f"LOGIN_{pid}_CLIENT_SECRET", ""))
emit("BOOTSTRAP_OPERATOR_EMAIL", env.get("IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL", ""))
emit("BOOTSTRAP_OPERATOR_PROVIDER", env.get("IAM_ADMIN_BOOTSTRAP_OPERATOR_PROVIDER", ""))
PY
}

write_login_overlay() {
  local f=$STATE_DIR/login.env out=$OVERLAYS/iam-admin/login.yaml
  if [ ! -s "$f" ] && [ ! -s "$ROOT/.env" ]; then return 0; fi
  mkdir -p "$OVERLAYS/iam-admin"
  # shellcheck disable=SC1090
  (if [ -s "$f" ]; then . "$f"; else eval "$(dotenv_login_vars)"; f=$ROOT/.env; fi
   : "${BOOTSTRAP_OPERATOR_EMAIL:?missing in $f}"
   entries=() secret_env=""
   if [ -n "${LOGIN_GOOGLE_CLIENT_ID:-}" ]; then
     : "${LOGIN_GOOGLE_CLIENT_SECRET:?missing in $f}"
     ensure_secret iam iam-login-google "key=$LOGIN_GOOGLE_CLIENT_SECRET"
     entries+=("$(printf '{"id":"google","type":"oidc","display_name":"Google","issuer":"https://accounts.google.com","client_id":"%s","client_secret_ref":"env:LOGIN_GOOGLE_CLIENT_SECRET"}' "$LOGIN_GOOGLE_CLIENT_ID")")
     secret_env+="  - name: LOGIN_GOOGLE_CLIENT_SECRET
    secretRef: {name: iam-login-google, key: key}
"
   fi
   if [ -n "${LOGIN_GITHUB_CLIENT_ID:-}" ]; then
     : "${LOGIN_GITHUB_CLIENT_SECRET:?missing in $f}"
     ensure_secret iam iam-login-github "key=$LOGIN_GITHUB_CLIENT_SECRET"
     entries+=("$(printf '{"id":"github","type":"github","display_name":"GitHub","client_id":"%s","client_secret_ref":"env:LOGIN_GITHUB_CLIENT_SECRET"}' "$LOGIN_GITHUB_CLIENT_ID")")
     secret_env+="  - name: LOGIN_GITHUB_CLIENT_SECRET
    secretRef: {name: iam-login-github, key: key}
"
   fi
   [ ${#entries[@]} -gt 0 ] || { echo "no login provider in $f (set LOGIN_GOOGLE_* and/or LOGIN_GITHUB_*)" >&2; exit 1; }
   providers=$(IFS=,; printf '[%s]' "${entries[*]}")
   # The bootstrap Operator is pinned to one provider (CF-05). With a single
   # provider it is that one; with both, BOOTSTRAP_OPERATOR_PROVIDER must say which.
   if [ -z "${BOOTSTRAP_OPERATOR_PROVIDER:-}" ]; then
     [ ${#entries[@]} -eq 1 ] || { echo "BOOTSTRAP_OPERATOR_PROVIDER (google or github) is required in $f when several login providers are set" >&2; exit 1; }
     if [ -n "${LOGIN_GOOGLE_CLIENT_ID:-}" ]; then BOOTSTRAP_OPERATOR_PROVIDER=google; else BOOTSTRAP_OPERATOR_PROVIDER=github; fi
   fi
   cat >"$out" <<YAML
login:
  providers: '$providers'
bootstrapOperator:
  email: $BOOTSTRAP_OPERATOR_EMAIL
  provider: $BOOTSTRAP_OPERATOR_PROVIDER
# A list replaces the base one, so the master key is repeated.
secretEnv:
  - name: IAM_ADMIN_MASTER_KEY
    secretRef: {name: iam-admin-master-key, key: key}
${secret_env}
YAML
  )
}

# write_github_app_overlay: when $STATE_DIR/github-app.env exists (mode 0600, written by
# hand; see docs/guides/RUNBOOK.md), enable the platform's GitHub App (ADR-0121) on
# application-admin so a private repository can be built, and, with
# GITHUB_APP_WEBHOOK_SECRET, serve /webhooks/github-app on application-webhook (only useful
# where GitHub can reach the stack). The values reach the cluster only as Secrets.
# Writes nothing without the file. Required keys: GITHUB_APP_ID, GITHUB_APP_SLUG,
# GITHUB_APP_CLIENT_ID, GITHUB_APP_CLIENT_SECRET, GITHUB_APP_PRIVATE_KEY_FILE.
write_github_app_overlay() {
  local f=$STATE_DIR/github-app.env out=$OVERLAYS/application-admin/github-app.yaml
  local receiver=$OVERLAYS/application-webhook/github-app.yaml
  rm -f "$receiver"
  [ -s "$f" ] || return 0
  mkdir -p "$OVERLAYS/application-admin"
  # shellcheck disable=SC1090
  (. "$f"
   : "${GITHUB_APP_ID:?missing in $f}" "${GITHUB_APP_SLUG:?missing in $f}" "${GITHUB_APP_CLIENT_ID:?missing in $f}" \
     "${GITHUB_APP_CLIENT_SECRET:?missing in $f}" "${GITHUB_APP_PRIVATE_KEY_FILE:?missing in $f}"
   [ -r "$GITHUB_APP_PRIVATE_KEY_FILE" ] || { echo "cannot read $GITHUB_APP_PRIVATE_KEY_FILE" >&2; exit 1; }
   ensure_secret application application-admin-github-app \
     "client-secret=$GITHUB_APP_CLIENT_SECRET" "private-key.pem=$(cat "$GITHUB_APP_PRIVATE_KEY_FILE")"
   # The GitHubInstallation objects live in paas-system, where workload-rbac grants application-admin access.
   cat >"$out" <<YAML
githubApp:
  appID: "$GITHUB_APP_ID"
  slug: $GITHUB_APP_SLUG
  clientID: $GITHUB_APP_CLIENT_ID
  installationsNamespace: paas-system
  secretName: application-admin-github-app
YAML
   if [ -z "${GITHUB_APP_WEBHOOK_SECRET:-}" ]; then
     echo "GitHub App: GITHUB_APP_WEBHOOK_SECRET is unset in $f; /webhooks/github-app is not served"
     exit 0
   fi
   ensure_secret paas-system application-webhook-github-app "webhook-secret=$GITHUB_APP_WEBHOOK_SECRET"
   mkdir -p "$OVERLAYS/application-webhook"
   cat >"$receiver" <<YAML
githubApp:
  secretName: application-webhook-github-app
  installationsNamespace: paas-system
YAML
  )
}

# Steps that must finish before the next release: helm --wait does not cover CRs.
post_install_postgres() {
  kubectl -n postgres wait cluster/postgres --for=condition=Ready --timeout=300s
}

# The execution platform's ClusterRoles/Bindings were once applied by hand (kubectl apply of
# the rendered chart, which is also what `make test-dev-cluster` does); Helm refuses to adopt objects
# without its ownership metadata. Only objects that Helm does not own are removed, so a rerun leaves
# the release's own alone.
# storage.sh (host-run dev) registers a default StorageCell with kubectl; the release takes its place.
pre_install_storage_cell() {
  kubectl get storagecell default -o jsonpath='{.metadata.labels.app\.kubernetes\.io/managed-by}' 2>/dev/null | grep -q Helm ||
    kubectl delete storagecell default --ignore-not-found >/dev/null
}

pre_install_workload_rbac() {
  local obj
  # What the chart renders (any namespace: routing, storage, monitoring, ...), not a list kept by
  # hand, so a component added to the chart is covered. The ServiceAccounts are included although the
  # stack's values leave them to the service charts: a hand-applied one would block those releases.
  while read -r obj; do
    [ -n "$obj" ] && kubectl delete $obj >/dev/null
  done < <(helm template workload-rbac "$ROOT/deploy/helm/workload-rbac" -f "$VALUES/workload-rbac.yaml" --set serviceAccounts.create=true |
    kubectl get -f - --ignore-not-found -o json |
    jq -r '(.items // [.])[] | select(.metadata.labels["app.kubernetes.io/managed-by"] != "Helm")
      | "\(if .metadata.namespace then "-n " + .metadata.namespace else "" end) \(.kind | ascii_downcase) \(.metadata.name)"')
}

# The Tenant NATS runs in operator mode: its auth Secret (operator JWT, system account) and
# pubsub-admin's system creds exist nowhere else, so the script leaves a finished setup alone
# (docs/guides/RUNBOOK.md, PubSub Service (operations)). Both Secrets go away with the cluster.
pre_install_nats_tenant() {
  # `stack.sh nats` installs on the NATS cluster, whose Secrets `up` wrote (bootstrap_nats_cluster_secrets).
  [ -z "${NATS_CLUSTER_ROLE:-}" ] || return 0
  (cd "$ROOT" && mkdir -p tmp && flock tmp/air-build.lock go run ./scripts/pubsub-dev-nats -production -namespace pubsub -tenant-namespace nats-tenant -auth-secret nats-tenant-auth -creds-secret nats-system-creds)
}

# Knative Serving (serving-core, ADR-0108): the orchestrator watches its Configurations and
# Revisions, so the CRDs must exist before it starts. Idempotent.
pre_install_orchestrator() {
  "$ROOT/deploy/cluster/knative/apply.sh"
}

# The ClusterIssuer routing-controller asks for Certificates (Pebble as the CA), the CoreDNS
# rewrite cert-manager and Pebble resolve through, and dev-dns for routing-admin's DNS checks.
pre_install_routing_controller() {
  "$HERE/routing.sh"
}

# up.sh installs the upstream Traefik chart and kubectl-applies the tenant
# entryPoint objects next to it. The platform chart owns the same objects, and
# Helm refuses to adopt ones without its ownership metadata.
pre_install_traefik() {
  local root=$ROOT/deploy/dev/traefik/apps
  # Helm installs the chart's CRDs on the first install only; bring them to the vendored chart's
  # (a chart bump otherwise leaves the old ones, and fields the orchestrator sets can be pruned).
  "$ROOT/deploy/cluster/traefik-crds/apply.sh"
  # The tenant wildcard certificate (ADR-0080): the production manifest, signed by a
  # self-signed issuer instead of ACME DNS-01. The chart's TLSStore names its Secret.
  kubectl apply -f "$HERE/apps-selfsigned-issuer.yaml"
  sed -e "s#__APPS_DOMAIN__#$APPS_DOMAIN#" -e "s#name: apps-acme-dns01#name: apps-selfsigned#" \
    "$ROOT/deploy/cluster/cert-manager/apps-wildcard-certificate.yaml" | kubectl apply -f -
  # Traefik's own CRDs arrive with the chart; on a fresh cluster there is nothing to clean up
  # and kubectl fails on the unknown kinds even with --ignore-not-found.
  if kubectl get crd middlewares.traefik.io ingressroutes.traefik.io tlsstores.traefik.io >/dev/null 2>&1; then
    kubectl delete --ignore-not-found -f "$root/middlewares.yaml" -f "$root/http-redirect.yaml" \
      -f "$root/acme-solver-ingressclass.yaml" -f "$root/tlsstore.yaml" >/dev/null
    kubectl delete --ignore-not-found -f "$HERE/function-gateway.yaml" >/dev/null
    # up.sh's bridge to a goreman stack on the host: its catch-all router would answer 502 for
    # every request the in-cluster services should get.
    kubectl delete --ignore-not-found -f "$HERE/gateway-bridge.yaml" >/dev/null
  fi
  # prometheus.yaml's hand-written scrape Service; the chart's metrics Service has the same name and port.
  kubectl -n traefik delete service traefik-metrics --ignore-not-found >/dev/null
  # The workload entryPoint's mTLS material: Traefik reads these Secrets through its Kubernetes
  # provider (TLSStore/TLSOption), so a missing Secret skips the certificate and does not block the
  # Pod, and a replaced Secret is picked up without a restart. Only the Platform cluster's copy is
  # used; a workload-only cluster never serves the mTLS routes.
  ensure_namespace traefik
  WORKLOAD_MTLS_DIR=$SECRETS_DIR/workload-mtls "$HERE/workload-mtls.sh" server
  kubectl -n traefik create secret generic minerva-workload-mtls \
    --from-file=tls.crt="$SECRETS_DIR/workload-mtls/server.crt" \
    --from-file=tls.key="$SECRETS_DIR/workload-mtls/server.key" \
    --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  # The client CA's public certificate, in its own Secret (production: cert-manager publishes it
  # the same way, deploy/cluster/cert-manager/workload-mtls.yaml).
  kubectl -n traefik create secret generic minerva-workload-client-ca \
    --from-file=ca.crt="$SECRETS_DIR/workload-mtls/client-ca.crt" \
    --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  # A workload cluster's Traefik exports spans over the Platform's mutual-TLS OTLP route
  # (clusters/<id>/traefik.yaml, ADR-0131).
  ensure_otlp_client_secret traefik
}

# A workload-only cluster's node agent reaches the Platform's IAM Authz through the Traefik workload
# entryPoint with mutual TLS: its own client certificate (issued per cluster id by workload-mtls.sh,
# signed by the client CA) and the server CA to verify the entryPoint. The Secret is what the chart's
# backendTLS.secretName mounts. Only the certificate and its key go in; no CA key reaches the cluster.
# The Platform cluster shares IAM Authz in-cluster and stays plaintext.
# One password per Valkey ACL user, stored in the server's namespace and the client's.
ensure_valkey_password() { # USER NAMESPACE
  ensure_namespace "$2"
  ensure_secret "$2" "valkey-user-$1" "password=$(master_key "valkey-$1")"
}
pre_install_valkey() {
  local user
  for user in iam ai; do ensure_valkey_password "$user" valkey; done
  ensure_valkey_password iam iam
  ensure_valkey_password ai ai
}

pre_install_iam_nodeagent() {
  [ "$CLUSTER" != minerva-dev ] || return 0
  ensure_namespace iam
  WORKLOAD_MTLS_DIR=$SECRETS_DIR/workload-mtls "$HERE/workload-mtls.sh" server
  WORKLOAD_MTLS_DIR=$SECRETS_DIR/workload-mtls "$HERE/workload-mtls.sh" client "$CLUSTER_ID"
  kubectl -n iam create secret generic iam-nodeagent-backend-tls \
    --from-file=tls.crt="$SECRETS_DIR/workload-mtls/client-$CLUSTER_ID.crt" \
    --from-file=tls.key="$SECRETS_DIR/workload-mtls/client-$CLUSTER_ID.key" \
    --from-file=ca.crt="$SECRETS_DIR/workload-mtls/server-ca.crt" \
    --dry-run=client -o yaml | kubectl apply -f - >/dev/null
}

# ensure_otlp_client_secret NAMESPACE: this cluster's client certificate for the Platform's mutual-TLS
# OTLP route (ADR-0131), the Secret the workload Traefik mounts (clusters/<id>/traefik.yaml). The same per-cluster
# certificate as the node agent's; only the certificate, its key and the server CA go in.
ensure_otlp_client_secret() {
  [ "$CLUSTER" != minerva-dev ] || return 0
  ensure_namespace "$1"
  WORKLOAD_MTLS_DIR=$SECRETS_DIR/workload-mtls "$HERE/workload-mtls.sh" server
  WORKLOAD_MTLS_DIR=$SECRETS_DIR/workload-mtls "$HERE/workload-mtls.sh" client "$CLUSTER_ID"
  kubectl -n "$1" create secret generic otlp-client-tls \
    --from-file=tls.crt="$SECRETS_DIR/workload-mtls/client-$CLUSTER_ID.crt" \
    --from-file=tls.key="$SECRETS_DIR/workload-mtls/client-$CLUSTER_ID.key" \
    --from-file=ca.crt="$SECRETS_DIR/workload-mtls/server-ca.crt" \
    --dry-run=client -o yaml | kubectl apply -f - >/dev/null
}

post_install_traefik() {
  kubectl -n traefik wait --for=condition=Ready certificate/apps-wildcard --timeout=120s
  # function-admin calls the apps entryPoint for InvokeFunction and must trust its CA.
  ensure_namespace function
  kubectl -n traefik get secret apps-wildcard-tls -o jsonpath='{.data.ca\.crt}' | base64 -d |
    kubectl -n function create secret generic function-invoke-ca --from-file=ca.crt=/dev/stdin \
      --dry-run=client -o yaml | kubectl apply -f - >/dev/null
}

# recreate_stale_paas_crds: a CRD whose status.storedVersions still names a version the chart
# dropped (v1alpha1 -> v1beta1) cannot be upgraded in place, so `helm upgrade` fails and a cluster
# that missed the rename (a workload-only one) keeps the old API: the Environment then never
# leaves AwaitingProvisioning. minerva is pre-release (no storage migration): with no object left
# the CRD is deleted for Helm to recreate; with objects it stops instead of dropping them.
recreate_stale_paas_crds() {
  local crd name file version objects
  for crd in $(kubectl get crd -o name | grep '\.paas\.dev$' || true); do
    name=${crd#*/}
    file=$ROOT/deploy/helm/paas-crds/templates/paas.dev_${name%%.*}.yaml
    [ -f "$file" ] || continue
    for version in $(kubectl get "$crd" -o jsonpath='{.status.storedVersions[*]}'); do
      grep -qE "^[[:space:]]*-?[[:space:]]*name:[[:space:]]+$version[[:space:]]*\$" "$file" && continue
      # A failed listing must not read as "no objects".
      if ! objects=$(kubectl get "$name" -A --no-headers); then
        echo "cannot list $name objects; not touching the CRD (stored version $version is gone from the chart)" >&2
        return 1
      fi
      if [ -n "$objects" ]; then
        echo "$name still has objects stored as $version, a version the paas-crds chart no longer has;" \
          "delete them (or recreate the cluster) before upgrading" >&2
        return 1
      fi
      echo "==> $name: stored version $version is gone from the chart and no objects exist; recreating the CRD"
      kubectl delete "$crd" --timeout=60s
      break
    done
  done
}

# The CRDs were applied by up.sh (server-side) before this chart owned them. Helm
# refuses to adopt objects without its ownership metadata, so label them; the CRs stay.
pre_install_paas_crds() {
  recreate_stale_paas_crds
  local crd
  for crd in $(kubectl get crd -o name | grep '\.paas\.dev$' || true); do
    kubectl annotate --overwrite "$crd" meta.helm.sh/release-name=paas-crds \
      meta.helm.sh/release-namespace=paas-system >/dev/null
    kubectl label --overwrite "$crd" app.kubernetes.io/managed-by=Helm >/dev/null
  done
}

# up.sh used to install Flagger into the traefik namespace and a hand-written Prometheus
# next to it; the releases now live in flagger-system / monitoring, and the old release
# owns the namespace object Helm would otherwise refuse to adopt.
pre_install_prometheus() {
  kubectl -n traefik delete deploy/prometheus svc/prometheus configmap/prometheus --ignore-not-found >/dev/null
  ensure_alertmanager_webhook_secret
  ensure_alertmanager_bridge_secrets
}

# The alertmanager-bridge's two Secrets (OPS-04, ADR-0135 Decision 10): the bearer token Alertmanager
# presents (generated once, kept in the state dir), and the Hydra client secret, a placeholder
# until bootstrap.sh creates the platform-automation ServiceAccount.
ensure_alertmanager_bridge_secrets() {
  kubectl create namespace monitoring --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  ensure_secret monitoring alertmanager-bridge-token "token=$(secret_value alertmanager-bridge-token)"
  ensure_secret_if_absent monitoring alertmanager-bridge-hydra-client "secret=bootstrap-placeholder"
}

# The Alertmanager of the prometheus chart reads its Discord webhook from the Secret
# alertmanager-webhook (OPS-04); the chart refuses to render without it. Without a URL alerts are
# not delivered, and AlertmanagerNotificationsFailing says so on the Prometheus Alerts page.
ensure_alertmanager_webhook_secret() {
  ensure_alertmanager_url_secret alertmanager-webhook webhook-url ALERTMANAGER_WEBHOOK_URL \
    https://discord.invalid/api/webhooks/0/unset "alerts will not be delivered"
}

# The ping URL of the monitor outside the cluster (R-11), read by the production values only.
ensure_alertmanager_heartbeat_secret() {
  ensure_alertmanager_url_secret alertmanager-heartbeat ping-url ALERTMANAGER_HEARTBEAT_URL \
    https://heartbeat.invalid/unset "nothing outside the cluster notices when alerting stops"
}

# ensure_alertmanager_url_secret SECRET KEY VARIABLE PLACEHOLDER CONSEQUENCE: the URL comes from
# VARIABLE in the repo .env (only that key is read, the file is never sourced). Without it the
# Secret holds an unreachable placeholder: Alertmanager still starts. An existing Secret is only
# replaced when .env names a URL, so a hand-set one survives a rerun.
ensure_alertmanager_url_secret() {
  local secret=$1 key=$2 variable=$3 placeholder=$4 consequence=$5 url=""
  # Tested first: sed's exit status for a missing file would end the script without a message.
  if [ -f "$ROOT/.env" ]; then
    url=$(sed -n "s/^$variable=//p" "$ROOT/.env" | tail -1 | tr -d "'\"")
  fi
  kubectl create namespace monitoring --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  if [ -z "$url" ]; then
    kubectl -n monitoring get secret "$secret" >/dev/null 2>&1 && return 0
    echo "$variable is not set in .env: $consequence (placeholder URL)" >&2
    url=$placeholder
  fi
  kubectl -n monitoring create secret generic "$secret" \
    --from-literal="$key=$url" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
}

# charts/ is gitignored; the upstream CloudNativePG and Barman Cloud plugin charts are
# dependencies of ours. Fetched when absent or of another version than Chart.yaml names
# (`make dev-cluster-up FEATURES=database` also vendors them).
vendor_cnpg_chart() {
  helm dependency list "$ROOT/deploy/helm/$1" | awk 'NR > 1 && NF { n++; if ($NF != "ok") bad = 1 } END { exit !(n && !bad) }' && return 0
  helm repo add cnpg https://cloudnative-pg.github.io/charts >/dev/null 2>&1 || true
  helm repo update cnpg >/dev/null
  helm dependency build "$ROOT/deploy/helm/$1" >/dev/null
}
pre_install_cloudnative_pg() { vendor_cnpg_chart cloudnative-pg; }
pre_install_plugin_barman_cloud() { vendor_cnpg_chart plugin-barman-cloud; }

# charts/ is gitignored; the upstream kube-state-metrics chart is a dependency of ours.
pre_install_kube_state_metrics() {
  helm dependency build "$ROOT/deploy/helm/kube-state-metrics" >/dev/null
}

# charts/ is gitignored; the upstream Flagger chart is a dependency of ours.
pre_install_flagger() {
  helm -n traefik uninstall flagger >/dev/null 2>&1 || true
  helm dependency build "$ROOT/deploy/helm/flagger" >/dev/null
}

# Dev-only JWKS proxy for Workload Identity (see k8s-oidc-proxy.yaml); project-admin's cluster
# entry points at it. The image is pulled into the nodes so no registry is needed at start.
pre_install_project_admin() {
  local node
  for node in "${NODES[@]}"; do
    docker exec "$node" crictl pull "$KUBECTL_IMAGE" >/dev/null
  done
  sed "s|KUBECTL_IMAGE|$KUBECTL_IMAGE|" "$HERE/k8s-oidc-proxy.yaml" | kubectl apply -f - >/dev/null
  kubectl -n iam rollout status deploy/k8s-oidc-proxy --timeout=120s
  write_project_admin_clusters_overlay
}

# zot.sh's hand-written zot (same object names as the chart) and the plain-HTTP dev registry
# are replaced by the zot release; its token certificate Secret is recreated by stack.sh.
pre_install_zot() {
  kubectl -n registry delete deploy/zot svc/zot configmap/zot-config serviceaccount/zot \
    deploy/registry svc/registry --ignore-not-found >/dev/null
}

# kubelet pulls Application images from zot over plain HTTP on its ClusterIP: each node needs a
# hosts.toml for it (up.sh enabled config_path). Rerun after recreating the Service.
post_install_zot() {
  local ip n host
  ip=$(kubectl -n registry get svc zot -o jsonpath='{.spec.clusterIP}')
  # The in-cluster name is what Application image references carry (build-controller's
  # registryHost); nodes do not use cluster DNS, so map it to the ClusterIP too.
  for n in "${NODES[@]}"; do
    for host in "$ip:5000" "zot.registry.svc.cluster.local:5000"; do
      docker exec "$n" mkdir -p "/etc/containerd/certs.d/$host"
      docker exec "$n" sh -c "printf '%s\n' 'server = \"http://$ip:5000\"' '[host.\"http://$ip:5000\"]' '  capabilities = [\"pull\", \"resolve\"]' > '/etc/containerd/certs.d/$host/hosts.toml'"
    done
  done
}

# registry-admin's token listener is the realm zot sends containerd to; nodes do not
# use cluster DNS, so map its name to the ClusterIP in each node's /etc/hosts.
post_install_registry_admin() {
  local ip n
  ip=$(kubectl -n registry get svc registry-admin -o jsonpath='{.spec.clusterIP}')
  for n in "${NODES[@]}"; do
    docker exec "$n" sh -c "sed -i '/registry-admin.registry.svc.cluster.local/d' /etc/hosts; echo '$ip registry-admin.registry.svc.cluster.local' >> /etc/hosts"
  done
}

install_release() {
  local name=$1 chart=$2 ns=$3 hook
  echo "==> $name ($chart) in $ns"
  # Traefik is a LoadBalancer Service: kind has none, so --wait would time out.
  local wait=(--wait --timeout 5m)
  [ "$name" = traefik ] && wait=()
  # zot's sidecar mints STS credentials as registry-admin's Hydra client, which
  # bootstrap.sh creates later: the Pod becomes Ready only after it ran.
  [ "$name" = zot ] && wait=()
  # build-controller and database-backup-credentials read their Hydra client from a Secret that
  # bootstrap.sh copies into a workload-only cluster once the Platform is up, which is after this.
  case "$name" in build-controller | database-backup-credentials) wait=() ;; esac
  hook=pre_install_${name//-/_}
  if declare -F "$hook" >/dev/null; then "$hook"; fi
  local extra=() overlay global_overlay=()
  [ -f "$OVERLAYS/_global.yaml" ] && global_overlay=(-f "$OVERLAYS/_global.yaml")
  # Per-cluster values (appsBaseDomain, the Platform's public address, ...) come after the shared ones.
  [ -f "$VALUES/clusters/$CLUSTER_ID/$name.yaml" ] && extra+=(-f "$VALUES/clusters/$CLUSTER_ID/$name.yaml")
  for overlay in "$OVERLAYS/$name"/*.yaml; do
    [ -f "$overlay" ] && extra+=(-f "$overlay")
  done
  # A workload cluster's own Hydra client ids (bootstrap.sh bootstrap_workload_sa) win over the shared ones.
  for overlay in "$OVERLAYS/clusters/$CLUSTER_ID/$name"/*.yaml; do
    [ -f "$overlay" ] && extra+=(-f "$overlay")
  done
  # Services export traces to the Collector; the address lives here, not in every values file.
  # Without tracing nobody listens there, and an exporter would retry and log errors forever.
  if [ -n "${DEV_TRACING:-}" ]; then
    grep -q '^otlpEndpoint:' "$ROOT/deploy/helm/$chart/values.yaml" 2>/dev/null &&
      extra+=(--set-string "otlpEndpoint=$OTLP_ENDPOINT")
  elif [ "$name" = traefik ]; then
    extra+=(--set traefik.tracing.otlp.enabled=false)
  fi
  helm upgrade --install "$name" "$ROOT/deploy/helm/$chart" --namespace "$ns" \
    -f "$VALUES/_global.yaml" ${global_overlay[@]+"${global_overlay[@]}"} -f "$VALUES/$name.yaml" "${extra[@]}" "${wait[@]}"
  hook=post_install_${name//-/_}
  if declare -F "$hook" >/dev/null; then "$hook"; fi
}

# remove_tracing: without DEV_TRACING, uninstall what an earlier traced `up` left. Jaeger's volume
# goes with it: its traces are a short-lived dev store.
remove_tracing() {
  local name
  [ -z "${DEV_TRACING:-}" ] || return 0
  for name in $TRACING_RELEASES; do
    helm status "$name" --namespace monitoring >/dev/null 2>&1 || continue
    echo "==> removing $name (DEV_TRACING is unset)"
    helm uninstall "$name" --namespace monitoring
  done
}

# expose_platform: platform-expose.yaml's NodePort Services, which a workload-only cluster dials
# (clusters/<cluster>/*.yaml). Removed again when DEV_WORKLOAD_CLUSTERS is unset.
expose_platform() {
  if [ -n "${DEV_WORKLOAD_CLUSTERS:-}" ]; then
    kubectl apply -f "$HERE/platform-expose.yaml" -f "$HERE/platform-expose-policy.yaml" >/dev/null
  else
    kubectl delete -f "$HERE/platform-expose.yaml" -f "$HERE/platform-expose-policy.yaml" --ignore-not-found >/dev/null
  fi
}

# guard_platform_expose: `up` without DEV_WORKLOAD_CLUSTERS deletes the NodePort Services above, which
# silently cuts every workload-only cluster off from the Platform (their Pods then fail with
# connection refused, far from the cause). Refuse while they exist, before anything is changed,
# unless removal is asked for.
guard_platform_expose() {
  [ -z "${DEV_WORKLOAD_CLUSTERS:-}" ] || return 0
  [ -z "${DEV_REMOVE_PLATFORM_EXPOSE:-}" ] || return 0
  kubectl get -f "$HERE/platform-expose.yaml" -f "$HERE/platform-expose-policy.yaml" >/dev/null 2>&1 || return 0
  cat >&2 <<'MSG'
DEV_WORKLOAD_CLUSTERS is unset, but the Platform is still exposed to workload-only clusters
(platform-expose.yaml): this run would delete those Services and cut them off.
  - keep them:   DEV_WORKLOAD_CLUSTERS=minerva-dev-wl2 stack.sh up
  - remove them: DEV_REMOVE_PLATFORM_EXPOSE=1 stack.sh up
MSG
  exit 1
}

# guard_pg_pooler: `up` without DEV_PG_TX_POOLER / DEV_PG_POOLER removes the Poolers, while the DSN
# Secrets an earlier run wrote still name them, so every service then loses its database. Refuse
# while a Pooler exists that this run would remove, before anything is changed, unless removal is
# asked for.
guard_pg_pooler() {
  [ -z "${DEV_REMOVE_PG_POOLER:-}" ] || return 0
  local missing=""
  if [ -z "${DEV_PG_TX_POOLER:-}" ] &&
    kubectl -n postgres get poolers.postgresql.cnpg.io postgres-pooler-tx-rw >/dev/null 2>&1; then
    missing="DEV_PG_TX_POOLER=1"
  elif [ -z "${DEV_PG_POOLER:-}" ] &&
    kubectl -n postgres get poolers.postgresql.cnpg.io postgres-pooler-rw >/dev/null 2>&1; then
    missing="DEV_PG_POOLER=1"
  fi
  [ -n "$missing" ] || return 0
  cat >&2 <<MSG
$missing is not set, but the Postgres Pooler still exists: this run would remove the Postgres Pooler
while the DSN Secrets keep naming it, and every service would lose its database.
  - keep it:     $missing stack.sh up   (with the same variables as the previous run)
  - remove it:   DEV_REMOVE_PG_POOLER=1 stack.sh up
MSG
  exit 1
}

# write_registry_realm_overlays: zot advertises one token realm and containerd on every node of
# every cluster follows it, so with workload-only clusters (DEV_WORKLOAD_CLUSTERS) it must be an
# address both clusters' nodes reach: registry-admin's token NodePort (platform-expose.yaml), by
# the Platform node's name. Without them the in-cluster name in stack-values/{zot,registry-admin}.yaml
# stands (post_install_registry_admin maps it in /etc/hosts).
REGISTRY_REALM=${DEV_REGISTRY_REALM:-http://minerva-dev-control-plane:30103/token}
write_registry_realm_overlays() {
  local release out
  for release in zot registry-admin; do
    out=$OVERLAYS/$release/token-realm.yaml
    if [ -z "${DEV_WORKLOAD_CLUSTERS:-}" ]; then rm -f "$out"; continue; fi
    mkdir -p "$OVERLAYS/$release"
    printf 'token:\n  realm: %s\n' "$REGISTRY_REALM" >"$out"
  done
}

# write_storage_cluster_overlays: DEV_STORAGE_CLUSTER=<kind cluster> puts SeaweedFS in that cluster
# (`stack.sh storage` installs it) and points every S3 consumer at its NodePort (storage-cluster-expose.yaml).
# The Platform's consumers follow global.storage.internalS3Endpoint (stack-values/_global.yaml); the
# workload-cluster consumers keep their own endpoints (stack-values/clusters/<id>/), so they get overlays.
# Plain HTTP: production's TLS entrance (deploy/cluster/storage-cluster) needs every consumer to trust
# its CA, which dev has no path for. Unset, the overlays are removed and the co-located store is used.
STORAGE_NODEPORT=30833
write_storage_cluster_overlays() {
  local global=$OVERLAYS/_global.yaml wl=$OVERLAYS/clusters/$CLUSTER_ID endpoint
  if [ -z "${DEV_STORAGE_CLUSTER:-}" ]; then
    rm -f "$global" "$wl/orchestrator/storage.yaml" "$wl/build-controller/storage.yaml"
    return
  fi
  endpoint=http://$DEV_STORAGE_CLUSTER-control-plane:$STORAGE_NODEPORT
  mkdir -p "$OVERLAYS" "$wl/orchestrator" "$wl/build-controller"
  printf 'global:\n  storage:\n    internalS3Endpoint: %s\n' "$endpoint" >"$global"
  printf 'database:\n  backup:\n    endpointURL: %s\n' "$endpoint" >"$wl/orchestrator/storage.yaml"
  printf 's3Endpoint: %s\n' "$endpoint" >"$wl/build-controller/storage.yaml"
}

# write_nats_cluster_overlays: DEV_NATS_CLUSTER=<kind cluster> puts the Tenant NATS in that cluster
# (`stack.sh nats` installs it) and hands out its client NodePort (nats-cluster-expose.yaml) as the
# NATS URL, to pubsub-admin's own connection and to the credentials it issues. Plain, no TLS: dev has
# no certificate for it (production's LoadBalancer terminates TLS in NATS, deploy/cluster/nats-cluster).
# Unset, the overlay is removed and the co-located nats-tenant is used.
NATS_NODEPORT=30422
write_nats_cluster_overlays() {
  local out=$OVERLAYS/pubsub-admin/nats-cluster.yaml url
  if [ -z "${DEV_NATS_CLUSTER:-}" ]; then rm -f "$out"; return; fi
  url=nats://$DEV_NATS_CLUSTER-control-plane:$NATS_NODEPORT
  mkdir -p "$OVERLAYS/pubsub-admin"
  printf 'config:\n  natsURL: %s\n  publicNATSURL: %s\n' "$url" "$url" >"$out"
}

# nats_cluster_kubeconfig: the kubeconfig of the NATS cluster, named the way up.sh names it.
nats_cluster_kubeconfig() {
  if [ "$DEV_NATS_CLUSTER" = minerva-dev ]; then echo "$STATE_DIR/kubeconfig"; else echo "$STATE_DIR/kubeconfig-$DEV_NATS_CLUSTER"; fi
}

# bootstrap_nats_cluster_secrets: with a separate NATS cluster, scripts/pubsub-dev-nats gets both
# kube contexts: nats-tenant-auth goes to the NATS cluster, the keys and nats-system-creds stay in the
# Platform. A finished setup is left alone; a half one (only one side left) is an error there.
bootstrap_nats_cluster_secrets() {
  local nats_kubeconfig
  nats_kubeconfig=$(nats_cluster_kubeconfig)
  [ -f "$nats_kubeconfig" ] || { echo "no kubeconfig for $DEV_NATS_CLUSTER at $nats_kubeconfig (make dev-multicluster-up creates the cluster)" >&2; return 1; }
  KUBECONFIG=$nats_kubeconfig ensure_namespace nats-tenant
  (cd "$ROOT" && mkdir -p tmp && KUBECONFIG="$KUBECONFIG:$nats_kubeconfig" flock tmp/air-build.lock go run ./scripts/pubsub-dev-nats -production -kube-context "kind-$CLUSTER" -tenant-kube-context "kind-$DEV_NATS_CLUSTER" -namespace pubsub -tenant-namespace nats-tenant -auth-secret nats-tenant-auth -creds-secret nats-system-creds)
}

write_postgres_pooler_overlay() {
  local out=$OVERLAYS/postgres/pooler.yaml
  mkdir -p "$OVERLAYS/postgres"
  # The chart enables the session Pooler by default; the memory-tight Kind stack opts in.
  if [ -z "${DEV_PG_POOLER:-}" ]; then printf 'pooler:\n  enabled: false\n' >"$out"; return; fi
  printf 'pooler:\n  enabled: true\n' >"$out"
  [ -z "${DEV_PG_TX_POOLER:-}" ] || printf '  transaction:\n    enabled: true\n' >>"$out"
}

# write_iam_authz_database_overlay: with the tx pilot on, iam-authz reads its own Secret (tx DSN);
# iam-admin keeps iam-database (session pooler).
write_iam_authz_database_overlay() {
  local out=$OVERLAYS/iam-authz/database.yaml
  if [ -z "${DEV_PG_TX_POOLER:-}" ]; then rm -f "$out"; return; fi
  mkdir -p "$OVERLAYS/iam-authz"
  printf 'database:\n  urlSecretRef: {name: iam-authz-database, key: url}\n' >"$out"
}

# write_tx_database_overlays: with the tx Pooler on, the TX_SERVICES run on <db>-tx-database and
# migrate through the session <db>-database Secret.
write_tx_database_overlays() {
  local rel ns db k out
  for e in "${TX_SERVICES[@]}"; do
    read -r rel ns db k <<<"$e"
    out=$OVERLAYS/$rel/tx-database.yaml
    if [ -z "${DEV_PG_TX_POOLER:-}" ]; then rm -f "$out"; continue; fi
    mkdir -p "$OVERLAYS/$rel"
    if [ "$k" = migrationJob ]; then
      # These migrate in a separate Job (pre-install hook), so only that Job keeps the session DSN.
      printf 'database:\n  urlSecretRef: {name: %s-tx-database, key: url}\nmigrationJob:\n  databaseUrlSecretRef: {name: %s-database, key: url}\n' "$db" "$db" >"$out"
    elif [ "$k" = migrationJobConfig ]; then
      # Same, for the charts that take the runtime DSN under config.databaseURLSecretRef.
      printf 'config:\n  databaseURLSecretRef: {name: %s-tx-database, key: url}\nmigrationJob:\n  databaseUrlSecretRef: {name: %s-database, key: url}\n' "$db" "$db" >"$out"
    elif [ "$k" = hydraDsn ]; then
      # Hydra's chart takes a `dsn` key and migrates in its own Job (session advisory lock), so only that Job keeps the session DSN.
      printf 'database:\n  dsnSecretRef: {name: %s-tx-database, key: url}\nmigrationJob:\n  dsnSecretRef: {name: %s-database, key: dsn}\n' "$db" "$db" >"$out"
    elif [ "$k" = runtimeOnly ]; then
      # No migration of its own (audit-writer only reads retention policies), so no migrate URL.
      printf 'database:\n  urlSecretRef: {name: %s-tx-database, key: url}\n' "$db" >"$out"
    fi
  done
}

# write_notification_listen_overlay: behind a Pooler, notification-admin's LISTEN session dials the
# primary directly through its own Secret (scalability-design 4.2).
write_notification_listen_overlay() {
  local out=$OVERLAYS/notification-admin/listen.yaml
  if [ -z "${DEV_PG_POOLER:-}" ]; then rm -f "$out"; return; fi
  mkdir -p "$OVERLAYS/notification-admin"
  printf 'database:\n  listenUrlSecretRef: {name: notification-listen-database, key: url}\n' >"$out"
}

# write_rwx_overlays: with DEV_RWX_NFS=1, hand the dev ReadWriteMany StorageClass (rwx-nfs.yaml) to
# the orchestrator, which provisions the PVC, and to application-admin, which only checks that it
# is set; without it RWX Volumes are refused, as in a cluster with no RWX storage. The NFS server
# and its PV pool are applied here too, before the releases that use them.
write_rwx_overlays() {
  local rel nfs_ip
  if [ -z "${DEV_RWX_NFS:-}" ]; then
    rm -f "$OVERLAYS/orchestrator/rwx.yaml" "$OVERLAYS/application-admin/rwx.yaml"
    return
  fi
  for rel in orchestrator application-admin; do
    mkdir -p "$OVERLAYS/$rel"
    printf 'config:\n  volumeRWXStorageClass: rwx-nfs-dev\n' >"$OVERLAYS/$rel/rwx.yaml"
  done
  # The PVs name the control-plane node's address on the kind network (see rwx-nfs.yaml).
  nfs_ip=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "${NODES[0]}")
  sed "s#__NFS_SERVER_IP__#$nfs_ip#" "$HERE/rwx-nfs.yaml" | kubectl apply -f - >/dev/null
  kubectl -n rwx-nfs rollout status deploy/nfs-server --timeout=120s
}

up() {
  local name chart ns
  guard_platform_expose
  guard_pg_pooler
  while read -r _ _ ns; do ensure_namespace "$ns"; done < <(releases)
  provision_secrets
  write_login_overlay
  write_github_app_overlay
  write_kube_clusters_overlays
  write_postgres_pooler_overlay
  write_iam_authz_database_overlay
  write_tx_database_overlays
  write_notification_listen_overlay
  write_rwx_overlays
  write_storage_cluster_overlays
  write_nats_cluster_overlays
  [ -z "${DEV_NATS_CLUSTER:-}" ] || { ensure_namespace pubsub; bootstrap_nats_cluster_secrets; }
  write_registry_realm_overlays
  load_images
  while read -r name chart ns; do install_release "$name" "$chart" "$ns"; done < <(releases)
  remove_tracing
  expose_platform
  wire_tenant_reach
  # Pulls authenticate with the Pod's own token (ADR-0132), so the nodes need the plugin.
  "$HERE/credential-provider.sh" "$CLUSTER"
}

# wire_tenant_reach: what an Environment Pod needs on Kind to reach the Platform the way it does
# in production. Storage returns s3.localtest.me:8000 as the S3 endpoint; that name is 127.0.0.1
# to a client outside the cluster, so CoreDNS points it at Traefik, whose web entryPoint (8000)
# the Environment egress rules already allow and which routes the name to SeaweedFS
# (stack-values/traefik.yaml). NATS is the in-cluster Service, which needs an egress allowance
# (tenant-nats-egress.yaml). Idempotent.
wire_tenant_reach() {
  kubectl -n kube-system get cm coredns -o json | python3 -c '
import json, sys
d = json.load(sys.stdin)
c = d["data"]["Corefile"]
add = """    rewrite stop {
        name exact s3.localtest.me. traefik.traefik.svc.cluster.local.
        answer auto
    }
"""
if "s3.localtest.me" not in c:
    c = c.replace("    kubernetes cluster.local", add + "    kubernetes cluster.local", 1)
d["data"]["Corefile"] = c
json.dump(d, sys.stdout)' | kubectl apply -f - >/dev/null
  kubectl apply -f "$HERE/tenant-nats-egress.yaml" >/dev/null
}

# The cluster base the host-run stack (make dev) needs: the paas.dev CRDs the Orchestrator
# reconciles, Traefik (the apps and fninternal entryPoints, the Function gateway) and Flagger. A
# subset of `up` with the same release names, so the two compose; none of the services, their
# Secrets or images are touched. Run by up.sh. In manifest order (TestInfraReleasesAreInTheManifestInInstallOrder).
INFRA_RELEASES="paas-crds traefik prometheus flagger"
infra() {
  local name chart ns
  while read -r name chart ns; do
    case " $INFRA_RELEASES " in *" $name "*) ensure_namespace "$ns"; install_release "$name" "$chart" "$ns" ;; esac
  done < <(releases)
}

# wire_platform_otlp_dns: the OTLP exporter has no server-name override, so the route's host
# (ADR-0131) is both the SNI and the name the entryPoint certificate is verified for, and wl2's DNS
# must resolve it to the Platform node. A CoreDNS hosts block; idempotent.
wire_platform_otlp_dns() {
  [ "$CLUSTER" != minerva-dev ] || return 0
  local ip
  ip=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}' minerva-dev-control-plane | awk '{print $1}')
  [ -n "$ip" ] || { echo "wire_platform_otlp_dns: cannot find minerva-dev-control-plane's address" >&2; return 1; }
  kubectl -n kube-system get cm coredns -o json | OTLP_IP=$ip python3 -c '
import json, os, sys
d = json.load(sys.stdin)
c = d["data"]["Corefile"]
if "otlp.minerva.example" not in c:
    add = "    hosts {\n        %s otlp.minerva.example\n        fallthrough\n    }\n" % os.environ["OTLP_IP"]
    c = c.replace("    kubernetes cluster.local", add + "    kubernetes cluster.local", 1)
d["data"]["Corefile"] = c
json.dump(d, sys.stdout)' | kubectl apply -f - >/dev/null
  kubectl -n kube-system rollout restart deploy/coredns >/dev/null
  kubectl -n kube-system rollout status deploy/coredns --timeout=90s >/dev/null
}

# Only the workload-cluster side (releases-workload.tsv) onto a workload-only cluster. The Platform
# services, their databases and Secrets are not touched: the cluster's controllers reach the Platform
# through its public address (clusters/<cluster>/<release>.yaml).
workload() {
  local name chart ns
  MANIFEST=releases-workload.tsv
  while read -r _ _ ns; do ensure_namespace "$ns"; done < <(releases)
  # workload-rbac binds the Platform services in their own namespaces (kube-clusters.tsv) and creates
  # the ServiceAccount the JWKS proxy's token is minted for; nothing else creates those Namespaces here.
  while read -r _ ns _; do ensure_namespace "$ns"; done < <(grep -vE '^\s*(#|$)' "$VALUES/kube-clusters.tsv")
  # orchestrator's deploy-notification Hydra client (clusters/<id>/orchestrator.yaml) arrives from
  # bootstrap.sh; until then the Secret holds a placeholder so the Pod starts and sends nothing useful.
  ensure_secret_if_absent paas-system orchestrator-notification-hydra-client "secret=bootstrap-placeholder"
  # The trigger dispatcher's client, likewise (bootstrap.sh registers function-trigger-dispatcher-<id>).
  ensure_secret_if_absent function function-trigger-dispatcher-hydra-client "secret=bootstrap-placeholder"
  write_storage_cluster_overlays
  load_images
  wire_platform_otlp_dns
  while read -r name chart ns; do install_release "$name" "$chart" "$ns"; done < <(releases)
  wire_platform_registry
  "$HERE/credential-provider.sh" "$CLUSTER"
  kubectl apply -f "$HERE/workload-platform-egress.yaml" >/dev/null
  # The Platform's ServiceAccount tokens authenticate to this cluster (production's "C"): the Platform
  # services mount a projected token for it (kube-clusters.sh), and workload-rbac binds them as Users.
  "$HERE/oidc-trust.sh" "$CLUSTER"
}

# The Platform's zot is reached on its NodePort (platform-expose.yaml), which is also the registry
# host build-controller stamps into Application images (stack-values/clusters/*/build-controller.yaml).
# kubelet pulls it over plain HTTP, so each node needs a hosts.toml for that host. The pull
# credential comes from the credential provider (credential-provider.sh); the token realm
# is registry-admin's token NodePort (write_registry_realm_overlays).
PLATFORM_ZOT=${DEV_PLATFORM_ZOT:-minerva-dev-control-plane:30500}
wire_platform_registry() {
  local n
  for n in "${NODES[@]}"; do
    docker exec "$n" mkdir -p "/etc/containerd/certs.d/$PLATFORM_ZOT"
    docker exec "$n" sh -c "printf '%s\n' 'server = \"http://$PLATFORM_ZOT\"' '[host.\"http://$PLATFORM_ZOT\"]' '  capabilities = [\"pull\", \"resolve\"]' > '/etc/containerd/certs.d/$PLATFORM_ZOT/hosts.toml'"
  done
}

# storage: SeaweedFS onto the cluster named by DEV_CLUSTER_NAME, which then serves as the Storage cluster
# (DEV_STORAGE_CLUSTER on the Platform's `up` and on each workload cluster's `workload`). storage.sh
# reuses the Platform's admin keys and STS signing key from the state dir, so the default StorageCell's
# Secret stays valid; SKIP_STORAGE_CELL=1 skips registering a StorageCell here (this cluster has no CRDs).
storage() {
  SKIP_STORAGE_CELL=1 DEV_CLUSTER_KUBECONFIG="$KUBECONFIG" "$HERE/storage.sh"
  kubectl apply -f "$HERE/storage-cluster-expose.yaml" >/dev/null
}

# nats: the Tenant NATS onto the cluster named by DEV_CLUSTER_NAME, which then serves as the NATS
# cluster (DEV_NATS_CLUSTER on the Platform's `up`). The Platform's `up` must have run first: it wrote
# nats-tenant-auth here (bootstrap_nats_cluster_secrets). The chart's values are the Platform's own;
# one server on Kind (pubsub-admin's natsReplicas is 1).
nats() {
  kubectl -n nats-tenant get secret nats-tenant-auth >/dev/null 2>&1 ||
    { echo "nats-tenant-auth is missing in $CLUSTER: run the Platform's stack.sh up with DEV_NATS_CLUSTER=$CLUSTER first" >&2; return 1; }
  NATS_CLUSTER_ROLE=1 install_release nats-tenant nats-tenant nats-tenant
  kubectl apply -f "$HERE/nats-cluster-expose.yaml" >/dev/null
}

down() {
  local name ns
  local DEV_TRACING=1 # list the tracing releases too, however the stack was installed
  while read -r name _ ns; do
    helm uninstall "$name" --namespace "$ns" >/dev/null 2>&1 || true
  done < <(releases | tac)
  while read -r _ _ ns; do
    case "$KEEP_NAMESPACES" in *" $ns "*) continue ;; esac
    kubectl delete namespace "$ns" --ignore-not-found --timeout=300s >/dev/null
  done < <(releases | tac)
  # Secrets stack.sh put into namespaces it does not own (see KEEP_NAMESPACES).
  kubectl -n storage delete secret storage-cell-default --ignore-not-found >/dev/null
  kubectl -n config delete secret config-admin-hydra-client --ignore-not-found >/dev/null
  kubectl -n application delete secret application-admin-hydra-client --ignore-not-found >/dev/null
  kubectl -n release delete secret release-admin-hydra-client --ignore-not-found >/dev/null
  kubectl -n build delete secret build-hydra-client --ignore-not-found >/dev/null
  kubectl -n workloadobs delete secret workloadobs-admin-hydra-client --ignore-not-found >/dev/null
  kubectl -n database delete secret database-admin-hydra-client --ignore-not-found >/dev/null
  kubectl -n kv delete secret kv-admin-hydra-client --ignore-not-found >/dev/null
  kubectl -n workspace delete secret workspace-admin-hydra-client --ignore-not-found >/dev/null
  kubectl -n secret delete secret secret-admin-hydra-client --ignore-not-found >/dev/null
  kubectl -n manifest delete secret manifest-admin-hydra-client --ignore-not-found >/dev/null
  kubectl -n registry delete secret registry-token-key zot-token-cert registry-admin-hydra-client \
    registry-hydra-client --ignore-not-found >/dev/null
  # The databases go with their PVCs, so the roles' generated passwords go too.
  rm -rf "$SECRETS_DIR"
}

# forward: the host-side URLs the values files assume (Console and API on
# localhost:8000, Hydra public on localhost:4444, and the Operator CLI's internal
# entryPoint on localhost:8001, Applications/Functions on https://*.apps.localtest.me:8443,
# and, with DEV_TRACING, the Jaeger UI on localhost:16686). kind has no
# LoadBalancer and up.sh creates the cluster without extraPortMappings, so this is a
# foreground port-forward; Ctrl-C stops all of them.
forward() {
  trap 'kill 0' EXIT
  kubectl -n traefik port-forward svc/traefik 8000:8000 &
  kubectl -n hydra port-forward svc/hydra-public 4444:4444 &
  kubectl -n traefik port-forward svc/traefik-internal 8001:8001 &
  kubectl -n traefik port-forward svc/traefik 8443:443 &
  if kubectl -n monitoring get svc jaeger >/dev/null 2>&1; then
    kubectl -n monitoring port-forward svc/jaeger 16686:16686 &
  fi
  # A separate NATS cluster: the host reaches it here; e2e/devcluster reads MINERVA_DEV_TENANT_NATS_URL.
  if [ -n "${DEV_NATS_CLUSTER:-}" ]; then
    echo "tenant NATS on $DEV_NATS_CLUSTER: export MINERVA_DEV_TENANT_NATS_URL=nats://127.0.0.1:14222"
    kubectl --kubeconfig "$(nats_cluster_kubeconfig)" -n nats-tenant port-forward svc/nats-tenant 14222:4222 &
  fi
  wait
}

# Sourced for the functions above only.
if [ -n "${STACK_LIB_ONLY:-}" ]; then return 0; fi

case "${1:-up}" in
  up) up ;;
  infra) infra ;;
  workload) workload ;;
  storage) storage ;;
  nats) nats ;;
  down) down ;;
  forward) forward ;;
  *) echo "usage: $0 [up|infra|workload|storage|nats|down|forward]" >&2; exit 2 ;;
esac
