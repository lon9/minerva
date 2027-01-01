#!/usr/bin/env bash
# One-shot Operator bootstrap for the Kind stack: the Kind counterpart of
# scripts/dev-bootstrap.sh (docs/todo/kind-stack-implementation-todo.md, Phase 2).
#
# Creates the trusted ServiceAccounts IAM Admin, Project, Notification, Organization,
# Storage, the application execution platform's Config / Application / Release / Build
# and Container Registry authenticate as (ADR-0025/0029), registers them as trusted system
# services, stores their Hydra credentials as Secrets and their client ids as
# values overlays (stack.sh layers $OVERLAYS/<release>/*.yaml), re-runs
# `stack.sh up` so the Pods pick them up, then pulls the services' permission
# catalogs into IAM.
#
# Needs, once, before: `make dev-stack-up`, `make dev-stack-forward` running, and
# an authenticated Platform Operator on the `kind` CLI profile:
#   minerva-operator config profiles create kind --url http://localhost:8000
#   minerva-operator auth login --profile kind
# Idempotent: a ServiceAccount whose Secret is no longer the placeholder and whose client id is in
# its overlay or its installed release is left alone (its secret is shown only once), so a run from
# a machine without the overlays rotates nothing. Needs jq and helm.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../../.." && pwd)
HERE=$ROOT/deploy/dev/cluster
STATE_DIR=${DEV_CLUSTER_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/minerva/dev-cluster}
export KUBECONFIG=${DEV_CLUSTER_KUBECONFIG:-$STATE_DIR/kubeconfig}
OVERLAYS=$STATE_DIR/stack-secrets/overlays
PROFILE=${DEV_CLUSTER_CLI_PROFILE:-kind}
PLACEHOLDER=bootstrap-placeholder
OPERATOR_HOST_SUFFIX=operator.traefik.svc.cluster.local:8001
umask 077

op() { (cd "$ROOT" && flock tmp/air-build.lock go run ./cli-operator/cmd/minerva-operator --profile "$PROFILE" "$@"); }

# put_secret NS NAME VALUE: key "secret", value through a file, not argv.
put_secret() {
  local d
  d=$(mktemp -d)
  printf '%s' "$3" >"$d/secret"
  kubectl -n "$1" create secret generic "$2" --from-file=secret="$d/secret" --dry-run=client -o yaml |
    kubectl apply -f - >/dev/null
  rm -r "$d"
}

# put_client_pair NS NAME ID SECRET: keys client-id and client-secret, through files.
put_client_pair() {
  local d
  d=$(mktemp -d)
  printf '%s' "$3" >"$d/client-id"
  printf '%s' "$4" >"$d/client-secret"
  kubectl -n "$1" create secret generic "$2" --from-file=client-id="$d/client-id" \
    --from-file=client-secret="$d/client-secret" --dry-run=client -o yaml |
    kubectl apply -f - >/dev/null
  rm -r "$d"
}

CHANGED_DEPLOYMENTS=()

# overlay_target DEPLOYMENT: sets OVERLAY_RELEASE (the Helm release whose values the client id
# goes into) and OVERLAY_PREFIX (the values key above `hydra:`, empty at the top level). The
# function release carries two Deployments, each with its own client under admin./dispatcher.
# OVERLAY_KEY.OVERLAY_FIELD is where the id sits (hydra.clientID, except the orchestrator, whose
# only Hydra client is its deploy-notification sender: notification.hydraClientID).
overlay_target() {
  OVERLAY_RELEASE=$1 OVERLAY_PREFIX= OVERLAY_KEY=hydra OVERLAY_FIELD=clientID
  case $1 in
    function-admin) OVERLAY_RELEASE=function OVERLAY_PREFIX=admin ;;
    function-trigger-dispatcher) OVERLAY_RELEASE=function OVERLAY_PREFIX=dispatcher ;;
    orchestrator) OVERLAY_KEY=notification OVERLAY_FIELD=hydraClientID ;;
  esac
}

# overlay_file DEPLOYMENT: the overlay path for the Deployment's client id (under OVERLAY_ROOT
# when set: a workload cluster's own client ids, which stack.sh layers on after the shared ones).
overlay_file() {
  overlay_target "$1"
  echo "${OVERLAY_ROOT:-$OVERLAYS}/$OVERLAY_RELEASE/hydra-client${OVERLAY_PREFIX:+-$OVERLAY_PREFIX}.yaml"
}

