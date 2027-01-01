#!/usr/bin/env bash
# Create (or converge) the dev cluster: kind + Cilium (no kube-proxy) + runsc
# (RuntimeClass gvisor) + the production admission policies + cert-manager +
# SeaweedFS: the cluster base only. Everything with a chart (Traefik, CRDs, Prometheus, Flagger, zot,
# the services) is a release of stack.sh. ADR-0089: no code-level sandbox switch, the
# cluster is made to meet the production requirements instead.
#
# Uses a dedicated kubeconfig and never touches the default one, whose current
# context may point at a real cluster.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../../.." && pwd)
HERE=$ROOT/deploy/dev/cluster
# shellcheck source=versions.env
source "$HERE/versions.env"

DEFAULT_CLUSTER=minerva-dev
CLUSTER=${DEV_CLUSTER_NAME:-$DEFAULT_CLUSTER}
# platform (default): the Platform and the "default" workload cluster in one (ADR-0097's minimal
# setup). workload: a workload-only cluster (no SeaweedFS, no .env rewrite) for the multi-cluster
# stack; it is registered with Project Service by stack.sh workload.
ROLE=${DEV_CLUSTER_ROLE:-platform}
STATE_DIR=${DEV_CLUSTER_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/minerva/dev-cluster}
# The default cluster keeps the historical kubeconfig path; every other cluster gets its own.
if [ "$CLUSTER" = "$DEFAULT_CLUSTER" ]; then kubeconfig_name=kubeconfig; else kubeconfig_name=kubeconfig-$CLUSTER; fi
export KUBECONFIG=${DEV_CLUSTER_KUBECONFIG:-$STATE_DIR/$kubeconfig_name}
NODES=("$CLUSTER-control-plane" "$CLUSTER-worker")
mkdir -p "$STATE_DIR"

for tool in kind kubectl helm docker curl sha512sum; do
  command -v "$tool" >/dev/null || { echo "missing required tool: $tool" >&2; exit 1; }
done

if kind get clusters 2>/dev/null | grep -qx "$CLUSTER"; then
  echo "cluster $CLUSTER already exists, converging the components on it"
  kind export kubeconfig --name "$CLUSTER" --kubeconfig "$KUBECONFIG"
else
  # kind gives every cluster the same service-account-issuer, so two clusters' tokens would be
  # indistinguishable and (issuer, subject) Bindings would collide (ADR-0097). The default
  # cluster keeps kind's value (stack-values/project-admin.yaml registers it); others get their own.
  # kube-controller-manager and kube-scheduler renew their leader lease with a 5 s request timeout by
  # default. On a loaded WSL2 host (two kind clusters, vitest, go builds) etcd reads take 250 ms+, the
  # renewal fails, and both exit and CrashLoop (hundreds of restarts), so Deployments stop progressing.
  # Give them a generous lease; the cost is only a slower failover, which a single-control-plane dev
  # cluster never uses. Existing clusters get the same flags by editing /etc/kubernetes/manifests.
  leader_patch="  - |
    kind: ClusterConfiguration
    controllerManager:
      extraArgs:
        leader-elect-lease-duration: 60s
        leader-elect-renew-deadline: 40s
        leader-elect-retry-period: 10s
    scheduler:
      extraArgs:
        leader-elect-lease-duration: 60s
        leader-elect-renew-deadline: 40s
        leader-elect-retry-period: 10s"
  api_patch=
  # The default cluster also keeps kind's Pod/Service CIDRs (stack-values/orchestrator.yaml denies
  # them). Another cluster on the same docker network must not reuse them: identical CIDRs are the
  # suspected cause of the Platform's Cilium once mislearning a wl2 Pod's tunnel endpoint (unconfirmed).
  # clusters/<id>/orchestrator.yaml lists the same CIDRs in egressDenyCIDRs; override both together.
  net_subnets=
  if [ "$CLUSTER" != "$DEFAULT_CLUSTER" ]; then
    net_subnets="
  podSubnet: ${DEV_POD_SUBNET:-10.245.0.0/16}
  serviceSubnet: ${DEV_SERVICE_SUBNET:-10.97.0.0/16}"
    api_patch="
  - |
    kind: ClusterConfiguration
    apiServer:
      extraArgs:
        service-account-issuer: https://kubernetes.default.svc.$CLUSTER"
  fi
  issuer_patch="kubeadmConfigPatches:
$leader_patch$api_patch"
  cat >"$STATE_DIR/kind-$CLUSTER.yaml" <<YAML
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
networking:
  disableDefaultCNI: true
  kubeProxyMode: none$net_subnets
$issuer_patch
nodes:
  - role: control-plane
    image: $KIND_NODE_IMAGE
  - role: worker
    image: $KIND_NODE_IMAGE
YAML
  kind create cluster --name "$CLUSTER" --config "$STATE_DIR/kind-$CLUSTER.yaml" \
    --kubeconfig "$KUBECONFIG" --wait 0s
fi
chmod 600 "$KUBECONFIG"

# socketLB.hostNamespaceOnly=true is required: with the default (Full) a gVisor
# Pod cannot reach a ClusterIP (gVisor's own netstack bypasses the socket hooks
# in the Pod netns). Pod IPs work either way.
helm repo add cilium https://helm.cilium.io >/dev/null 2>&1 || true
helm repo update cilium >/dev/null
helm upgrade --install cilium cilium/cilium --version "$CILIUM_VERSION" \
  --namespace kube-system \
  --set kubeProxyReplacement=true \
  --set socketLB.hostNamespaceOnly=true \
  --set k8sServiceHost="$CLUSTER-control-plane" --set k8sServicePort=6443 \
  --set operator.replicas=1 --set ipam.mode=kubernetes \
  --set encryption.enabled=true --set encryption.type=wireguard \
  --set extraConfig.leader-election-lease-duration=60s \
  --set extraConfig.leader-election-renew-deadline=40s \
  --set extraConfig.leader-election-retry-period=10s

