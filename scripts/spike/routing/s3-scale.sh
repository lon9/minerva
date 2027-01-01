#!/usr/bin/env bash
# ルーティングサービス 実機スパイクS3: 規模の実測（docs/spikes/routing-service-spike-plan.md）。
# 前提: setup.sh で作ったクラスタ(KUBECONFIG設定済み)。env-s1 に反映確認用のアプリ(app-s1)があること。
#
# 使い方: s3-scale.sh <累計ドメイン数>...   例: s3-scale.sh 50 100 200
# 各ステップで、累計がその数になるまで env-s3-NN Namespace(1つ20ドメイン、ADR-0081相当の制約付き)に
# Certificate を作り、発行されたら IngressRoute を作る。ステップごとに
#   - 発行に掛かった時間と、時間切れで未発行のまま残った数
#   - etcd に載るバイト数（ドメイン関連の種類別。値の生バイト）
#   - 主なコンポーネントのメモリ
#   - IngressRoute を1本足してから実際にルーティングされるまでの遅延（5回）
# をTSVの1行にして $OUT（既定は標準出力）に追記する。
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
OUT=${OUT:-/dev/stdout}
PER_NS=${PER_NS:-20}
ISSUE_TIMEOUT=${ISSUE_TIMEOUT:-900}
CLUSTER=${CLUSTER:-minerva-spike-routing}
ETCD_POD=$(kubectl -n kube-system get pod -l component=etcd -o jsonpath='{.items[0].metadata.name}')

etcdctl() {
  kubectl -n kube-system exec "$ETCD_POD" -- etcdctl --endpoints=https://127.0.0.1:2379 \
    --cacert=/etc/kubernetes/pki/etcd/ca.crt --cert=/etc/kubernetes/pki/etcd/server.crt \
    --key=/etc/kubernetes/pki/etcd/server.key "$@"
}

# prefix -> "<objects> <bytes>"
etcd_usage() {
  local prefix=$1 keys bytes
  keys=$(etcdctl get "$prefix" --prefix --keys-only | grep -c '^/registry' || true)
  bytes=$(etcdctl get "$prefix" --prefix --print-value-only | wc -c)
  echo "$keys $bytes"
}

# 標準入力が空（ステップ0など）のときはkubectl applyを呼ばない
apply_if_any() {
  local manifests
  manifests=$(cat)
  [ -z "$manifests" ] || kubectl apply -f - <<<"$manifests" >/dev/null
}

ns_name() { printf 'env-s3-%02d' "$1"; }

ensure_ns() {
  local ns=$1
  kubectl get ns "$ns" >/dev/null 2>&1 && return
  sed "s/env-s1/$ns/g" "$HERE/env-ns.yaml" | kubectl apply -f - >/dev/null
  # 実アプリ相当のService1つ（ResourceQuotaのservices枠を1つ使う）。IngressRouteの行き先。
  kubectl apply -n "$ns" -f - >/dev/null <<YAML
apiVersion: v1
kind: Service
metadata: {name: app}
spec: {selector: {app: none}, ports: [{port: 8080}]}
YAML
}

