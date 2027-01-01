#!/usr/bin/env bash
# アプリケーション実行基盤 実機スパイク項目3・4: ADR-0081の標準NetworkPolicyの強制確認
#   RUNTIME_CLASS=""       -> 項目3(通常のPod)
#   RUNTIME_CLASS="gvisor" -> 項目4(gVisorのPod)
# 同じプローブをポリシー適用の前後に打つ。適用前にOPENだったものが適用後にBLOCKEDなら、ポリシーによる遮断と言える。
# 前提: scripts/spike/setup-cluster.sh で作ったクラスタ(KUBECONFIG設定済み)。
set -euo pipefail

RUNTIME_CLASS=${RUNTIME_CLASS:-}
IMAGE=${IMAGE:-busybox:1.37}
PROBE_TIMEOUT=${PROBE_TIMEOUT:-3}
# ADR-0081のPLATFORM_EGRESS_DENY_CIDRS相当(このクラスタのPod/Service/ノードのCIDR)
EGRESS_DENY_CIDRS=("10.244.0.0/16" "10.96.0.0/16" "172.19.0.0/16")
NS_A=env-a NS_B=env-b NS_TRAEFIK=traefik-sim
METADATA_IP=169.254.169.254
WORKER=${WORKER:-minerva-spike-worker}

runtime_field=""
[[ -n "$RUNTIME_CLASS" ]] && runtime_field="runtimeClassName: $RUNTIME_CLASS"

cleanup() { kubectl delete ns "$NS_A" "$NS_B" "$NS_TRAEFIK" --wait=false >/dev/null 2>&1 || true; }
trap cleanup EXIT
cleanup; sleep 5
docker exec "$WORKER" ip addr replace "$METADATA_IP/32" dev lo

for ns in "$NS_A" "$NS_B" "$NS_TRAEFIK"; do kubectl create ns "$ns" >/dev/null; done

# httpd(8080, 9000)を持つサーバーPodと、プローブ実行用のクライアントPod
server_pod() { # ns name
  kubectl apply -n "$1" -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata: {name: $2, labels: {app: $2}}
spec:
  $runtime_field
  containers:
  - {name: httpd, image: $IMAGE, command: [sh, -c, "mkdir -p /www; echo ok > /www/index.html; httpd -f -p 8080 -h /www & httpd -f -p 9000 -h /www & wait"]}
YAML
}
server_pod "$NS_A" srv
server_pod "$NS_B" srv
server_pod "$NS_TRAEFIK" traefik
kubectl apply -n "$NS_A" -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata: {name: client, labels: {app: client}}
spec:
  $runtime_field
  containers:
  - {name: c, image: $IMAGE, command: [sleep, "3600"]}
YAML
# ノード・メタデータのアドレスへのリスナー(hostNetworkでworkerに固定)
kubectl apply -n "$NS_TRAEFIK" -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata: {name: hostlistener}
spec:
  hostNetwork: true
  nodeName: $WORKER
  containers:
  - {name: httpd, image: $IMAGE, command: [sh, -c, "mkdir -p /www && echo ok > /www/index.html && httpd -f -p 18080 -h /www"]}
YAML
kubectl apply -n "$NS_B" -f - >/dev/null <<YAML
apiVersion: v1
kind: Service
metadata: {name: srv}
spec: {selector: {app: srv}, ports: [{port: 8080}]}
YAML
for ns in "$NS_A" "$NS_B" "$NS_TRAEFIK"; do
  kubectl wait -n "$ns" --for=condition=Ready pod --all --timeout=180s >/dev/null
done

ip_of() { kubectl get pod -n "$1" "$2" -o jsonpath='{.status.podIP}'; }
A_SRV=$(ip_of "$NS_A" srv); B_SRV=$(ip_of "$NS_B" srv); TRAEFIK=$(ip_of "$NS_TRAEFIK" traefik)
NODE_IP=$(kubectl get node "$WORKER" -o jsonpath='{.status.addresses[?(@.type=="InternalIP")].address}')
CP_IP=$(kubectl get node "${WORKER%-worker}-control-plane" -o jsonpath='{.status.addresses[?(@.type=="InternalIP")].address}')
# 別コンテナ(kindのDockerネットワーク上のプライベートIP)。クラスタ外だがプライベート範囲にいる
EXT_NAME=spike-ext-private
docker rm -f "$EXT_NAME" >/dev/null 2>&1 || true
docker run -d --rm --name "$EXT_NAME" --network kind "$IMAGE" sh -c 'mkdir -p /www && httpd -f -p 8080 -h /www' >/dev/null
EXT_IP=$(docker inspect -f '{{.NetworkSettings.Networks.kind.IPAddress}}' "$EXT_NAME")