# runsc: a tarball (with gvisor-bin/) verified against its sha512, pinned to a release.
GV_DIR=$STATE_DIR/gvisor-$GVISOR_RELEASE
if [ ! -x "$GV_DIR/runsc" ]; then
  base=https://storage.googleapis.com/gvisor/releases/release/$GVISOR_RELEASE/$(uname -m)
  tmp=$(mktemp -d)
  curl -fsSL -o "$tmp/gvisor.tar.bz2" "$base/gvisor.tar.bz2"
  curl -fsSL -o "$tmp/gvisor.tar.bz2.sha512" "$base/gvisor.tar.bz2.sha512"
  (cd "$tmp" && sha512sum -c gvisor.tar.bz2.sha512)
  mkdir -p "$GV_DIR"
  tar -xjf "$tmp/gvisor.tar.bz2" -C "$GV_DIR"
  rm -rf "$tmp"
fi

# kind nodes use containerd config version 2: the CRI plugin key is io.containerd.grpc.v1.cri
RUNSC_HANDLER='
[plugins."io.containerd.grpc.v1.cri".containerd.runtimes.runsc]
  runtime_type = "io.containerd.runsc.v1"'
for n in "${NODES[@]}"; do
  docker cp "$GV_DIR/." "$n:/usr/local/bin/"
  docker exec "$n" sh -c 'chmod +x /usr/local/bin/runsc /usr/local/bin/containerd-shim-runsc-v1 /usr/local/bin/gvisor-bin/*'
  if ! docker exec "$n" sh -c 'grep -q runsc /etc/containerd/config.toml'; then
    docker exec "$n" sh -c "printf '%s\n' '$RUNSC_HANDLER' >> /etc/containerd/config.toml"
    docker exec "$n" systemctl restart containerd
  fi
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

# The admission policies and the Cilium-only policy ship in the workload-rbac chart (OPS-05), so a
# cluster gets them from the same release as the controllers' RBAC. `stack.sh workload` installs it;
# the orchestrator refuses to ready an Environment until the policies are there (IMP-13).

# Home of the GitHubInstallation links and webhook secrets; application-admin fails with
# "namespaces paas-system not found" without it.
kubectl get namespace paas-system >/dev/null 2>&1 || kubectl create namespace paas-system

# Home of storage-admin/storage-controller (SeaweedFS stays in paas-storage); the workload-rbac
# chart's RoleBindings for them fail with "namespaces storage not found" without it.
kubectl get namespace storage >/dev/null 2>&1 || kubectl create namespace storage

# Homes of the application-, build-, config- and release-admin/controller processes; the same
# chart's RoleBindings for them fail with "namespaces application not found" (and so does
# `make test-dev-cluster`, which applies the chart) when only `make dev-cluster-up` has run.
for ns in application build config release; do
  kubectl get namespace "$ns" >/dev/null 2>&1 || kubectl create namespace "$ns"
done

# kubelet pulls from registries on plain HTTP (zot's ClusterIP, a release of stack.sh): containerd
# defaults to HTTPS and kind has no registry config_path by default, so enable it on every node.
# stack.sh writes the per-registry hosts.toml once the Service exists.
for n in "${NODES[@]}"; do
  if ! docker exec "$n" grep -q 'config_path' /etc/containerd/config.toml; then
    docker exec "$n" sh -c "printf '%s\n' '[plugins.\"io.containerd.grpc.v1.cri\".registry]' '  config_path = \"/etc/containerd/certs.d\"' >> /etc/containerd/config.toml"
    docker exec "$n" systemctl restart containerd
  fi
done

# cert-manager issues the tenant wildcard certificate (ADR-0080). The dev
# cluster signs it with a self-signed issuer instead of ACME DNS-01; the
# Certificate itself is the production manifest, so its shape is exercised.
helm repo add jetstack https://charts.jetstack.io >/dev/null 2>&1 || true
helm repo update jetstack >/dev/null
helm upgrade --install cert-manager jetstack/cert-manager --version "$CERT_MANAGER_VERSION" \
  --namespace cert-manager --create-namespace \
  -f "$ROOT/deploy/cluster/cert-manager/values.yaml" \
  --wait --timeout 180s

# The paas.dev CRDs, Traefik (with the tenant wildcard certificate), Prometheus and Flagger are
# releases of stack.sh (deploy/helm), so dev installs the same charts production does. `infra`
# installs just those, which is all the host-run stack (make dev) needs; `stack.sh up` adds the
# services on top and finds them already there.
DEV_CLUSTER_KUBECONFIG="$KUBECONFIG" "$HERE/stack.sh" infra

# The Storage Service's SeaweedFS backend (ADR-0061), plus the STORAGE_* settings
# for storage-admin/storage-controller in .env.
# A workload-only cluster (DEV_CLUSTER_ROLE=workload) has neither: the Platform's storage.sh and
# workload-identity.sh configure the Platform cluster.
if [ "$ROLE" != workload ]; then
  "$HERE/storage.sh"

  # Registers this cluster for Workload Identity (PROJECT_ADMIN_CLUSTERS_FILE in .env).
  "$HERE/workload-identity.sh"
fi

cat <<EOF

dev cluster ready.
  export KUBECONFIG=$KUBECONFIG
  next: make dev-stack-up (the control plane, zot and the rest of the Helm releases)
EOF