# release_client_id DEPLOYMENT NS: the client id the installed Helm release holds, or nothing when
# there is no release or it sets none. Any other helm failure stops the script: reading it as
# "holds nothing" would rotate a secret that running services use.
release_client_id() {
  local ns=$2 values
  overlay_target "$1"
  if ! values=$(helm get values "$OVERLAY_RELEASE" -n "$ns" -o json 2>&1); then
    grep -q 'release: not found' <<<"$values" && return 0
    echo "cannot read the values of release $OVERLAY_RELEASE in $ns: $values" >&2
    return 1
  fi
  [ -n "$values" ] || return 0
  jq -r --arg prefix "$OVERLAY_PREFIX" --arg key "$OVERLAY_KEY" --arg field "$OVERLAY_FIELD" \
    '(if $prefix == "" then . else .[$prefix] end) | .[$key][$field] // empty' <<<"$values"
}

# write_overlay DEPLOYMENT CLIENT_ID
write_overlay() {
  local overlay
  overlay=$(overlay_file "$1")
  mkdir -p "$(dirname "$overlay")"
  overlay_target "$1"
  if [ -n "$OVERLAY_PREFIX" ]; then
    printf '%s:\n  %s:\n    %s: %s\n' "$OVERLAY_PREFIX" "$OVERLAY_KEY" "$OVERLAY_FIELD" "$2" >"$overlay"
  else
    printf '%s:\n  %s: %s\n' "$OVERLAY_KEY" "$OVERLAY_FIELD" "$2" >"$overlay"
  fi
}

# bootstrap_sa NAME RELEASE:NS:SECRET[:pair]...: create-or-find NAME's ServiceAccount, make
# every listed release's Secret hold its client secret and its overlay hold the client id.
# A ":pair" target is a Secret holding both as client-id/client-secret keys (zot's sidecar
# reads registry-admin's client that way) and has no overlay.
# The credentials are in place when each Secret is set and the client id is in the overlay or, for
# an operator whose machine has no overlay, in the installed release; the overlay is then rewritten.
# Sets SA_ID (global: a subshell would lose it).
bootstrap_sa() {
  local name=$1 target out client_id client_secret current held release ns secret kind unchanged=true
  shift
  out=$(op service-accounts create --name="$name")
  SA_ID=$(grep -oP '\(id \K[^)]+' <<<"$out" | head -1)
  client_id=$(grep -oP 'hydra_client_id:\s*\K\S+' <<<"$out")
  [ -n "$SA_ID" ] && [ -n "$client_id" ] || { echo "cannot parse ServiceAccount $name from: $out" >&2; exit 1; }
  client_secret=$(grep -oP 'client_secret:\s*\K\S+' <<<"$out" || true)

  for target in "$@"; do
    IFS=: read -r release ns secret kind <<<"$target"
    if [ "$kind" = pair ]; then
      current=$(kubectl -n "$ns" get secret "$secret" --ignore-not-found -o jsonpath='{.data.client-id}' | base64 -d)
      [ "$current" = "$client_id" ] || unchanged=false
      continue
    fi
    current=$(kubectl -n "$ns" get secret "$secret" --ignore-not-found -o jsonpath='{.data.secret}' | base64 -d)
    if [ -z "$current" ] || [ "$current" = "$PLACEHOLDER" ]; then
      unchanged=false
    elif ! grep -q "[cC]lientID: $client_id\$" "$(overlay_file "$release")" 2>/dev/null; then
      held=$(release_client_id "$release" "$ns")
      [ "$held" = "$client_id" ] || unchanged=false
    fi
  done
  if $unchanged; then
    for target in "$@"; do
      IFS=: read -r release ns secret kind <<<"$target"
      [ "$kind" = pair ] || write_overlay "$release" "$client_id"
    done
    echo "==> $name: credentials already in place"
    return
  fi

  if [ -z "$client_secret" ]; then
    echo "==> $name: ServiceAccount existed with no recoverable secret; rotating"
    out=$(op service-accounts rotate-secret "$SA_ID")
    client_id=$(grep -oP 'hydra_client_id:\s*\K\S+' <<<"$out")
    client_secret=$(grep -oP 'client_secret:\s*\K\S+' <<<"$out")
  fi
  for target in "$@"; do
    IFS=: read -r release ns secret kind <<<"$target"
    if [ "$kind" = pair ]; then
      put_client_pair "$ns" "$secret" "$client_id" "$client_secret"
      CHANGED_DEPLOYMENTS+=("$ns/$release")
      continue
    fi
    put_secret "$ns" "$secret" "$client_secret"
    write_overlay "$release" "$client_id"
    CHANGED_DEPLOYMENTS+=("$ns/$release")
  done
}

