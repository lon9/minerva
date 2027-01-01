#!/usr/bin/env bash
# Spike C6: how many idle kv.nano-shaped Valkey Pods fit on the Kind cluster.
# Usage: scale.sh up|step N|down. Plain (non-TLS) Valkey: this measures Pod density cost, not TLS.
set -euo pipefail
C="kubectl --context kind-minerva-dev"
K="$C -n kv-scale"
case "${1:-}" in
up)
  $C apply -f - <<'Y'
apiVersion: v1
kind: Namespace
metadata: {name: kv-scale, labels: {pod-security.kubernetes.io/enforce: restricted}}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: kvs, namespace: kv-scale}
spec:
  replicas: 0
  strategy: {type: Recreate}
  selector: {matchLabels: {app: kvs}}
  template:
    metadata: {labels: {app: kvs}}
    spec:
      securityContext: {runAsNonRoot: true, runAsUser: 999, runAsGroup: 999, seccompProfile: {type: RuntimeDefault}}
      containers:
      - name: valkey
        image: valkey/valkey:8.1-alpine
        args: [valkey-server, --save, "", --appendonly, "no", --maxmemory, 64mb, --maxmemory-policy, allkeys-lru, --maxclients, "1000"]
        securityContext: {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: [ALL]}}
        resources:
          requests: {cpu: 50m, memory: 128Mi}
          limits: {cpu: 250m, memory: 128Mi}
        volumeMounts: [{name: data, mountPath: /data}]
      volumes: [{name: data, emptyDir: {sizeLimit: 16Mi}}]
Y
  ;;
step)
  n=$2
  free0=$(free -m | awk '/^Mem:/{print $3}')
  s=$(date +%s)
  $K scale deploy/kvs --replicas="$n"
  until [ "$($K get deploy kvs -o jsonpath='{.status.readyReplicas}')" = "$n" ]; do sleep 2; [ $(( $(date +%s) - s )) -gt 600 ] && { echo TIMEOUT; break; }; done
  e=$(( $(date +%s) - s ))
  sleep 20
  free1=$(free -m | awk '/^Mem:/{print $3}')
  echo "replicas=$n ready_after=${e}s host_used_MB: $free0 -> $free1 (delta $((free1-free0)))"
  $K get pods -o wide --no-headers | awk '{print $7}' | sort | uniq -c
  $K get pods --no-headers | awk '{print $3}' | sort | uniq -c
  ;;
down) $C delete ns kv-scale --wait=false ;;
esac
