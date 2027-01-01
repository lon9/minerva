#!/usr/bin/env bash
# Runs the Phase 5 checks of docs/todo/volume-rwx-implementation-todo.md against the cluster that
# this directory's Tofu creates (Longhorn RWX). One window: `tofu apply`, `./window.sh all`,
# `tofu destroy`. Each phase can also be run alone; results are in $RWX_OUT/<phase>.log.
#
#   ./window.sh kubeconfig   fetch the kubeconfig and wait for every node (cloud-init, Ready)
#   ./window.sh longhorn     install Longhorn (pinned), the StorageClasses lh-rwx-r1/r2/r3, idle cost
#   ./window.sh check        scripts/volume-rwx-check.sh per StorageClass, across nodes and runtimes
#   ./window.sh capacity     one Volume filled to the brim must not touch another
#   ./window.sh usage        disk used on the nodes per replica count
#   ./window.sh workload     clone/--shared/commit/build/test, Volume against an emptyDir baseline
#   ./window.sh bare         a bare repository on the Volume, local working trees (BARE_SRC=<bare repo>)
#   ./window.sh expand       grow a bound RWX PVC and watch the Pod's df
#   ./window.sh resident     memory/CPU of Longhorn with RWX_N attached RWX Volumes
#   ./window.sh failure      share-manager killed under writes, then a replica node powered off
#   ./window.sh all          every phase above in this order (failure last: it breaks the cluster)
#
# Env: RWX_OUT (default tmp/rwx-check), SSH_KEY (default: ssh-agent / default key), LONGHORN_VERSION,
#      RWX_N (default 10), WORKLOAD_SCS (default "lh-rwx-r3"), GO_IMAGE.
set -uo pipefail

here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../../.." && pwd)
OUT=${RWX_OUT:-$repo/tmp/rwx-check}
LONGHORN_VERSION=${LONGHORN_VERSION:-1.13.1}
RWX_N=${RWX_N:-10}
WORKLOAD_SCS=${WORKLOAD_SCS:-lh-rwx-r3}
GO_IMAGE=${GO_IMAGE:-golang:1.27}
BASE_IMAGE=${BASE_IMAGE:-debian:12-slim}
NS=rwx-window
mkdir -p "$OUT"
export KUBECONFIG=$OUT/kubeconfig

ssh_opts=(-o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o ConnectTimeout=10)
[ -n "${SSH_KEY:-}" ] && ssh_opts+=(-i "$SSH_KEY")

log() { printf '%s %s\n' "$(date +%H:%M:%S)" "$*"; }
now_ms() { echo $(($(date +%s%N) / 1000000)); }

nodes_json() {
	[ -s "$OUT/nodes.json" ] || (cd "$here" && tofu output -json nodes) >"$OUT/nodes.json"
	cat "$OUT/nodes.json"
}
node_ip() { nodes_json | jq -r --arg n "$1" '.[$n].ip'; }
node_names() { nodes_json | jq -r 'keys[]'; }
nodes_with_role() { nodes_json | jq -r --arg r "$1" 'to_entries[] | select(.value.role==$r) | .key'; }
on() { # node command...: run on a node over SSH
	local n=$1
	shift
	ssh "${ssh_opts[@]}" "ubuntu@$(node_ip "$n")" "$@"
}
first_client() { nodes_with_role client | head -n 1; }
storage_nodes() { nodes_with_role storage; }
second_storage() { storage_nodes | sed -n 2p; }

apply_ns() { kubectl get ns "$NS" >/dev/null 2>&1 || kubectl create ns "$NS" >/dev/null; }

