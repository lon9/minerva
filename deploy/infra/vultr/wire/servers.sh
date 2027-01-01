#!/usr/bin/env bash
# The k3s servers of the combined layout: one cluster of three nodes, every one a server with embedded
# etcd, that runs the Platform and the workloads. Sourced by wire.sh.
#
# The outputs file (MINERVA_MC_OUTPUTS) says `layout: combined` and lists the servers, each with a name,
# an SSH target (`ssh`, whose user has sudo) and the address the others reach (`private_ip`):
#   {"platform_domain": {"value": "example.com"}, "layout": {"value": "combined"},
#    "workload_cluster_ids": {"value": []},
#    "servers": {"value": [{"name": "n1", "ssh": "ubuntu@203.0.113.1", "private_ip": "10.0.0.1",
#                           "public_ip": "203.0.113.1"}, ...]},
#    "load_balancers": {"value": {"management": ["198.51.100.10/32"], "tenant": ["198.51.100.20/32"]}},
#    "nodes": {"value": {"platform": {"role": "platform", "arch": "amd64", "ip": "203.0.113.1"}}}}
# load_balancers are the addresses they connect to the nodes from; `public_ip` is left out where a node
# has none.
# shellcheck shell=bash
# shellcheck disable=SC2153 # STATE, PD, OUT and REPO come from wire.sh

server_names() { jq -er '.servers.value[].name' <<<"$OUT"; }
server_ip() { jq -er --arg name "$1" '.servers.value[] | select(.name == $name) | .private_ip' <<<"$OUT"; }

# What a node says of itself: running (with etcd), absent (nothing to lose; server/db may be an empty
# mount of a faster disk), or what needs a person.
SERVER_STATE_SCRIPT=': minerva-k3s-state
if systemctl is-active -q k3s; then
  if [ -d /var/lib/rancher/k3s/server/db/etcd ]; then echo running; else echo "running without etcd"; fi
elif [ -e /var/lib/rancher/k3s/server/db/etcd/member ] || [ -e /var/lib/rancher/k3s/server/db/state.db ]; then echo stopped
else echo absent; fi'
server_state() { ssh_node "$1" "sudo sh -c '$SERVER_STATE_SCRIPT'" </dev/null; }

# send_server NAME JOIN_IP TOKEN_FILE: its files. The archive is made first, so that a
# refused parameter does not leave half of it on the node.
send_server() {
  local name=$1 join=$2 token=$3 ips files=$SERVERS_TMP/files.tar
  ips=$(server_names | while read -r n; do server_ip "$n"; done | paste -sd, -)
  "$SERVERFILES" -name "$name" -api-host "api-platform.$PD" -ip "$(server_ip "$name")" -servers "$ips" -join "$join" <"$token" >"$files" ||
    die "$name: cannot make its files"
  ssh_node "$name" "sudo sh -c 'umask 077; tar -x -C / -f -'" <"$files" || die "$name: cannot write its files"
}

# cluster_token NAME FILE: the token of the cluster NAME is in.
cluster_token() {
  (umask 077; ssh_node "$1" "sudo cat /var/lib/rancher/k3s/server/token" </dev/null >"$2") && [ -s "$2" ] ||
    die "$1: cannot read the cluster's token"
}

# Longhorn attaches its volumes over iSCSI on every node. multipathd would take them, and is left to
# whoever runs it: the nodes may need it for their own disks.
LONGHORN_NODE_SCRIPT=': minerva-longhorn-node
export DEBIAN_FRONTEND=noninteractive
command -v iscsiadm >/dev/null || { apt-get -o DPkg::Lock::Timeout=300 update && apt-get -o DPkg::Lock::Timeout=300 install -y open-iscsi; }
echo iscsi_tcp >/etc/modules-load.d/minerva-longhorn.conf
modprobe iscsi_tcp && systemctl enable --now iscsid
if systemctl is-active -q multipathd; then echo "multipathd runs: disable it, or keep it off the Longhorn volumes (docs/guides/production-install.md, 4.1)" >&2; fi'

# Ready means this server's own apiserver and etcd, and its node with Cilium running.
wait_server() {
  local name=$1
  for _ in $(seq 1 "${MINERVA_MC_NODE_WAIT_TRIES:-60}"); do
    if ssh_node "$name" "sudo k3s kubectl get --raw /readyz >/dev/null && sudo k3s kubectl wait --for=condition=Ready node/$name --timeout=5s" \
      </dev/null >/dev/null 2>&1; then return 0; fi
    sleep "${MINERVA_MC_NODE_WAIT_DELAY:-3}"
  done
  die "$name did not become Ready (on the node: journalctl -u k3s; k3s kubectl get pods -n kube-system)"
}

# The first server of a lost cluster takes the snapshot before k3s ever runs, so no empty cluster comes
# up, not even when the restore fails and the node reboots. k3s reads the token from its config for
# everything but this, where it must be given.
RESTORE_SCRIPT=': minerva-etcd-restore
set -e
trap "rm -f /root/minerva-snapshot.db" EXIT
K3S_TOKEN=$(cat /etc/rancher/k3s/cluster-token) k3s server --cluster-reset --cluster-reset-restore-path=/root/minerva-snapshot.db
systemctl enable --now k3s'

