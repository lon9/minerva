#!/usr/bin/env bash
# S7: env-s1 内のJob（function-invokerの代役）から Function を呼ぶ。使い方: s7-job.sh <名前> <curl引数...>
# gVisor・非root・restricted の Pod。NetworkPolicy は ADR-0081 の既定 + knative-netpol.yaml のまま。
set -euo pipefail
NAME=$1; shift
kubectl -n env-s1 delete job "$NAME" --ignore-not-found >/dev/null
kubectl apply -f - <<YAML >/dev/null
apiVersion: batch/v1
kind: Job
metadata: {name: $NAME, namespace: env-s1}
spec:
  backoffLimit: 0
  ttlSecondsAfterFinished: 600
  template:
    spec:
      runtimeClassName: gvisor
      restartPolicy: Never
      securityContext: {runAsUser: 65532, runAsNonRoot: true, seccompProfile: {type: RuntimeDefault}}
      containers:
      - name: invoke
        image: curlimages/curl:8.11.1
        args: [-sk, -m, "30", -o, /dev/null, -w, "%{http_code} %{time_total}s", $(printf '"%s", ' "$@" | sed 's/, $//')]
        securityContext: {allowPrivilegeEscalation: false, capabilities: {drop: [ALL]}}
YAML
for _ in $(seq 60); do
  s=$(kubectl -n env-s1 get job "$NAME" -o jsonpath='{.status.succeeded}{.status.failed}')
  [ -n "$s" ] && break; sleep 2
done
echo "job=$NAME succeeded/failed=${s:-timeout}  log: $(kubectl -n env-s1 logs job/"$NAME" 2>&1 | tail -1)"