# A Pod that mounts claim $2 (an emptyDir when empty) at /data, pinned to node $3 (or any), with
# runtime class $4. $7 is extra volumes/mounts for the workload steps (a ConfigMap at /steps).
pod_yaml() { # name claim node runtimeClass [image] [command] [withSteps]
	local name=$1 claim=${2:-} node=${3:-} rc=${4:-} image=${5:-$BASE_IMAGE} cmd=${6:-sleep 86400} steps=${7:-}
	# Lines are built here: a "}" inside ${var:+...} would end the expansion early.
	local vol='emptyDir: {}' nodeLine='' rcLine='' restartLine='' mountLine='' cmLine=''
	[ -n "$claim" ] && vol="persistentVolumeClaim: {claimName: $claim}"
	[ -n "$node" ] && nodeLine="  nodeName: $node"
	[ -n "$rc" ] && rcLine="  runtimeClassName: $rc"
	if [ -n "$steps" ]; then
		restartLine="  restartPolicy: Never"
		mountLine="    - {name: steps, mountPath: /steps}"
		cmLine="  - {name: steps, configMap: {name: workload-steps}}"
	fi
	cat <<YAML
apiVersion: v1
kind: Pod
metadata: {name: $name, namespace: $NS}
spec:
$nodeLine
$rcLine
$restartLine
  terminationGracePeriodSeconds: 0
  containers:
  - name: c
    image: $image
    command: [sh, -c, "$cmd"]
    volumeMounts:
    - {name: v, mountPath: /data}
$mountLine
  volumes:
  - name: v
    $vol
$cmLine
YAML
}
pvc_yaml() { # name sc sizeMi
	cat <<YAML
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: $1, namespace: $NS}
spec:
  accessModes: [ReadWriteMany]
  storageClassName: $2
  resources: {requests: {storage: ${3}Mi}}
YAML
}
wait_ready() { kubectl -n "$NS" wait --for=condition=Ready "pod/$1" --timeout="${2:-300}s" >/dev/null; }

phase_kubeconfig() {
	local server
	server=$(cd "$here" && tofu output -raw server)
	log "waiting for cloud-init on every node"
	for n in $(node_names); do
		until on "$n" 'cloud-init status --wait >/dev/null 2>&1; test "$(cloud-init status | grep -cE "done|error")" = 1'; do
			sleep 10
		done
		log "  $n: cloud-init done"
	done
	on "$server" 'sudo cat /etc/rancher/k3s/k3s.yaml' |
		sed "s#https://127.0.0.1:6443#https://$(node_ip "$server"):6443#" >"$KUBECONFIG"
	chmod 600 "$KUBECONFIG"
	local want
	want=$(node_names | wc -l)
	until [ "$(kubectl get nodes --no-headers 2>/dev/null | grep -c ' Ready')" = "$want" ]; do sleep 5; done
	kubectl get nodes -o wide
	# every node has runsc, so the RuntimeClass must be usable anywhere
	kubectl get runtimeclass gvisor
}

install_scs() {
	for r in 1 2 3; do
		kubectl apply -f - <<YAML
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: lh-rwx-r$r}
provisioner: driver.longhorn.io
allowVolumeExpansion: true
reclaimPolicy: Delete
volumeBindingMode: Immediate
parameters:
  numberOfReplicas: "$r"
  staleReplicaTimeout: "30"
  fsType: ext4
  dataLocality: disabled
  nfsOptions: "vers=4.1,noresvport,softerr,timeo=600,retrans=5,actimeo=0"
YAML
	done
	# Variants of the 3-replica class for the mount-option comparison (phase bare).
	for v in nc8:"vers=4.1,noresvport,softerr,timeo=600,retrans=5,actimeo=0,nconnect=8" def:""; do
		kubectl apply -f - <<YAML
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: lh-rwx-r3-${v%%:*}}
provisioner: driver.longhorn.io
allowVolumeExpansion: true
reclaimPolicy: Delete
volumeBindingMode: Immediate
parameters:
  numberOfReplicas: "3"
  staleReplicaTimeout: "30"
  fsType: ext4
  dataLocality: disabled
$([ -n "${v#*:}" ] && echo "  nfsOptions: \"${v#*:}\"")
YAML
	done
}

snapshot_cost() { # label
	log "== resident cost: $1"
	kubectl top nodes 2>&1 || true
	kubectl top pods -n longhorn-system --sort-by=memory 2>&1 | head -n 25 || true
	for n in $(node_names); do
		echo "-- $n: $(on "$n" "free -m | awk 'NR==2{print \"used=\"\$3\"MiB avail=\"\$7\"MiB\"}'")"
	done
}

phase_longhorn() {
	helm repo add longhorn https://charts.longhorn.io >/dev/null 2>&1 || true
	helm repo update longhorn >/dev/null
	# Replicas only on the labelled (storage) nodes; the client node mounts through the CSI plugin.
	helm upgrade --install longhorn longhorn/longhorn --version "$LONGHORN_VERSION" \
		-n longhorn-system --create-namespace --wait --timeout 15m \
		--set defaultSettings.createDefaultDiskLabeledNodes=true \
		--set persistence.defaultClassReplicaCount=2
	install_scs
	kubectl -n longhorn-system get nodes.longhorn.io -o wide
	log "waiting for the node disks to be schedulable"
	local n
	for n in $(storage_nodes); do
		until kubectl -n longhorn-system get nodes.longhorn.io "$n" -o json |
			jq -e '[.status.diskStatus[]? | .conditions[]? | select(.type=="Schedulable" and .status=="True")] | length > 0' >/dev/null; do
			sleep 5
		done
	done
	sleep 60 # let the idle cost settle
	snapshot_cost "idle, no RWX Volume"
}