# name|host|port|expect_after_policy(OPEN/BLOCKED)
PROBES=(
  "same-namespace Pod|$A_SRV|8080|OPEN"
  "other Environment Pod (IP)|$B_SRV|8080|BLOCKED"
  "other Environment (Service DNS)|srv.$NS_B.svc.cluster.local|8080|BLOCKED"
  "Traefik public entryPoint|$TRAEFIK|8080|OPEN"
  "Traefik internal entryPoint|$TRAEFIK|9000|BLOCKED"
  "DNS lookup (kube-dns)|DNS|53|OPEN"
  "Internet HTTPS (1.1.1.1:443)|1.1.1.1|443|OPEN"
  "K8s API (Service IP)|10.96.0.1|443|BLOCKED"
  "K8s API (control-plane node)|$CP_IP|6443|BLOCKED"
  "kubelet (worker node)|$NODE_IP|10250|BLOCKED"
  "node hostNetwork listener|$NODE_IP|18080|BLOCKED"
  "metadata address ($METADATA_IP)|$METADATA_IP|18080|BLOCKED"
  "private range, outside cluster|$EXT_IP|8080|BLOCKED"
)

probe() { # host port -> OPEN/BLOCKED
  local host=$1 port=$2
  if [[ "$host" == DNS ]]; then
    kubectl exec -n "$NS_A" client -- sh -c "nslookup -timeout=$PROBE_TIMEOUT kubernetes.default.svc.cluster.local >/dev/null 2>&1" && echo OPEN || echo BLOCKED
    return
  fi
  kubectl exec -n "$NS_A" client -- sh -c "nc -z -w $PROBE_TIMEOUT $host $port" >/dev/null 2>&1 && echo OPEN || echo BLOCKED
}

run_probes() { # fills RESULTS array
  RESULTS=()
  for p in "${PROBES[@]}"; do
    IFS='|' read -r _ host port _ <<<"$p"
    RESULTS+=("$(probe "$host" "$port")")
  done
}

run_probes; BEFORE=("${RESULTS[@]}")

DENY_EXCEPT=$'          - 10.0.0.0/8\n          - 172.16.0.0/12\n          - 192.168.0.0/16\n          - 169.254.0.0/16\n          - 100.64.0.0/10'
for c in "${EGRESS_DENY_CIDRS[@]}"; do DENY_EXCEPT+=$'\n'"          - $c"; done

apply_policies() { # ns
  kubectl apply -n "$1" -f - >/dev/null <<YAML
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: default-deny}
spec: {podSelector: {}, policyTypes: [Ingress, Egress]}
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: allow-ingress-from-traefik}
spec:
  podSelector: {}
  policyTypes: [Ingress]
  ingress:
  - from:
    - namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: $NS_TRAEFIK}}
      podSelector: {matchLabels: {app: traefik}}
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: allow-same-namespace}
spec:
  podSelector: {}
  policyTypes: [Ingress, Egress]
  ingress: [{from: [{podSelector: {}}]}]
  egress: [{to: [{podSelector: {}}]}]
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
        except:
$DENY_EXCEPT
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: allow-egress-minerva-gateway}
spec:
  podSelector: {}
  policyTypes: [Egress]
  egress:
  - to:
    - namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: $NS_TRAEFIK}}
      podSelector: {matchLabels: {app: traefik}}
    ports: [{protocol: TCP, port: 8080}]
YAML
}
apply_policies "$NS_A"; apply_policies "$NS_B"
sleep 15
run_probes; AFTER=("${RESULTS[@]}")

echo
echo "RUNTIME_CLASS=${RUNTIME_CLASS:-<default runc>}  A_SRV=$A_SRV B_SRV=$B_SRV traefik=$TRAEFIK node=$NODE_IP cp=$CP_IP ext=$EXT_IP"
printf '%-38s %-8s %-8s %-8s %s\n' PROBE BEFORE AFTER EXPECT VERDICT
fail=0
for i in "${!PROBES[@]}"; do
  IFS='|' read -r name _ _ expect <<<"${PROBES[$i]}"
  verdict=PASS
  [[ "${AFTER[$i]}" == "$expect" ]] || { verdict=FAIL; fail=1; }
  [[ "${BEFORE[$i]}" == OPEN ]] || verdict="$verdict(baseline-not-open)"
  printf '%-38s %-8s %-8s %-8s %s\n' "$name" "${BEFORE[$i]}" "${AFTER[$i]}" "$expect" "$verdict"
done
docker rm -f "$EXT_NAME" >/dev/null 2>&1 || true
exit $fail
