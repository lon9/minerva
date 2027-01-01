#!/usr/bin/env bash
# smoke-image-kind.sh KIND_CLUSTER IMAGE...: loads each local image into the kind cluster
# and starts it as a Pod with no configuration. It passes when the kubelet ran the program
# and the program wrote its own output (a service refuses to start without configuration).
# The kubeconfig is the caller's; only the namespace image-smoke is touched.
set -euo pipefail

[ $# -ge 2 ] || { echo "usage: $0 KIND_CLUSTER IMAGE..." >&2; exit 2; }
cluster=$1
shift
ctx=kind-$cluster
ns=image-smoke
TIMEOUT_SECONDS=${TIMEOUT_SECONDS:-120}

kubectl --context "$ctx" create namespace "$ns" >/dev/null
trap 'kubectl --context "$ctx" delete namespace "$ns" --wait=false >/dev/null' EXIT

failed=0
n=0
for image in "$@"; do
  n=$((n + 1))
  pod=smoke-$n
  kind load docker-image "$image" --name "$cluster" >/dev/null
  kubectl --context "$ctx" -n "$ns" run "$pod" --image="$image" --image-pull-policy=Never --restart=Never >/dev/null
  phase=""
  deadline=$((SECONDS + TIMEOUT_SECONDS))
  while [ "$SECONDS" -lt "$deadline" ]; do
    phase=$(kubectl --context "$ctx" -n "$ns" get pod "$pod" -o jsonpath='{.status.phase}')
    case $phase in Running | Succeeded | Failed) break ;; esac
    sleep 2
  done
  logs=$(kubectl --context "$ctx" -n "$ns" logs "$pod" 2>&1) || logs=""
  exit_code=$(kubectl --context "$ctx" -n "$ns" get pod "$pod" -o jsonpath='{.status.containerStatuses[0].state.terminated.exitCode}')
  if [ -z "$logs" ] || [ "${exit_code:-0}" -ge 125 ] || grep -qE 'exec format error|^panic: |^fatal error: ' <<<"$logs"; then
    echo "FAIL $image: phase=$phase exit=${exit_code:-none}" >&2
    kubectl --context "$ctx" -n "$ns" describe pod "$pod" | tail -n 15 >&2
    printf '%s\n' "$logs" | tail -n 10 >&2
    failed=1
  else
    echo "ok   $image: phase=$phase exit=${exit_code:-none}: $(tail -n 1 <<<"$logs" | cut -c1-150)"
  fi
done
exit "$failed"