phase_check() {
	local client reader r rc
	client=$(first_client)
	reader=$(second_storage)
	for r in 1 2 3; do
		log "== volume-rwx-check lh-rwx-r$r: gVisor writer on $client, runc reader on $reader"
		WRITER_RUNTIME_CLASS=gvisor WRITER_NODE=$client READER_NODE=$reader CHECK_NAMESPACE=rwx-check-r$r \
			"$repo/scripts/volume-rwx-check.sh" "lh-rwx-r$r" 256
		echo "exit=$?"
	done
	log "== volume-rwx-check lh-rwx-r3: runc on both, on two storage nodes"
	rc=$(storage_nodes | sed -n 1p)
	WRITER_NODE=$rc READER_NODE=$reader CHECK_NAMESPACE=rwx-check-runc \
		"$repo/scripts/volume-rwx-check.sh" lh-rwx-r3 256
	echo "exit=$?"
	log "== same node, gVisor against runc (a shared NFS mount)"
	WRITER_RUNTIME_CLASS=gvisor WRITER_NODE=$client READER_NODE=$client CHECK_NAMESPACE=rwx-check-same \
		"$repo/scripts/volume-rwx-check.sh" lh-rwx-r3 256
	echo "exit=$?"
}

phase_capacity() {
	apply_ns
	pvc_yaml full lh-rwx-r2 256 | kubectl apply -f - >/dev/null
	pvc_yaml other lh-rwx-r2 256 | kubectl apply -f - >/dev/null
	pod_yaml full full "" gvisor | kubectl apply -f - >/dev/null
	pod_yaml other other "" "" | kubectl apply -f - >/dev/null
	wait_ready full && wait_ready other
	local k=(kubectl -n "$NS" exec)
	"${k[@]}" other -- sh -c 'dd if=/dev/zero of=/data/keep bs=1M count=64 2>&1 | tail -n 1'
	log "filling 'full' (a 256MiB claim) with 1GiB of writes: the write must fail at the claim's size"
	"${k[@]}" full -- sh -c 'dd if=/dev/zero of=/data/fill bs=1M count=1024 2>&1 | tail -n 2; df -k /data | tail -n 1'
	log "'other' must be untouched and still writable"
	"${k[@]}" other -- sh -c 'ls -l /data/keep && dd if=/dev/zero of=/data/more bs=1M count=32 2>&1 | tail -n 1; df -k /data | tail -n 1'
	log "disk used by the node that hosts nothing else is not 'full' alone: see the usage phase"
	kubectl -n "$NS" delete pod full other pvc/full pvc/other --wait=false >/dev/null
}

used_kib() { # node: KiB used on the filesystem holding /var/lib/longhorn
	on "$1" "df -k --output=used /var/lib/longhorn | tail -n 1" | tr -d ' '
}

phase_usage() {
	apply_ns
	local r total_before total_after n before after
	for r in 1 2 3; do
		before=0
		for n in $(storage_nodes); do before=$((before + $(used_kib "$n"))); done
		pvc_yaml "use-r$r" "lh-rwx-r$r" 1024 | kubectl apply -f - >/dev/null
		pod_yaml "use-r$r" "use-r$r" "" "" | kubectl apply -f - >/dev/null
		wait_ready "use-r$r"
		kubectl -n "$NS" exec "use-r$r" -- sh -c 'dd if=/dev/urandom of=/data/blob bs=1M count=512 conv=fsync 2>&1 | tail -n 1'
		sleep 20
		after=0
		for n in $(storage_nodes); do after=$((after + $(used_kib "$n"))); done
		log "replicas=$r: wrote 512MiB, node disks grew by $(((after - before) / 1024))MiB in total"
		kubectl -n longhorn-system get volumes.longhorn.io -o json | jq -r \
			'.items[] | select((.status.kubernetesStatus.pvcName // "") | startswith("use-r'"$r"'")) | "  longhorn volume \(.metadata.name): actualSize=\(.status.actualSize) replicas=\(.spec.numberOfReplicas)"'
	done
	kubectl -n "$NS" delete pod use-r1 use-r2 use-r3 pvc/use-r1 pvc/use-r2 pvc/use-r3 --wait=false >/dev/null 2>&1 || true
}

