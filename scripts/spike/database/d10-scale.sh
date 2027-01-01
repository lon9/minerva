#!/bin/sh
# usage: d10-scale.sh <N>  -- nano相当の単一インスタンスClusterをN個作り、Ready時間・etcd・メモリを測る
N=${1:-20}; X="kubectl --context kind-minerva-dev"
etcd() { $X get --raw /metrics | awk '/^apiserver_storage_size_bytes/{printf "%d\n",$2/1024}'; }
stat() { docker exec minerva-dev-worker crictl stats -o json 2>/dev/null | python3 -c "
import sys,json
d=json.load(sys.stdin)['stats']
def m(f): return sum(int(s['memory']['workingSetBytes']['value']) for s in d if f(s['attributes']['labels'].get('io.kubernetes.pod.namespace','')))
print('workingset_MiB spike-db=%d cnpg-system=%d' % (m(lambda n:n=='spike-db')>>20, m(lambda n:n=='cnpg-system')>>20))"; }
echo "etcd_KiB_before=$(etcd)"; stat; free -m | awk 'NR==2{print "host_used_MiB="$3" avail="$7}'
s=$(date +%s)
for i in $(seq 1 $N); do
cat <<YAML | $X apply -f - >/dev/null
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata: {name: d10-$i, namespace: spike-db}
spec:
  instances: 1
  enableSuperuserAccess: false
  storage: {size: 1Gi}
  resources: {requests: {cpu: 50m, memory: 128Mi}, limits: {memory: 256Mi}}
  postgresql:
    parameters: {shared_buffers: 32MB, max_connections: "30", work_mem: 2MB, maintenance_work_mem: 16MB, max_wal_size: 256MB, min_wal_size: 32MB}
YAML
done
$X -n spike-db wait cluster --all --for=condition=Ready --timeout=900s >/dev/null 2>&1
echo "all_ready_after=$(( $(date +%s)-s ))s ready=$($X -n spike-db get cluster --no-headers | grep -c 'healthy')/$N"
sleep 60; echo "etcd_KiB_after=$(etcd)"; stat; free -m | awk 'NR==2{print "host_used_MiB="$3" avail="$7}'