# check_snapshot FILE: what can be known before a node is changed.
check_snapshot() {
  [ -s "$1" ] || die "$1: no snapshot there"
  [ "$(head -c 6 "$1" | tr -d '\0')" != RCLONE ] || die "$1 is still encrypted: decrypt it first (docs/guides/runbook/application-execution.md)"
  grep -q '^K10.*::server:' "$STATE/server-token" 2>/dev/null ||
    die "$STATE/server-token must hold the lost cluster's whole token (K10...::server:...): the snapshot is useless without it"
}

# restore_server NAME SNAPSHOT: the installed but never started server NAME becomes the lost cluster.
restore_server() {
  ssh_node "$1" "sudo sh -c 'umask 077; cat >/root/minerva-snapshot.db'" <"$2" || die "$1: cannot write the snapshot"
  ssh_node "$1" "sudo sh -c '$RESTORE_SCRIPT'" </dev/null >&2 ||
    die "$1: the restore failed. Before trying again, run k3s-uninstall.sh on $1 (this is a new machine: it holds nothing yet)"
  wait_server "$1"
  # The snapshot remembers machines that are gone, some as Ready, and their passwords: a new machine
  # of the same name would be turned away.
  ssh_node "$1" "sudo k3s kubectl delete nodes --field-selector metadata.name!=$1" </dev/null >&2 ||
    die "$1: cannot remove the lost nodes"
}

step_install_servers() {
  local name state running='' versions names snapshot=''
  [ "$LAYOUT" = combined ] || die "install-servers is for the combined layout"
  case $#:${1:-} in
    0:) ;;
    2:--from-snapshot) snapshot=$2; check_snapshot "$snapshot" ;;
    *) die "install-servers takes nothing, or --from-snapshot FILE" ;;
  esac
  names=$(server_names) || die "the outputs list no servers"
  # Every node is judged before any is changed: an unreachable one may be the running cluster, which a
  # new one would then stand beside.
  for name in $names; do
    state=$(server_state "$name") || die "$name does not answer: nothing was changed"
    case $state in
      running) running=${running:-$name} ;;
      absent) ;;
      stopped) die "$name has a k3s database but k3s does not run: start it, or restore the cluster. Nothing was changed" ;;
      *) die "$name: $state: install-servers did not set this up. Nothing was changed" ;;
    esac
  done
  [ -z "$snapshot" ] || [ -z "$running" ] ||
    die "$running runs: --from-snapshot is for a cluster lost whole, on new machines. Nothing was changed"
  make_tmp
  SERVERS_TMP=$MKTMP SERVERFILES=$MKTMP/serverfiles
  (cd "$REPO" && go build -o "$SERVERFILES" ./deploy/infra/vultr/wire/serverfiles) || die "cannot build serverfiles"
  versions="K3S_VERSION='$(k3snode_version K3sVersion)' GVISOR_RELEASE='$(k3snode_version GVisorRelease)'"
  for name in $names; do
    if [ "$(server_state "$name")" = running ]; then
      log "$name runs already, left as it is"
      continue
    fi
    if [ -z "$running" ]; then
      log "$name: starting the cluster${snapshot:+ from $snapshot}"
      [ -s "$STATE/server-token" ] || (umask 077; od -An -N32 -tx1 /dev/urandom | tr -d ' \n' >"$STATE/server-token")
      send_server "$name" '' "$STATE/server-token"
    else
      log "$name: joining $running"
      # As the cluster writes it: this form names its CA, so the node verifies whom it joins.
      cluster_token "$running" "$SERVERS_TMP/token"
      send_server "$name" "$(server_ip "$running")" "$SERVERS_TMP/token"
    fi
    # Before k3s: a server that runs is left alone, so a failure here must leave it absent.
    ssh_node "$name" "sudo sh -c '$LONGHORN_NODE_SCRIPT'" </dev/null >&2 || die "$name: cannot prepare it for Longhorn (iscsid)"
    ssh_node "$name" "sudo env ${snapshot:+INSTALL_K3S_SKIP_ENABLE=true }$versions /usr/local/sbin/minerva-k3s-install" </dev/null >&2 || die "$name: the installation failed"
    if [ -n "$snapshot" ]; then restore_server "$name" "$snapshot"; snapshot=''; fi
    wait_server "$name"
    running=${running:-$name}
  done
  # k3s runs one CoreDNS and its manifest names no replica count, so this stays. Its Pods spread over
  # the nodes: with one, losing its node stopped name resolution until the Pod was evicted.
  ssh_node "$running" "sudo k3s kubectl -n kube-system scale deployment/coredns --replicas=2" </dev/null >/dev/null ||
    die "cannot scale CoreDNS"
  cluster_token "$running" "$SERVERS_TMP/token"
  (umask 077; cat "$SERVERS_TMP/token" >"$STATE/server-token")
  log "every server is Ready. Put $STATE/server-token in the vault: an etcd snapshot is useless without it"
}

k3snode_version() { sed -nE "s/^\t$1 += \"(.*)\"$/\1/p" "$REPO/pkg/k3snode/k3snode.go"; }
