#!/bin/sh
# usage: d3-bench.sh <pod>  -- 同一Pod内(localhost)でpg_test_fsyncとpgbench(TPC-B, 書き込み)
K="kubectl --context kind-minerva-dev -n spike-db"
P=$1
until $K exec $P -- pg_isready -h localhost -q; do sleep 1; done
echo "== $P pg_test_fsync (fdatasync / fsync, ops/sec)"
$K exec $P -- sh -c 'cd /data && pg_test_fsync -s 3 -f /data/fsync.tmp 2>&1 | grep -E "^\s+(fdatasync|fsync) "'
$K exec $P -- pgbench -h localhost -U postgres -i -s 10 postgres >/dev/null 2>&1
for c in 1 8 32; do
  echo "== $P pgbench c=$c"
  $K exec $P -- pgbench -h localhost -U postgres -c $c -j 4 -T 30 postgres 2>&1 | grep -E "tps|latency average"
done
