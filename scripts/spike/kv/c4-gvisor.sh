#!/usr/bin/env bash
# Spike C4: valkey-benchmark under runc vs gVisor (runsc), loopback in one Pod.
# Usage: c4-gvisor.sh [context]   (needs RuntimeClass "gvisor")
set -euo pipefail
CTX=${1:-kind-minerva-dev}
NS=kv-spike-c4
K="kubectl --context $CTX"
$K create ns $NS --dry-run=client -o yaml | $K apply -f - >/dev/null
for rt in runc gvisor; do
  $K -n $NS delete pod bench-$rt --ignore-not-found --wait >/dev/null
  rc=""; [ "$rt" = gvisor ] && rc="runtimeClassName: gvisor"
  cat <<YAML | $K -n $NS apply -f - >/dev/null
apiVersion: v1
kind: Pod
metadata: {name: bench-$rt}
spec:
  $rc
  restartPolicy: Never
  containers:
  - name: b
    image: valkey/valkey:8.1-alpine
    command: [sh, -c]
    args:
    - |
      valkey-server --save "" --appendonly no --daemonize yes >/dev/null
      sleep 1
      for c in 50 200; do
        echo "== clients=\$c"
        valkey-benchmark -q -c \$c -n 200000 -t set,get -d 64 --csv
        valkey-benchmark -q -c \$c -n 100000 -t get -P 1 --csv | head -1 >/dev/null
      done
    resources: {limits: {cpu: "1", memory: 256Mi}, requests: {cpu: 500m, memory: 128Mi}}
YAML
  $K -n $NS wait --for=jsonpath='{.status.phase}'=Succeeded pod/bench-$rt --timeout=180s >/dev/null
  echo "##### $rt"; $K -n $NS logs bench-$rt
done
$K delete ns $NS --wait=false >/dev/null