run_steps() { # label claim|"" node mode dir
	local label=$1 claim=$2 node=$3 mode=$4 dir=$5 rc=${6-gvisor} name
	name=wl-$label-$mode
	kubectl -n "$NS" create configmap workload-steps --from-file="$here/workload-steps.sh" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
	pod_yaml "$name" "$claim" "$node" "$rc" "$GO_IMAGE" "bash /steps/workload-steps.sh $mode $dir" steps | kubectl apply -f - >/dev/null
	until phase=$(kubectl -n "$NS" get pod "$name" -o jsonpath='{.status.phase}') && [ "$phase" = Succeeded ] || [ "$phase" = Failed ]; do sleep 10; done
	log "-- $label $mode (pod $name, $phase)"
	kubectl -n "$NS" logs "$name" | grep -E '^(STEP|INFO|  \|)'
	kubectl -n "$NS" delete pod "$name" --wait=false >/dev/null
}

phase_workload() {
	apply_ns
	local client storage sc
	client=$(first_client)
	storage=$(second_storage)
	log "== baseline: everything on a local emptyDir of $client"
	run_steps baseline "" "$client" all /data
	for sc in $WORKLOAD_SCS; do
		pvc_yaml "wl-$sc" "$sc" 20480 | kubectl apply -f - >/dev/null
		log "== $sc: the clone on a storage node (runc), the Workspace steps on the client (gVisor)"
		run_steps "$sc" "wl-$sc" "$storage" clone /data/repos ""
		run_steps "$sc" "wl-$sc" "$client" work /data/repos
		kubectl -n "$NS" delete pvc "wl-$sc" --wait=false >/dev/null
	done
}

# A Workspace-like Pod: claim $2 at /data, an emptyDir at /local, optional second claim $6 at /src
# (read-only use), the scripts of this directory at /steps. $1 name, $3 node, $4 runtimeClass, $5 command.
bare_pod() {
	local name=$1 claim=$2 node=$3 rc=$4 cmd=$5 src=${6:-} nodeLine='' rcLine='' srcMount='' srcVol=''
	[ -n "$node" ] && nodeLine="  nodeName: $node"
	[ -n "$rc" ] && rcLine="  runtimeClassName: $rc"
	if [ -n "$src" ]; then
		srcMount="    - {name: src, mountPath: /src}"
		srcVol="  - {name: src, persistentVolumeClaim: {claimName: $src}}"
	fi
	cat <<YAML | kubectl apply -f - >/dev/null
apiVersion: v1
kind: Pod
metadata: {name: $name, namespace: $NS}
spec:
$nodeLine
$rcLine
  restartPolicy: Never
  terminationGracePeriodSeconds: 0
  containers:
  - name: c
    image: $GO_IMAGE
    command: [bash, -c, "git config --global --add safe.directory '*'; $cmd"]
    volumeMounts:
    - {name: v, mountPath: /data}
    - {name: l, mountPath: /local}
    - {name: steps, mountPath: /steps}
$srcMount
  volumes:
  - {name: v, persistentVolumeClaim: {claimName: $claim}}
  - {name: l, emptyDir: {}}
  - {name: steps, configMap: {name: bare-steps}}
$srcVol
YAML
}
pod_done() { # pod: wait for Succeeded or Failed, print the STEP/INFO lines, remove the pod
	local p=$1 phase
	until phase=$(kubectl -n "$NS" get pod "$p" -o jsonpath='{.status.phase}') && [ "$phase" = Succeeded ] || [ "$phase" = Failed ]; do sleep 5; done
	log "-- $p ($phase)"
	kubectl -n "$NS" logs "$p" | grep -E '^(STEP|INFO|W |R |  \|)'
	kubectl -n "$NS" delete pod "$p" --wait=false >/dev/null
}