echo "==> IAM Admin's own trusted ServiceAccount (ADR-0029 dialServiceOperator identity)"
bootstrap_sa iam-admin iam-admin:iam:iam-admin-hydra-client
# --service-name=iam fills the token hook's service_name claim, which audit-writer
# requires; it must equal iam-admin's audit source service (default "iam").
op trusted-system-services register --service-account="$SA_ID" --service-name=iam \
  --operator-endpoint="iam-$OPERATOR_HOST_SUFFIX"

echo "==> Hydra jwt-bearer client for Workload Identity token exchange (ADR-0067)"
# Not a ServiceAccount: IAM Admin authenticates to Hydra with it to turn a verified projected
# token into the bound ServiceAccount's access token. The client is
# created only when Hydra has no such client (a reset Hydra DB loses it).
wi_secret=$(kubectl -n iam get secret workload-identity-exchanger -o jsonpath='{.data.secret}' | base64 -d)
hydra_admin() { kubectl -n hydra exec deploy/hydra-admin -- hydra "$@" --endpoint http://127.0.0.1:4445; }
if ! hydra_admin get oauth2-client workload-identity-exchanger >/dev/null 2>&1; then
  # The secret goes in on stdin (import takes an array), never on the command line.
  printf '[{"client_id":"workload-identity-exchanger","client_secret":"%s","grant_types":["urn:ietf:params:oauth:grant-type:jwt-bearer"],"scope":"workload_identity","audience":["minerva-gateway"],"token_endpoint_auth_method":"client_secret_basic"}]' "$wi_secret" |
    kubectl -n hydra exec -i deploy/hydra-admin -- hydra import oauth2-client --endpoint http://127.0.0.1:4445 /dev/stdin >/dev/null
fi

echo "==> Project Service's trusted ServiceAccount (ADR-0025)"
bootstrap_sa project-service project-admin:project:project-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=project \
  --operator-endpoint="project-$OPERATOR_HOST_SUFFIX"

echo "==> Notification Service's trusted ServiceAccount (ADR-0025/0030)"
# notification-admin publishes as the same ServiceAccount as notification-worker.
bootstrap_sa notification-service \
  notification-worker:notification:notification-worker-hydra-client \
  notification-admin:notification:notification-admin-hydra-client
# --service-group: the RoleBindings the service grants itself name the group (ADR-0098).
op trusted-system-services register --service-account="$SA_ID" --service-name=notification \
  --service-group=notification --operator-endpoint="notification-$OPERATOR_HOST_SUFFIX"

echo "==> Organization Service's trusted ServiceAccount (audit sends)"
# Serves no ServiceOperatorService, so no --operator-endpoint (same as dev-bootstrap.sh).
bootstrap_sa organization-service organization-admin:organization:organization-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=organization

echo "==> Storage Service's trusted ServiceAccount (ADR-0025)"
# storage-controller publishes bucket.failed with the same identity and Secret.
bootstrap_sa storage-service storage-admin:storage:storage-admin-hydra-client \
  storage-controller:storage:storage-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=storage \
  --operator-endpoint="storage-$OPERATOR_HOST_SUFFIX"

echo "==> Audit Log Service's trusted ServiceAccount (ADR-0029/0050)"
# audit-admin dials audit-writer as this ServiceAccount to record the events of its own
# operations (retention policy changes, denied reads; ADR-0050/0133), and IAM pulls its
# permission catalog through the registration. --service-name=audit must equal
# audit-admin's audit.sourceService.
bootstrap_sa audit-log-service audit-admin:audit:audit-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=audit \
  --service-group=audit --operator-endpoint="audit-$OPERATOR_HOST_SUFFIX"

# Application execution platform (docs/todo/kind-stack-exec-platform-implementation-todo.md,
# Phase 3). Same shape as dev-bootstrap.sh's bootstrap_exec_service: a trusted
# ServiceAccount named <service>-service, registered under its service name and group
# with a <service>-operator endpoint. The orchestrator is not registered: it only needs a
# trusted ServiceAccount when it publishes notifications, which this stack does not wire.
echo "==> Config Service's trusted ServiceAccount (ADR-0025/0029)"
bootstrap_sa config-service config-admin:config:config-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=config \
  --service-group=config --operator-endpoint="config-$OPERATOR_HOST_SUFFIX"

echo "==> Application Service's trusted ServiceAccount (ADR-0025/0029)"
bootstrap_sa application-service application-admin:application:application-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=application \
  --service-group=application --operator-endpoint="application-$OPERATOR_HOST_SUFFIX"

echo "==> Release Service's trusted ServiceAccount (ADR-0025/0029)"
bootstrap_sa release-service release-admin:release:release-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=release \
  --service-group=release --operator-endpoint="release-$OPERATOR_HOST_SUFFIX"

echo "==> Build Service's trusted ServiceAccount (ADR-0025/0029)"
# build-admin and build-controller authenticate as the same ServiceAccount.
bootstrap_sa build-service \
  build-admin:build:build-hydra-client \
  build-controller:build:build-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=build \
  --service-group=build --operator-endpoint="build-$OPERATOR_HOST_SUFFIX"
# build-controller also authenticates to registry-admin's token endpoint as this
# client, so its registryToken.clientID follows the same ID as hydra.clientID.
printf 'config:\n  registryToken:\n    clientID: %s\n' \
  "$(grep -oP 'clientID: \K\S+' "$OVERLAYS/build-controller/hydra-client.yaml")" \
  >"$OVERLAYS/build-controller/registry-token.yaml"

echo "==> Workload Observability Service's trusted ServiceAccount (ADR-0025/0029/0099)"
bootstrap_sa workloadobs-service workloadobs-admin:workloadobs:workloadobs-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=workloadobs \
  --service-group=workloadobs --operator-endpoint="workloadobs-$OPERATOR_HOST_SUFFIX"

echo "==> Database Service's trusted ServiceAccount (ADR-0025/0029/0092)"
# database-backup-credentials authenticates as the same ServiceAccount: the backup bucket is
# named after the verified service (ADR-0092 Decision 3).
bootstrap_sa database-service \
  database-admin:database:database-admin-hydra-client \
  database-backup-credentials:database:database-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=database \
  --service-group=database --operator-endpoint="database-$OPERATOR_HOST_SUFFIX"

echo "==> KV Service's trusted ServiceAccount (ADR-0025/0029/0154)"
bootstrap_sa kv-service kv-admin:kv:kv-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=kv \
  --service-group=kv --operator-endpoint="kv-$OPERATOR_HOST_SUFFIX"

echo "==> Workspace Service's trusted ServiceAccount (ADR-0025/0029/0161)"
bootstrap_sa workspace-service workspace-admin:workspace:workspace-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=workspace \
  --service-group=workspace --operator-endpoint="workspace-$OPERATOR_HOST_SUFFIX"

# bootstrap_workload_sa CLUSTER NAME RELEASE:NS:SECRET...: bootstrap_sa for a ServiceAccount whose
# Secret and client id live in the workload cluster CLUSTER (one Hydra client per cluster, so audit
# and rate limits tell the clusters apart). Leaves the Platform's rollout list untouched; the
# release is upgraded in place with the new client id, and the Deployment restarted to read it.
bootstrap_workload_sa() {
  local wl=$1 name=$2 kc before spec release ns secret client_id extra
  shift 2
  kc=$STATE_DIR/kubeconfig-$wl
  [ -f "$kc" ] || { echo "no kubeconfig for $wl at $kc" >&2; exit 1; }
  # The database namespace exists only with WORKLOAD_FEATURES=database.
  for spec in "$@"; do
    IFS=: read -r release ns secret <<<"$spec"
    KUBECONFIG=$kc kubectl get namespace "$ns" >/dev/null 2>&1 || { echo "==> $wl: no $ns namespace, skipping $name"; SA_ID=; return; }
  done
  before=${#CHANGED_DEPLOYMENTS[@]}
  KUBECONFIG=$kc OVERLAY_ROOT=$OVERLAYS/clusters/${wl#minerva-dev-} bootstrap_sa "$name" "$@"
  CHANGED_DEPLOYMENTS=("${CHANGED_DEPLOYMENTS[@]:0:$before}")
  for spec in "$@"; do
    IFS=: read -r release ns secret <<<"$spec"
    # $release is the Deployment; overlay_target names the Helm release and values key of its client.
    client_id=$(grep -oP '[cC]lientID: \K\S+' "$(OVERLAY_ROOT=$OVERLAYS/clusters/${wl#minerva-dev-} overlay_file "$release")")
    overlay_target "$release"
    if KUBECONFIG=$kc helm status "$OVERLAY_RELEASE" -n "$ns" >/dev/null 2>&1; then
      # build-controller authenticates to registry-admin's token endpoint as the same client.
      extra=()
      [ "$release" != build-controller ] || extra=(--set-string "config.registryToken.clientID=$client_id")
      KUBECONFIG=$kc helm upgrade "$OVERLAY_RELEASE" "$ROOT/deploy/helm/$OVERLAY_RELEASE" -n "$ns" --reset-then-reuse-values \
        --set-string "${OVERLAY_PREFIX:+$OVERLAY_PREFIX.}$OVERLAY_KEY.$OVERLAY_FIELD=$client_id" ${extra[@]+"${extra[@]}"} >/dev/null
      KUBECONFIG=$kc kubectl -n "$ns" rollout restart "deploy/$release" >/dev/null
    fi
  done
}

# database-backup-credentials in a workload-only cluster is its own ServiceAccount, in the
# service group `database` but with no service name: the backup bucket is named after the group,
# so every cluster writes the same sys-database-backups (ADR-0092 Decision 3).
for wl in ${DEV_WORKLOAD_CLUSTERS:-}; do
  bootstrap_workload_sa "$wl" "database-backup-credentials-${wl#minerva-dev-}" \
    database-backup-credentials:database:database-admin-hydra-client
  [ -z "$SA_ID" ] || op trusted-system-services register --service-account="$SA_ID" --service-group=database
done

# build-controller in a workload-only cluster is likewise its own ServiceAccount in the service
# group `build`: the roles it needs are granted to the group. It is registered under the service
# name `build-<clusterID>`, which is how Application Service tells which cluster a call comes from
# (MintGitHubInstallationToken refuses another cluster's Project, DES-02/IMP-09). Its
# build.succeeded notifications are attributed to the group, `build`: the fan-out checks
# `<source>.notifications.receive`, which exists per service, not per cluster.
for wl in ${DEV_WORKLOAD_CLUSTERS:-}; do
  bootstrap_workload_sa "$wl" "build-controller-${wl#minerva-dev-}" \
    build-controller:build:build-hydra-client
  [ -z "$SA_ID" ] || op trusted-system-services register --service-account="$SA_ID" \
    --service-name="build-${wl#minerva-dev-}" --service-group=build
done

# The orchestrator of a workload-only cluster sends deploy notifications (release.rollout_*) as its
# own ServiceAccount in the service group `orchestrator`, with no service name; notification-worker
# attributes the events to the group. Clusters whose orchestrator has no notification.workerAddr
# is not affected: the Secret is always created (a placeholder) by stack.sh workload.
for wl in ${DEV_WORKLOAD_CLUSTERS:-}; do
  bootstrap_workload_sa "$wl" "orchestrator-${wl#minerva-dev-}" \
    orchestrator:paas-system:orchestrator-notification-hydra-client
  [ -z "$SA_ID" ] || op trusted-system-services register --service-account="$SA_ID" --service-group=orchestrator
done

# The trigger dispatcher of a workload-only cluster (ADR-0110) is its own ServiceAccount in the
# service group `function`, with no service name: it serves no catalog and sends no events, and the
# subscriber role is granted to the group.
for wl in ${DEV_WORKLOAD_CLUSTERS:-}; do
  bootstrap_workload_sa "$wl" "function-trigger-dispatcher-${wl#minerva-dev-}" \
    function-trigger-dispatcher:function:function-trigger-dispatcher-hydra-client
  [ -z "$SA_ID" ] || op trusted-system-services register --service-account="$SA_ID" --service-group=function
done

echo "==> orchestrator's deploy-notification ServiceAccount (service group orchestrator, IMP-51)"
# Same shape as a workload cluster's orchestrator (above), but on the host cluster and dialing
# notification-worker directly.
bootstrap_sa orchestrator-service orchestrator:paas-system:orchestrator-notification-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-group=orchestrator

echo "==> Metering Service's trusted ServiceAccount (ADR-0025/0029/0123)"
# The usage sources admit only the trusted system service `metering`.
bootstrap_sa metering-service metering-admin:metering:metering-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=metering \
  --service-group=metering --operator-endpoint="metering-$OPERATOR_HOST_SUFFIX"

echo "==> AI Service's trusted ServiceAccount (ADR-0025/0029)"
bootstrap_sa ai-service ai-admin:ai:ai-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=ai \
  --service-group=ai --operator-endpoint="ai-$OPERATOR_HOST_SUFFIX"

echo "==> Secret Service's trusted ServiceAccount (ADR-0025/0029/0153)"
bootstrap_sa secret-service secret-admin:secret:secret-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=secret \
  --service-group=secret --operator-endpoint="secret-$OPERATOR_HOST_SUFFIX"

echo "==> Manifest Service's trusted ServiceAccount (ADR-0025/0029/0179)"
bootstrap_sa manifest-service manifest-admin:manifest:manifest-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=manifest \
  --service-group=manifest --operator-endpoint="manifest-$OPERATOR_HOST_SUFFIX"

echo "==> PubSub Service's trusted ServiceAccount (ADR-0025/0029/0106)"
bootstrap_sa pubsub-service pubsub-admin:pubsub:pubsub-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=pubsub \
  --service-group=pubsub --operator-endpoint="pubsub-$OPERATOR_HOST_SUFFIX"

echo "==> Routing Service's trusted ServiceAccount (ADR-0025/0029/0103)"
bootstrap_sa routing-service routing-admin:routing:routing-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=routing \
  --service-group=routing --operator-endpoint="routing-$OPERATOR_HOST_SUFFIX"

echo "==> Function Service's trusted ServiceAccount (ADR-0025/0029/0108/0110)"
# function-admin and the trigger dispatcher are one service (service group "function") but
# authenticate with their own Hydra clients, so each gets a ServiceAccount.
bootstrap_sa function-service function-admin:function:function-admin-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=function \
  --service-group=function --operator-endpoint="function-$OPERATOR_HOST_SUFFIX"
# The dispatcher serves no ServiceOperatorService; service_group=function is what lets the
# pubsub.subscriber role granted to the function group reach it (ADR-0098). The Platform of a
# multi-cluster installation runs none: each workload cluster's gets its own account below.
# (An assignment, so that an API error stops the script instead of reading as absent.)
dispatcher=$(kubectl -n function get deployment function-trigger-dispatcher --ignore-not-found -o name)
if [ -n "$dispatcher" ]; then
  bootstrap_sa function-trigger-dispatcher function-trigger-dispatcher:function:function-trigger-dispatcher-hydra-client
  op trusted-system-services register --service-account="$SA_ID" --service-name=function-trigger-dispatcher \
    --service-group=function
fi

echo "==> Alertmanager bridge's platform-automation ServiceAccount (ADR-0125, ADR-0135 Decision 10)"
# SendNotification admits the platform-automation group; the bridge is not a source service, so it
# has no operator endpoint and no ingest audience.
bootstrap_sa alertmanager-bridge alertmanager-bridge:monitoring:alertmanager-bridge-hydra-client
op trusted-system-services register --service-account="$SA_ID" --service-name=alertmanager-bridge \
  --service-group=platform-automation

echo "==> Container Registry's trusted ServiceAccount (ADR-0025/0029/0050)"
# zot's token-refresh sidecar reads a copy of registry-admin's client (client-id/client-secret).
bootstrap_sa registry-service \
  registry-admin:registry:registry-admin-hydra-client \
  zot:registry:registry-hydra-client:pair
op trusted-system-services register --service-account="$SA_ID" --service-name=registry \
  --service-group=registry --operator-endpoint="registry-$OPERATOR_HOST_SUFFIX"

if [ -n "${DEV_BACKUP_REPLICATOR:-}" ]; then
  echo "==> backup-replicator's platform-automation ServiceAccount (OPS-03, ADR-0125)"
  # It lists the archiving Projects and reads each bucket with short-lived credentials.
  bootstrap_sa backup-replicator backup-replicator:paas-storage:backup-replicator-hydra-client:pair
  op trusted-system-services register --service-account="$SA_ID" --service-name=backup-replicator \
    --service-group=platform-automation
fi

echo "==> re-applying the releases so the Pods get their credentials"
# BOOTSTRAP_APPLY: another installation's way of applying them (deploy/infra/vultr/wire/wire.sh).
if [ -n "${BOOTSTRAP_APPLY:-}" ]; then "$BOOTSTRAP_APPLY" apply-bootstrap; else "$HERE/stack.sh" up; fi
for d in "${CHANGED_DEPLOYMENTS[@]}"; do
  # The Platform of a multi-cluster installation runs no workload controllers.
  # (An assignment, so that an API error stops the script instead of reading as absent.)
  found=$(kubectl -n "${d%%/*}" get deployment "${d##*/}" --ignore-not-found -o name)
  if [ -z "$found" ]; then
    echo "==> ${d##*/} is not installed here, nothing to restart"
    continue
  fi
  # A rotated secret alone does not change the Deployment, so restart explicitly.
  kubectl -n "${d%%/*}" rollout restart "deploy/${d##*/}" >/dev/null
  kubectl -n "${d%%/*}" rollout status "deploy/${d##*/}" --timeout=180s
done

# ensure_forward NS SVC PORT: `stack.sh up` above can drop the user's `make dev-stack-forward`
# (its port-forwards die when the Pods behind them roll). A port-forward whose Pod rolled keeps
# listening while every connection fails, so an open port proves nothing: ask for an HTTP
# response (any status will do), and when there is none stop whatever holds the port and
# reopen it. Ours are stopped when bootstrap exits.
FORWARD_PIDS=()
trap '[ "${#FORWARD_PIDS[@]}" -eq 0 ] || kill "${FORWARD_PIDS[@]}" 2>/dev/null || true' EXIT
ensure_forward() {
  local ns=$1 svc=$2 port=$3 pid
  if curl -s -o /dev/null --max-time 3 "http://127.0.0.1:$port/"; then return 0; fi
  echo "    port-forward svc/$svc :$port is gone or dead, reopening"
  for pid in $(ss -ltnp "sport = :$port" 2>/dev/null | grep -o 'pid=[0-9]*' | cut -d= -f2 | sort -u); do
    kill "$pid" 2>/dev/null || true
  done
  sleep 1
  kubectl -n "$ns" port-forward "svc/$svc" "$port:$port" >/dev/null 2>&1 &
  FORWARD_PIDS+=("$!")
  sleep 3
}

# wait_for_op DESC ARGS...: a Pod that just rolled out may not answer for a moment.
wait_for_op() {
  local desc=$1 attempt out
  shift
  for attempt in 1 2 3 4 5 6; do
    out=$(op "$@" 2>&1) && return 0
    echo "    retrying $desc ($attempt/6): ${out##*$'\n'}" >&2
    sleep 5
  done
  echo "$desc kept failing:" >&2
  echo "$out" >&2
  return 1
}

echo "==> pulling the services' permission catalogs into IAM (ADR-0029)"
ensure_forward traefik traefik 8000
ensure_forward hydra hydra-public 4444
ensure_forward traefik traefik-internal 8001
wait_for_op "project catalog" trusted-system-services init-catalog --service-name=project
wait_for_op "notification catalog" trusted-system-services init-catalog --service-name=notification
wait_for_op "iam catalog" trusted-system-services init-catalog --service-name=iam
wait_for_op "storage catalog" trusted-system-services init-catalog --service-name=storage
wait_for_op "audit catalog" trusted-system-services init-catalog --service-name=audit
for svc in config application release build registry workloadobs database kv workspace secret metering ai pubsub routing function manifest; do
  wait_for_op "$svc catalog" trusted-system-services init-catalog --service-name="$svc"
done
# ADR-0057: the internal Project never goes through CreateProject, so grant
# notification-worker's own ServiceAccount its RoleBinding there explicitly.
op bootstrap enable-internal-project-core-services
# Last, once the workload-only clusters have their clients: only then may Projects land on them.
# DEV_ACTIVATE_CLUSTERS=0 leaves them STANDBY for an operator to check and activate
# (deploy/infra/vultr/wire/wire.sh).
if [ "${DEV_ACTIVATE_CLUSTERS:-1}" != 0 ]; then
  # shellcheck source=activate-clusters.sh
  . "$HERE/activate-clusters.sh"
  for wl in ${DEV_WORKLOAD_CLUSTERS:-}; do
    activate_dev_cluster "${wl#minerva-dev-}"
  done
fi
echo "==> done"
