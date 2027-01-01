#!/usr/bin/env bash
# S6: 低速・大量のFunction(slow)が、同じactivatorを通る別のFunction(victim)のレイテンシに影響するか。
# 使い方: s6-neighbor.sh <victimホスト> <load: 0|1> 。結果: victimのp50/p95/p99(ms)
set -euo pipefail
VICTIM=$1; LOAD=${2:-0}; N=${N:-300}
IP=$(kubectl -n traefik get svc traefik -o jsonpath='{.spec.clusterIP}')
if [ "$LOAD" = 1 ]; then
  "$(dirname "$0")/load.sh" slow.apps.localtest.me /cgi-bin/slow "${CONC:-60}" 45 >/dev/null 2>&1 &
  sleep 12
fi
kubectl exec curlbox -- sh -c "for i in \$(seq $N); do curl -sk -m 20 -o /dev/null -w '%{http_code} %{time_total}\n' --resolve $VICTIM:443:$IP https://$VICTIM/; done" > /tmp/s6.out
wait || true
python3 - <<'PY'
import math
rows=[l.split() for l in open('/tmp/s6.out') if l.strip()]
ok=[float(t)*1000 for c,t in rows if c=='200']
ok.sort(); n=len(ok)
q=lambda p: ok[min(n-1, math.ceil(n*p)-1)]
print("n=%d non200=%d p50=%.0fms p95=%.0fms p99=%.0fms max=%.0fms"%(len(rows),len(rows)-n,q(.5),q(.95),q(.99),ok[-1]))
PY
