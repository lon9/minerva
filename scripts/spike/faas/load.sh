#!/usr/bin/env bash
# curlbox から並列ループで負荷をかける。使い方: load.sh <host> <path> <並列数> <秒>
set -euo pipefail
HOST=$1; P=$2; C=$3; D=$4
IP=$(kubectl -n traefik get svc traefik -o jsonpath='{.spec.clusterIP}')
kubectl exec curlbox -- sh -c "for j in \$(seq $C); do (end=\$((\$(date +%s)+$D)); while [ \$(date +%s) -lt \$end ]; do curl -sk -m 20 -o /dev/null -w '%{http_code} %{time_total}\n' --resolve $HOST:443:$IP https://$HOST$P; done) & done; wait"
