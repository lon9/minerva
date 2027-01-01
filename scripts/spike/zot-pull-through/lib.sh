#!/usr/bin/env bash
# Shared helpers for the zot pull-through spike (docs/spikes/zot-pull-through-cache-spike-plan.md).
# Credentials live in tmp/zot-spike/<name>.cred ("client_id client_secret", gitignored); never commit them.
# skopeo runs in a container on the kind network so it can resolve the node name zot puts in its
# 401 challenge realm (http://minerva-dev-control-plane:30103/token).
set -euo pipefail
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)
SPIKE_DIR=$ROOT/tmp/zot-spike
CTX=${SPIKE_CTX:-kind-minerva-dev}
UPSTREAM=${SPIKE_UPSTREAM:-minerva-dev-control-plane:30500}   # Platform zot via platform-expose NodePort
PROJECT_A=${PROJECT_A:-c9d92850-93cd-4440-aacc-e78c90b60426}
PROJECT_B=${PROJECT_B:-ba26177b-330f-4b65-afba-77fb8b387210}
SKOPEO_IMAGE=quay.io/skopeo/stable:latest

k() { kubectl --context "$CTX" "$@"; }

# skopeo_run <cred-name|-> <skopeo args...>: runs skopeo; the credential is passed via --creds.
skopeo_run() {
  local cred=$1; shift
  local args=(--tls-verify=false)
  if [ "$cred" != "-" ]; then read -r u p < "$SPIKE_DIR/$cred.cred"; args+=(--creds "$u:$p"); fi
  docker run --rm --network kind "$SKOPEO_IMAGE" "$1" "${args[@]}" "${@:2}"
}