# BARE_SRC: a bare repository on this workstation (git clone --bare of the repository to measure).
phase_bare() {
	: "${BARE_SRC:?BARE_SRC=<path to a bare repository>}"
	apply_ns
	local client storage s3 i sc
	client=$(first_client)
	storage=$(second_storage)
	s3=$(storage_nodes | sed -n 3p)
	kubectl -n "$NS" create configmap bare-steps --from-file="$here/bare-steps.sh" --from-file="$here/lag-steps.sh" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
	pvc_yaml bare lh-rwx-r3 4096 | kubectl apply -f - >/dev/null
	bare_pod loader bare "$storage" "" "sleep 86400"
	wait_ready loader 300
	log "== loading the bare repository onto the Volume ($(du -sh "$BARE_SRC" | cut -f1))"
	local s
	s=$(now_ms)
	kubectl -n "$NS" cp "$BARE_SRC" loader:/data/minerva.git
	log "load took $(($(now_ms) - s))ms"
	kubectl -n "$NS" exec loader -- git --git-dir=/data/minerva.git log --oneline -n 1
	log "== one Workspace (gVisor on $client): the bare repository on the Volume against a local copy"
	bare_pod ws1 bare "$client" gvisor "bash /steps/bare-steps.sh ws /data /local"
	pod_done ws1
	log "== four Workspaces at once (2 gVisor on $client, 2 runc on $s3) cloning and pushing to the same repository"
	for i in 1 2; do bare_pod "wsg$i" bare "$client" gvisor "bash /steps/bare-steps.sh ws /data /local"; done
	for i in 1 2; do bare_pod "wsr$i" bare "$s3" "" "bash /steps/bare-steps.sh ws /data /local"; done
	for p in wsg1 wsg2 wsr1 wsr2; do pod_done "$p"; done
	log "== fsck and refs after the concurrent pushes"
	kubectl -n "$NS" exec loader -- bash -c 'git config --global --add safe.directory "*"; git --git-dir=/data/minerva.git fsck 2>&1 | tail -3; echo "branches: $(git --git-dir=/data/minerva.git for-each-ref refs/heads | grep -c ws-)"'
	log "== push to visible: a writer on $client (gVisor), a reader on $storage (runc)"
	bare_pod lagr bare "$storage" "" "bash /steps/lag-steps.sh reader /data"
	sleep 5
	bare_pod lagw bare "$client" gvisor "bash /steps/lag-steps.sh writer /data"
	pod_done lagw >"$OUT/lag-w.txt"
	pod_done lagr >"$OUT/lag-r.txt"
	awk 'NR==FNR&&$1=="W"{w[$2]=$3;next} $1=="R"&&($2 in w){printf "lag_ms %.1f\n",($3-w[$2])/1e6}' "$OUT/lag-w.txt" "$OUT/lag-r.txt"
	log "== a full working tree written onto a Volume: mount options (bare source mounted at /src, copied local first)"
	for sc in lh-rwx-r3 lh-rwx-r3-nc8 lh-rwx-r3-def; do
		pvc_yaml "tree-$sc" "$sc" 4096 | kubectl apply -f - >/dev/null
	done
	i=0
	for sc in lh-rwx-r3 lh-rwx-r3-nc8 lh-rwx-r3-def; do
		i=$((i + 1))
		bare_pod "tree$i" "tree-$sc" "$(storage_nodes | sed -n ${i}p)" "" "git clone -q --bare /src/minerva.git /local/base.git && bash /steps/bare-steps.sh tree /local/base.git /data" bare
	done
	for i in 1 2 3; do pod_done "tree$i"; done
}

phase_expand() {
	apply_ns
	local client s e kib
	client=$(first_client)
	pvc_yaml grow lh-rwx-r2 1024 | kubectl apply -f - >/dev/null
	pod_yaml grow-g grow "$client" gvisor | kubectl apply -f - >/dev/null
	pod_yaml grow-r grow "$(second_storage)" "" | kubectl apply -f - >/dev/null
	wait_ready grow-g && wait_ready grow-r
	for p in grow-g grow-r; do echo "before $p: $(kubectl -n "$NS" exec "$p" -- df -k /data | tail -n 1)"; done
	s=$(now_ms)
	kubectl -n "$NS" patch pvc grow -p '{"spec":{"resources":{"requests":{"storage":"2048Mi"}}}}'
	for _ in $(seq 1 60); do
		kib=$(kubectl -n "$NS" exec grow-g -- df -k /data | awk 'NR==2{print $2}')
		[ "$kib" -ge 1900000 ] && break
		sleep 5
	done
	e=$(now_ms)
	log "gVisor pod sees ${kib}KiB after $(((e - s) / 1000))s (want about 2000000)"
	sleep 10
	echo "after grow-r (runc, another node): $(kubectl -n "$NS" exec grow-r -- df -k /data | tail -n 1)"
	kubectl -n "$NS" get pvc grow -o jsonpath='{.status.conditions}{"\n"}{.status.capacity}{"\n"}'
	kubectl -n "$NS" delete pod grow-g grow-r pvc/grow --wait=false >/dev/null
}

