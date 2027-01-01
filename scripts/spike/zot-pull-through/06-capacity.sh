#!/usr/bin/env bash
# Item 6: a 300Mi tmpfs cache (zot-small.yaml) fed 4 x ~100MiB images (repo t/cap, tags t1..t4, pushed to zot-up) by tag, one by one.
#   zot-cs-a: no retention.   zot-cs-b: retention keeps the most recently pulled tag per repo (delay 1m, GC every 1m).
# Prints each pull's result, and `df` of the data dir.
source "$(dirname "$0")/lib.sh"; set +e
inpod() { k -n registry exec skopeo -- "$@"; }
for c in a b; do
  echo "== zot-cs-$c =="
  for i in 1 2 3 4; do
    r=$(inpod skopeo copy --src-tls-verify=false --dest-tls-verify=false docker://zot-cs-$c.registry.svc:5000/t/cap:t$i dir:/tmp/o-$c$i 2>&1 | tail -1); inpod rm -rf /tmp/o-$c$i
    echo "pull t$i: ${r:0:150}"
    [ "$c" = b ] && sleep 75   # let retention + GC run between pulls
  done
  echo "tags in cache: $(inpod curl -s http://zot-cs-$c.registry.svc:5000/v2/t/cap/tags/list)"
  echo "re-pull t1: $(inpod skopeo copy --src-tls-verify=false --dest-tls-verify=false docker://zot-cs-$c.registry.svc:5000/t/cap:t1 dir:/tmp/o-$c-again 2>&1 | tail -1 | cut -c1-150)"; inpod rm -rf /tmp/o-$c-again
done
