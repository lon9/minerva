#!/usr/bin/env bash
# S3: scale-to-zero後の0→1の応答時間。使い方: s3-coldstart.sh <namespace> <ksvc名> <回数>
# 前提: default NamespaceにPod curlbox(curlimages/curl, sleep infinity)がある。
# config-autoscalerで scale-to-zero-grace-period=5s, stable-window=6s にしておく。
set -euo pipefail
NS=$1; NAME=$2; N=${3:-20}
HOST=$NAME.apps.localtest.me
IP=$(kubectl -n traefik get svc traefik -o jsonpath='{.spec.clusterIP}')
for i in $(seq "$N"); do
  until [ -z "$(kubectl -n "$NS" get pods -l serving.knative.dev/service="$NAME" -o name)" ]; do sleep 1; done
  sleep 2
  kubectl -n default exec curlbox -- curl -sk -m 60 -o /dev/null -w '%{http_code} %{time_total}\n' \
    --resolve "$HOST:443:$IP" "https://$HOST/"
done
