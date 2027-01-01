#!/bin/sh
# Installs what a k3s server of ours needs on a Debian or Ubuntu machine: the sysctl settings, gVisor
# and k3s itself. The files k3s reads (config, containerd template, manifests) are written before
# this runs. Used by cloud-init (deploy/infra/vultr) and by `minerva-operator clusters create`.
# K3S_VERSION and GVISOR_RELEASE come from the environment; K3S_EXEC is "server" unless set.
set -eu
: "${K3S_VERSION:?set K3S_VERSION}"
: "${GVISOR_RELEASE:?set GVISOR_RELEASE}"

sysctl --system

export DEBIAN_FRONTEND=noninteractive
# The image's own apt may run at first boot and hold the lists lock, which
# DPkg::Lock::Timeout does not wait for.
i=0
until apt-get -o DPkg::Lock::Timeout=300 update; do
  i=$((i + 1))
  [ "$i" -lt 60 ] || { echo "apt-get update still fails after 5 minutes" >&2; exit 1; }
  sleep 5
done
apt-get -o DPkg::Lock::Timeout=300 install -y ca-certificates curl bzip2

# gVisor: the release tarball for this node's architecture, verified against its sha512, as
# in deploy/dev/cluster/up.sh.
tmp=$(mktemp -d)
base=https://storage.googleapis.com/gvisor/releases/release/${GVISOR_RELEASE}/$(uname -m)
curl -fsSL -o "$tmp/gvisor.tar.bz2" "$base/gvisor.tar.bz2"
curl -fsSL -o "$tmp/gvisor.tar.bz2.sha512" "$base/gvisor.tar.bz2.sha512"
(cd "$tmp" && sha512sum -c gvisor.tar.bz2.sha512)
mkdir "$tmp/out"
tar -xjf "$tmp/gvisor.tar.bz2" -C "$tmp/out"
cp -a "$tmp/out/." /usr/local/bin/
chmod 0755 /usr/local/bin/runsc /usr/local/bin/containerd-shim-runsc-v1
if [ -d /usr/local/bin/gvisor-bin ]; then chmod -R 0755 /usr/local/bin/gvisor-bin; fi
rm -rf "$tmp"

# Cilium reaches the apiserver at this node's own address. The loopback address works only on the server
# itself: a node added later (an agent, for instance one the Cluster Autoscaler adds) has no
# apiserver there, and its Cilium pod never becomes ready. The address is the server's primary
# one, which agents and the server itself both reach without going through a public address. It is
# written here, not in 01-cilium.yaml, because the address is known only on the node and
# `clusters create` compares the files it wrote with what is on the node.
# A cluster of several servers brings its own setting (pkg/k3snode, Servers) and skips this.
if [ ! -e /var/lib/rancher/k3s/server/manifests/03-cilium-all-servers.yaml ]; then
node_ip=$(ip -4 route get 1.1.1.1 | sed -n 's/.* src \([0-9.]*\).*/\1/p' | head -n 1)
: "${node_ip:?no primary IPv4 address for the node}"
cat > /var/lib/rancher/k3s/server/manifests/03-cilium-apiserver.yaml <<EOF_CILIUM
apiVersion: helm.cattle.io/v1
kind: HelmChartConfig
metadata:
  name: cilium
  namespace: kube-system
spec:
  valuesContent: |-
    k8sServiceHost: ${node_ip}
    k8sServicePort: 6443
EOF_CILIUM
fi

# k3s: the installer of the pinned release, verified before it runs as root. The hash is of
# v1.37.0+k3s1's install.sh; a release whose installer differs needs K3S_INSTALL_SHA256.
tmp=$(mktemp -d)
ref=$(printf %s "$K3S_VERSION" | sed 's/+/%2B/')
curl -fsSL -o "$tmp/install.sh" "https://raw.githubusercontent.com/k3s-io/k3s/$ref/install.sh"
echo "${K3S_INSTALL_SHA256:-ed01f89fd977bf20ac1516bbebf8370bf3ddbaa55dac8aba610956a4c78cc00b}  $tmp/install.sh" | sha256sum -c
INSTALL_K3S_VERSION="$K3S_VERSION" INSTALL_K3S_EXEC="${K3S_EXEC:-server}" sh "$tmp/install.sh"
rm -rf "$tmp"
