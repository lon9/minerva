#!/usr/bin/env bash
# S4: Knative Service を FROM+1..TO 件、Pod 0 のまま作り、etcd使用量とKnativeのメモリを測る。
# 使い方: s4-capacity.sh create <from> <to> | measure
# initial-scale=0（config-autoscalerのallow-zero-initial-scale）でPodを作らない。
set -euo pipefail
CLUSTER=${CLUSTER:-minerva-spike-faas}
NAMESPACES=20
ETCD_POD=etcd-$CLUSTER-control-plane

etcdctl() {
  kubectl -n kube-system exec "$ETCD_POD" -- etcdctl --endpoints=https://127.0.0.1:2379 \
    --cacert=/etc/kubernetes/pki/etcd/ca.crt --cert=/etc/kubernetes/pki/etcd/server.crt --key=/etc/kubernetes/pki/etcd/server.key "$@"
}

gen() { # $1=index
  local i=$1 ns; ns=cap-$(printf '%02d' $((i % NAMESPACES)))
  cat <<YAML
apiVersion: serving.knative.dev/v1
kind: Service
metadata: {name: fn-$i, namespace: $ns}
spec:
  template:
    metadata: {annotations: {autoscaling.knative.dev/initial-scale: "0", autoscaling.knative.dev/min-scale: "0"}}
    spec:
      runtimeClassName: gvisor
      securityContext: {runAsUser: 65532}
      containerConcurrency: 10
      timeoutSeconds: 60
      containers:
      - image: ghcr.io/knative/helloworld-go:latest
        ports: [{containerPort: 8080}]
        env: [{name: TARGET, value: "fn-$i"}]
        resources: {requests: {cpu: 50m, memory: 64Mi}, limits: {cpu: 250m, memory: 128Mi}}
---
YAML
}

measure() {
  etcdctl compaction "$(etcdctl endpoint status -w json | python3 -c 'import json,sys; print(json.load(sys.stdin)[0]["Status"]["header"]["revision"])')" >/dev/null
  etcdctl --command-timeout=120s defrag >/dev/null
  etcdctl endpoint status -w json | python3 -c 'import json,sys; s=json.load(sys.stdin)[0]["Status"]; print("etcd dbSize=%d dbSizeInUse=%d"%(s["dbSize"],s["dbSizeInUse"]))'
  echo "ksvc=$(kubectl get ksvc -A --no-headers | wc -l)"
  kubectl -n knative-serving top pod --no-headers 2>/dev/null || echo "metrics-server unavailable"
}

case $1 in
  create)
    FROM=$2; TO=$3
    for n in $(seq 0 $((NAMESPACES - 1))); do kubectl create ns "cap-$(printf '%02d' "$n")" --dry-run=client -o yaml | kubectl apply -f - >/dev/null; done
    export -f gen; export NAMESPACES
    seq $((FROM + 1)) "$TO" | xargs -P 8 -n 25 bash -c 'for i in "$@"; do gen $i; done | kubectl apply -f - >/dev/null' _
    ;;
  measure) measure ;;
esac
