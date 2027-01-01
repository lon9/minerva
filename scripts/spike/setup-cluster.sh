#!/usr/bin/env bash
# アプリケーション実行基盤 実機スパイク項目1: kind + Cilium(kube-proxyなし) + runsc(RuntimeClass gvisor)
# 手順と結果は docs/spikes/application-execution-spike-plan.md を参照。
# 既存のkubeconfigを触らないよう、専用のKUBECONFIGを使う。
set -euo pipefail

CLUSTER=${CLUSTER:-minerva-spike}
WORKDIR=${WORKDIR:-$(mktemp -d)}
export KUBECONFIG=${KUBECONFIG:-$WORKDIR/kubeconfig-spike}
NODES=("$CLUSTER-control-plane" "$CLUSTER-worker")

cat >"$WORKDIR/kind.yaml" <<YAML
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
networking:
  disableDefaultCNI: true
  kubeProxyMode: none
nodes:
  - role: control-plane
  - role: worker
YAML
kind create cluster --name "$CLUSTER" --config "$WORKDIR/kind.yaml" --wait 0s

helm repo add cilium https://helm.cilium.io >/dev/null 2>&1 || true
helm repo update cilium >/dev/null
# socketLB.hostNamespaceOnly=true が必須: 既定(Full)だとgVisor Podから ClusterIP(Service/DNS)に到達できない
# (gVisorは独自netstackでPodのnetns内のソケットフックが効かず、tc側のLBも掛からない。Pod IP直接は通る)
helm install cilium cilium/cilium --namespace kube-system \
  --set kubeProxyReplacement=true \
  --set socketLB.hostNamespaceOnly=true \
  --set k8sServiceHost="$CLUSTER-control-plane" --set k8sServicePort=6443 \
  --set operator.replicas=1 --set ipam.mode=kubernetes

# gVisorは単体バイナリ配布が廃止され、gvisor-bin/を伴うtarball配布になっている(sha512検証あり)
BASE=https://storage.googleapis.com/gvisor/releases/release/latest/$(uname -m)
curl -fsSL -o "$WORKDIR/gvisor.tar.bz2" "$BASE/gvisor.tar.bz2"
curl -fsSL -o "$WORKDIR/gvisor.tar.bz2.sha512" "$BASE/gvisor.tar.bz2.sha512"
(cd "$WORKDIR" && sha512sum -c gvisor.tar.bz2.sha512)
mkdir -p "$WORKDIR/gv" && tar -xjf "$WORKDIR/gvisor.tar.bz2" -C "$WORKDIR/gv"

# kindノードのcontainerd設定はversion=2なので、プラグインキーはio.containerd.grpc.v1.cri
RUNSC_HANDLER='
[plugins."io.containerd.grpc.v1.cri".containerd.runtimes.runsc]
  runtime_type = "io.containerd.runsc.v1"'
for n in "${NODES[@]}"; do
  docker cp "$WORKDIR/gv/." "$n:/usr/local/bin/"
  docker exec "$n" sh -c 'chmod +x /usr/local/bin/runsc /usr/local/bin/containerd-shim-runsc-v1 /usr/local/bin/gvisor-bin/*'
  docker exec "$n" sh -c 'grep -q runsc /etc/containerd/config.toml' ||
    docker exec "$n" sh -c "printf '%s\n' '$RUNSC_HANDLER' >> /etc/containerd/config.toml"
  docker exec "$n" systemctl restart containerd
done

kubectl wait --for=condition=Ready node --all --timeout=180s
kubectl -n kube-system rollout status ds/cilium --timeout=180s
kubectl apply -f - <<YAML
apiVersion: node.k8s.io/v1
kind: RuntimeClass
metadata:
  name: gvisor
handler: runsc
YAML
echo "KUBECONFIG=$KUBECONFIG"
