#!/usr/bin/env bash
# PubSub スパイク16(a)(b) の検証環境（docs/spikes/application-execution-spike-plan.md の16）。
# 既存の kind クラスタ（kubectl の現在コンテキスト）に namespace spike16 を作り、専用の Traefik
# （TCP entryPoint）と NATS 2台（a: PROXY protocol 有効 / b: 無効）を入れる。冪等。
# 後始末: kubectl delete ns spike16 && kubectl delete clusterrole,clusterrolebinding spike16-traefik
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
NS=spike16
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

kubectl get ns $NS >/dev/null 2>&1 || kubectl create ns $NS

# 自己署名CA + *.pubsub.spike.test のサーバー証明書
openssl req -x509 -newkey rsa:2048 -nodes -days 3 -subj "/CN=spike16-ca" \
  -keyout "$TMP/ca.key" -out "$TMP/ca.crt" 2>/dev/null
openssl req -newkey rsa:2048 -nodes -subj "/CN=pubsub.spike.test" \
  -keyout "$TMP/tls.key" -out "$TMP/tls.csr" 2>/dev/null
printf 'subjectAltName=DNS:*.pubsub.spike.test\n' >"$TMP/ext"
openssl x509 -req -in "$TMP/tls.csr" -CA "$TMP/ca.crt" -CAkey "$TMP/ca.key" -CAcreateserial \
  -days 3 -extfile "$TMP/ext" -out "$TMP/tls.crt" 2>/dev/null
kubectl -n $NS create secret generic nats-tls --from-file=tls.crt="$TMP/tls.crt" \
  --from-file=tls.key="$TMP/tls.key" --from-file=ca.crt="$TMP/ca.crt" \
  --dry-run=client -o yaml | kubectl apply -f -

kubectl apply -f "$HERE/manifests.yaml"
kubectl -n $NS rollout status deploy/traefik deploy/nats-a deploy/nats-b --timeout=180s