# 名前の正規表現に合う実行中コンテナのメモリ(workingSet)をMiBで "<name>=<MiB>" 区切りで出す
mem_mib() {
  for node in "$CLUSTER-control-plane" "$CLUSTER-worker"; do
    docker exec "$node" crictl stats -o json 2>/dev/null
  done | python3 -c '
import json, re, sys
pat = re.compile(sys.argv[1]); tot = {}
dec = json.JSONDecoder(); s = sys.stdin.read(); i = 0
while True:
    while i < len(s) and s[i].isspace():
        i += 1
    if i >= len(s):
        break
    o, i = dec.raw_decode(s, i)
    for st in o.get("stats", []):
        n = st["attributes"]["metadata"]["name"]
        if pat.search(n):
            b = int(st.get("memory", {}).get("workingSetBytes", {}).get("value", 0))
            tot[n] = tot.get(n, 0) + b
print(",".join("%s=%d" % (k, v // 1048576) for k, v in sorted(tot.items())))' "$1"
}

http_code() { # host ip
  kubectl -n default exec curlbox -- curl -sk -m 2 -o /dev/null -w '%{http_code}' \
    --resolve "$1:443:$2" "https://$1/" 2>/dev/null || echo 000
}

# IngressRoute を1本足してから、そのホストが200を返すまでの秒数
reload_latency() { # idx
  local host="probe$1.spike.test" ip start now code
  ip=$(kubectl -n traefik get svc traefik -o jsonpath='{.spec.clusterIP}')
  kubectl apply -n env-s1 -f - >/dev/null <<YAML
apiVersion: traefik.io/v1alpha1
kind: IngressRoute
metadata: {name: probe-$1}
spec:
  entryPoints: [apps]
  routes: [{kind: Rule, match: "Host(\`$host\`)", services: [{name: app-s1, port: 8080}]}]
  tls: {secretName: cd-a-tls}
YAML
  start=$(date +%s.%N)
  for _ in $(seq 1 300); do
    code=$(http_code "$host" "$ip")
    [ "$code" = 200 ] && break
    sleep 0.1
  done
  now=$(date +%s.%N)
  kubectl delete ingressroute -n env-s1 "probe-$1" >/dev/null
  echo "$now $start" | awk '{printf "%.2f", $1-$2}'
}

kubectl -n default get pod curlbox >/dev/null 2>&1 ||
  kubectl -n default run curlbox --image=curlimages/curl:8.11.1 --restart=Never -- sleep 86400 >/dev/null
kubectl -n default wait --for=condition=Ready pod/curlbox --timeout=60s >/dev/null

# 再実行時は既存のドメイン数から続ける
current=$(kubectl get certificate -A --no-headers 2>/dev/null | awk '$1 ~ /^env-s3-/' | wc -l)

printf 'domains\tissue_s\tnot_ready\tcert_objs\tcert_B\tcr_objs\tcr_B\torder_objs\torder_B\tsecret_objs\tsecret_B\tir_objs\tir_B\tmem_MiB\treload_s\n' >>"$OUT"

for target in "$@"; do
  start=$(date +%s)
  for ((i = current; i < target; i++)); do
    ns=$(ns_name $((i / PER_NS + 1)))
    ensure_ns "$ns"
    printf 'apiVersion: cert-manager.io/v1\nkind: Certificate\nmetadata: {name: d%04d, namespace: %s}\nspec:\n  secretName: d%04d-tls\n  dnsNames: [d%04d.spike.test]\n  issuerRef: {kind: ClusterIssuer, name: custom-domains-acme-http01}\n  privateKey: {rotationPolicy: Always}\n---\n' "$i" "$ns" "$i" "$i"
  done | apply_if_any

  # 発行待ち（Readyでないものが無くなるまで、またはタイムアウト）
  while :; do
    not_ready=$(kubectl get certificate -A --no-headers | awk '$1 ~ /^env-s3-/ && $3 != "True"' | wc -l)
    [ "$not_ready" -eq 0 ] && break
    [ $(($(date +%s) - start)) -gt "$ISSUE_TIMEOUT" ] && break
    sleep 5
  done
  issue_s=$(($(date +%s) - start))

  for ((i = current; i < target; i++)); do
    ns=$(ns_name $((i / PER_NS + 1)))
    printf 'apiVersion: traefik.io/v1alpha1\nkind: IngressRoute\nmetadata: {name: d%04d, namespace: %s}\nspec:\n  entryPoints: [apps]\n  routes: [{kind: Rule, match: "Host(`d%04d.spike.test`)", services: [{name: app, port: 8080}]}]\n  tls: {secretName: d%04d-tls}\n---\n' "$i" "$ns" "$i" "$i"
  done | apply_if_any
  current=$target
  sleep 20

  read -r co cb < <(etcd_usage /registry/cert-manager.io/certificates/env-s3-)
  read -r ro rb < <(etcd_usage /registry/cert-manager.io/certificaterequests/env-s3-)
  read -r oo ob < <(etcd_usage /registry/acme.cert-manager.io/orders/env-s3-)
  read -r so sb < <(etcd_usage /registry/secrets/env-s3-)
  read -r io ib < <(etcd_usage /registry/traefik.io/ingressroutes/env-s3-)
  mem=$(mem_mib '^(cert-manager-controller|traefik|coredns|pebble|kube-apiserver|etcd)$')
  lat=""
  for n in 1 2 3 4 5; do lat+="$(reload_latency "$n") "; done
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' \
    "$target" "$issue_s" "$not_ready" "$co" "$cb" "$ro" "$rb" "$oo" "$ob" "$so" "$sb" "$io" "$ib" "$mem" "${lat% }" >>"$OUT"
done
