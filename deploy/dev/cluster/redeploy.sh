#!/usr/bin/env bash
# Rebuild the images of one or more stack releases, load them into the kind nodes and
# restart their workloads: `redeploy.sh [--dry-run] <release>...` (release = first column
# of stack-values/releases.tsv).
#
# Why this exists: `stack.sh up` builds an image only when it is missing, and the tag never
# changes (IMAGE_TAG), so `helm upgrade` renders an identical Deployment and leaves the Pods
# on the old image. Chart or values changes need `stack.sh up`; code changes need this.
#
# --dry-run prints the commands without running them (no cluster or Docker needed).
# Never wrap this in `flock tmp/air-build.lock` either: the builds take that lock themselves.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../../.." && pwd)
cd "$ROOT"
VALUES=$ROOT/deploy/dev/cluster/stack-values
CLUSTER=${DEV_CLUSTER_NAME:-minerva-dev}
STATE_DIR=${DEV_CLUSTER_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/minerva/dev-cluster}
# Same naming as stack.sh/up.sh: only the default cluster keeps the historical kubeconfig path.
if [ "$CLUSTER" = minerva-dev ]; then kubeconfig_name=kubeconfig; else kubeconfig_name=kubeconfig-$CLUSTER; fi
export KUBECONFIG=${DEV_CLUSTER_KUBECONFIG:-$STATE_DIR/$kubeconfig_name}
IMAGE_REGISTRY=${IMAGE_REGISTRY:-ghcr.io/minerva}
IMAGE_TAG=${IMAGE_TAG:-0.1.0}
ROLLOUT_TIMEOUT=${ROLLOUT_TIMEOUT:-180s}

dry_run=
case "${1:-}" in --dry-run) dry_run=1; shift ;; esac
[ $# -gt 0 ] || { echo "usage: $0 [--dry-run] <release>..." >&2; exit 2; }

# run CMD...: print it, and execute it unless --dry-run.
run() {
  echo "+ $*"
  [ -n "$dry_run" ] || "$@"
}

# release_row RELEASE: "chart namespace" from releases.tsv, empty when unknown.
release_row() {
  grep -vE '^\s*(#|$)' "$VALUES/releases.tsv" | awk -v r="$1" '$1 == r { print $2, $3 }'
}

# release_services CHART: the service names of our images the values file asks for
# (same extraction as stack.sh's load_images; function-invoker comes from orchestrator's
# functionInvokerImage). zot's own image is upstream; only its credentials sidecar is ours.
release_services() {
  if [ "$1" = zot ]; then echo registry-s3-credentials; return; fi
  sed -nE "s#^[[:space:]]*(repository|functionInvokerImage):[[:space:]]+$IMAGE_REGISTRY/([a-z0-9-]+)(:[^[:space:]]+)?[[:space:]]*\$#\2#p" \
    "$VALUES/$1.yaml" 2>/dev/null | sort -u
}

build_image() {
  local svc=$1 ref=$2
  mkdir -p tmp
  case "$svc" in
    registry-s3-credentials)
      run flock tmp/air-build.lock make image-registry-s3-credentials REGISTRY_S3_CREDENTIALS_IMAGE="$ref" ;;
    *)
      run flock tmp/air-build.lock make "image-$svc" IMAGE_REGISTRY="$IMAGE_REGISTRY" IMAGE_TAG="$IMAGE_TAG" ;;
  esac
}

# restart_release RELEASE NAMESPACE: restart every Deployment/StatefulSet/DaemonSet Helm
# installed for the release, then wait for the rollout.
restart_release() {
  local release=$1 ns=$2 kind name rel found=
  if [ -n "$dry_run" ]; then
    echo "+ kubectl -n $ns rollout restart <workloads of release $release>"
    echo "+ kubectl -n $ns rollout status <workloads of release $release> --timeout=$ROLLOUT_TIMEOUT"
    return
  fi
  while read -r kind name rel; do
    [ "$rel" = "$release" ] || continue
    found=1
    run kubectl -n "$ns" rollout restart "$kind/$name"
    run kubectl -n "$ns" rollout status "$kind/$name" --timeout="$ROLLOUT_TIMEOUT"
  done < <(kubectl -n "$ns" get deploy,sts,ds --no-headers \
    -o custom-columns='KIND:.kind,NAME:.metadata.name,REL:.metadata.annotations.meta\.helm\.sh/release-name')
  [ -n "$found" ] || { echo "no workload of release $release in namespace $ns" >&2; return 1; }
}

redeploy() {
  local release=$1 row chart ns svc ref services
  row=$(release_row "$release")
  [ -n "$row" ] || { echo "unknown release: $release (see $VALUES/releases.tsv)" >&2; return 1; }
  read -r chart ns <<<"$row"
  services=$(release_services "$chart")
  [ -n "$services" ] || {
    echo "release $release ships no $IMAGE_REGISTRY image; change its chart or values with 'stack.sh up'" >&2
    return 1
  }
  echo "==> $release ($chart) in $ns"
  for svc in $services; do
    ref=$IMAGE_REGISTRY/$svc:$IMAGE_TAG
    build_image "$svc" "$ref"
    run kind load docker-image "$ref" --name "$CLUSTER"
  done
  restart_release "$release" "$ns"
  if [ -z "$dry_run" ]; then
    kubectl -n "$ns" get pods -o custom-columns='POD:.metadata.name,STARTED:.status.startTime,PHASE:.status.phase'
  fi
}

if [ -z "$dry_run" ]; then
  for tool in kubectl docker kind make flock; do
    command -v "$tool" >/dev/null || { echo "missing required tool: $tool" >&2; exit 1; }
  done
  kubectl cluster-info >/dev/null 2>&1 || { echo "dev cluster not reachable; run 'make dev-cluster-up' first" >&2; exit 1; }
fi

for release in "$@"; do redeploy "$release"; done

cat <<'EOF'
Done. If the change added or renamed a permission key or a grantable role, rerun
`make dev-stack-bootstrap` (otherwise: `not declared by "<service>"`). A restarted
Traefik/Hydra drops the 8000/8001/4444 port-forwards (kind-stack-preflight).
EOF
