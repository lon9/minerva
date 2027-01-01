#!/usr/bin/env bash
# アプリケーション実行基盤 実機スパイク項目12(b): ADR-0081のNetworkPolicy下のPodから、
# 外部の公開レジストリと自レジストリ(クラスタ内)のタグ→ダイジェスト解決ができるか。
# 事前に scripts/spike/setup-cluster.sh のクラスタと、Namespace spike-build の registry:2 が要る。
set -euo pipefail
NS=${NS:-spike12}
RUNTIME_CLASS=${RUNTIME_CLASS:-gvisor}
OWN_REG=${OWN_REG:-registry.spike-build.svc:5000}
OWN_REPO=${OWN_REPO:-spike/bp-bp-pty}

kubectl create ns "$NS" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl apply -n "$NS" -f - >/dev/null <<YAML
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: default-deny}
spec: {podSelector: {}, policyTypes: [Ingress, Egress]}
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: allow-egress-dns}
spec:
  podSelector: {}
  policyTypes: [Egress]
  egress:
  - to:
    - namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: kube-system}}
      podSelector: {matchLabels: {k8s-app: kube-dns}}
    ports: [{protocol: UDP, port: 53}, {protocol: TCP, port: 53}]
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: allow-egress-internet}
spec:
  podSelector: {}
  policyTypes: [Egress]
  egress:
  - to:
    - ipBlock:
        cidr: 0.0.0.0/0
        except: [10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16, 100.64.0.0/10]
YAML

resolve_script='
head_digest() { # url accept [token]
  curl -sS -m 15 -o /dev/null -D - ${3:+-H "Authorization: Bearer $3"} -H "Accept: $2" "$1" 2>&1 | tr -d "\r" | awk -F": " "tolower(\$1)==\"docker-content-digest\"{print \$2} /^HTTP/{s=\$2} END{if(!d)print \"status=\" s}" | head -1
}
ACC="application/vnd.oci.image.index.v1+json,application/vnd.docker.distribution.manifest.list.v2+json,application/vnd.oci.image.manifest.v1+json,application/vnd.docker.distribution.manifest.v2+json"
tok=$(curl -sS -m 15 "https://ghcr.io/token?scope=repository:stefanprodan/podinfo:pull" | sed "s/.*\"token\":\"\([^\"]*\)\".*/\1/")
echo "ghcr.io      : $(head_digest https://ghcr.io/v2/stefanprodan/podinfo/manifests/6.7.1 "$ACC" "$tok")"
tok=$(curl -sS -m 15 "https://auth.docker.io/token?service=registry.docker.io&scope=repository:library/busybox:pull" | sed "s/.*\"token\":\"\([^\"]*\)\".*/\1/")
echo "docker.io    : $(head_digest https://registry-1.docker.io/v2/library/busybox/manifests/1.36 "$ACC" "$tok")"
echo "quay.io(reach): $(curl -sS -m 15 -o /dev/null -w "%{http_code}" https://quay.io/v2/ 2>&1)"
echo "own-registry : $(head_digest http://'"$OWN_REG"'/v2/'"$OWN_REPO"'/manifests/1 "$ACC" 2>&1 | head -1)"
'
run() { # label
  kubectl -n "$NS" delete pod resolver --ignore-not-found --now >/dev/null
  kubectl -n "$NS" run resolver --restart=Never --image=curlimages/curl:8.10.1 \
    --overrides="{\"spec\":{\"runtimeClassName\":\"$RUNTIME_CLASS\",\"securityContext\":{\"runAsNonRoot\":true,\"runAsUser\":100,\"seccompProfile\":{\"type\":\"RuntimeDefault\"}}}}" \
    --command -- sh -c "$resolve_script" >/dev/null
  kubectl -n "$NS" wait --for=jsonpath='{.status.phase}'=Succeeded pod/resolver --timeout=120s >/dev/null 2>&1 || true
  echo "== $1"; kubectl -n "$NS" logs resolver
}
sleep 5
run "自レジストリ許可なし(ADR-0081の既定ポリシーのみ)"
kubectl apply -n "$NS" -f - >/dev/null <<YAML
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: allow-egress-own-registry}
spec:
  podSelector: {}
  policyTypes: [Egress]
  egress:
  - to:
    - namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: spike-build}}
      podSelector: {matchLabels: {app: registry}}
    ports: [{protocol: TCP, port: 5000}]
YAML
sleep 8
run "自レジストリ許可あり(allow-egress-own-registryを追加)"