phase_resident() {
	apply_ns
	local i
	for i in $(seq 1 "$RWX_N"); do
		pvc_yaml "res$i" lh-rwx-r2 256 | kubectl apply -f - >/dev/null
		pod_yaml "res$i" "res$i" "$(first_client)" "" | kubectl apply -f - >/dev/null
	done
	for i in $(seq 1 "$RWX_N"); do wait_ready "res$i" 600; done
	sleep 90
	snapshot_cost "$RWX_N attached RWX Volumes (2 replicas)"
	kubectl -n longhorn-system get pods -l longhorn.io/component=share-manager -o wide
	for i in $(seq 1 "$RWX_N"); do kubectl -n "$NS" delete pod "res$i" pvc "res$i" --wait=false >/dev/null; done
}

# A writer on the client appends a timestamp every 100ms and logs each failed write; the gaps between
# stamps show how long a write blocked, FAIL lines how many failed outright.
writer_report() { # pod
	kubectl -n "$NS" exec "$1" -- sh -c '
		awk "NR>1{g=(\$1-p)/1000000; if(g>m)m=g} {p=\$1} END{printf \"writes=%d max_gap_ms=%d\\n\", NR, m}" /data/stamps
		echo "failed_writes=$(wc -l < /tmp/fail 2>/dev/null || echo 0)"
		[ -s /tmp/fail ] && { echo "first_fail=$(head -n 1 /tmp/fail)"; echo "last_fail=$(tail -n 1 /tmp/fail)"; }
		echo "last_write=$(tail -n 1 /data/stamps)"; echo "now=$(date +%s%N)"'
	kubectl -n "$NS" get pod "$1" -o jsonpath='restarts={.status.containerStatuses[0].restartCount}{"\n"}'
}

start_writer() { # pod
	kubectl -n "$NS" exec "$1" -- sh -c ': > /tmp/fail; rm -f /data/stamps
		nohup sh -c "while :; do t=\$(date +%s%N); echo \$t >> /data/stamps 2>/dev/null || echo \$t >> /tmp/fail; sleep 0.1; done" >/dev/null 2>&1 &'
}

phase_failure() {
	apply_ns
	local client sm_node victim sm
	client=$(first_client)
	pvc_yaml fail lh-rwx-r3 512 | kubectl apply -f - >/dev/null
	pod_yaml fail-w fail "$client" gvisor | kubectl apply -f - >/dev/null
	wait_ready fail-w
	start_writer fail-w
	sleep 20
	sm=$(kubectl -n longhorn-system get pod -l longhorn.io/component=share-manager -o name | head -n 1)
	sm_node=$(kubectl -n longhorn-system get "$sm" -o jsonpath='{.spec.nodeName}')
	log "== share-manager $sm on $sm_node killed at $(date +%s%N)"
	kubectl -n longhorn-system delete "$sm" --wait=false >/dev/null
	until kubectl -n longhorn-system get pod -l longhorn.io/component=share-manager 2>/dev/null | grep -q ' 1/1 .*Running'; do sleep 1; done
	log "new share-manager Running at $(date +%s%N)"
	sleep 60
	writer_report fail-w

	log "== a replica node powered off while the writer runs"
	start_writer fail-w
	sleep 20
	sm_node=$(kubectl -n longhorn-system get pod -l longhorn.io/component=share-manager -o jsonpath='{.items[0].spec.nodeName}')
	victim=$(storage_nodes | grep -vx "$sm_node" | tail -n 1)
	log "share-manager is on $sm_node; powering off $victim at $(date +%s%N)"
	on "$victim" 'sudo systemctl poweroff' || true
	sleep 180
	writer_report fail-w
	kubectl -n longhorn-system get volumes.longhorn.io -o json | jq -r '.items[] | "  \(.metadata.name) robustness=\(.status.robustness) state=\(.status.state)"'
	kubectl get nodes
}

run_phase() {
	local p=$1
	log "######## $p"
	"phase_$p" 2>&1 | tee "$OUT/$p.log"
}

case "${1:-}" in
kubeconfig | longhorn | check | capacity | usage | workload | bare | expand | resident | failure) run_phase "$1" ;;
all) for p in kubeconfig longhorn check capacity usage workload expand resident failure; do run_phase "$p"; done ;;
*) sed -n '2,22p' "$0"; exit 2 ;;
esac
