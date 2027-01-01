#!/usr/bin/env bash
# Checks that a StorageClass is fit to back minerva's ReadWriteMany Volumes
# (docs/todo/volume-rwx-implementation-todo.md Phase 5, ADR-0176 decision 8).
# An operator runs it against their own cluster before setting
# PLATFORM_VOLUME_RWX_STORAGE_CLASS. It needs only kubectl and a cluster that can pull debian:12-slim.
#
# Usage: scripts/volume-rwx-check.sh <storage-class> [size-mib]
#   env: KUBECONFIG, CHECK_NAMESPACE (default rwx-check), CHECK_IMAGE (default debian:12-slim; needs GNU date for %N),
#        WRITER_RUNTIME_CLASS (e.g. gvisor; the reader always runs on the default runtime),
#        WRITER_NODE / READER_NODE (node names; set both to different nodes so that visibility is
#        measured across nodes, as two Workspaces on different nodes would be),
#        ACCESS_MODE (default ReadWriteMany; ReadWriteOnce only to smoke-test this script on a
#        single node, it proves nothing about RWX), KEEP=1 (leave the namespace for inspection)
#
# Checks (a failed check makes the exit status 1):
#   capacity    df inside a Pod reports about the requested size, not the whole disk
#   visibility  a write in one Pod is read in another within VISIBILITY_MAX_MS (default 100)
#   atomicity   a rename replaces a file with no half-written state; O_EXCL creates are exclusive
#   metadata    time to create/rename/remove 200 small files, reported only (compare with a local disk)
# Not covered: expansion, failure recovery and resident cost. See the Phase 5 list in the TODO.
set -euo pipefail

SC=${1:?usage: volume-rwx-check.sh <storage-class> [size-mib]}
SIZE_MIB=${2:-256}
NS=${CHECK_NAMESPACE:-rwx-check}
IMAGE=${CHECK_IMAGE:-debian:12-slim}
MODE=${ACCESS_MODE:-ReadWriteMany}
WRITER_RC=${WRITER_RUNTIME_CLASS:-}
WRITER_NODE=${WRITER_NODE:-}
READER_NODE=${READER_NODE:-}
MAX_MS=${VISIBILITY_MAX_MS:-100}
failed=0
seen_file=$(mktemp)

log() { printf '%s\n' "$*"; }
pass() { log "PASS  $*"; }
fail() { log "FAIL  $*"; failed=1; }

cleanup() {
	rm -f "$seen_file"
	if [ "${KEEP:-0}" != 1 ]; then kubectl delete namespace "$NS" --wait=false >/dev/null 2>&1 || true; fi
}
trap cleanup EXIT

kubectl get storageclass "$SC" >/dev/null || { log "storage class $SC not found"; exit 2; }
kubectl get namespace "$NS" >/dev/null 2>&1 || kubectl create namespace "$NS" >/dev/null

kubectl -n "$NS" apply -f - >/dev/null <<EOF
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: data}
spec:
  accessModes: [$MODE]
  storageClassName: $SC
  resources: {requests: {storage: ${SIZE_MIB}Mi}}
EOF

pod() { # name runtimeClass ("" for none) node ("" for any)
	local rc="" node=""
	[ -n "$2" ] && rc="runtimeClassName: $2"
	[ -n "$3" ] && node="nodeName: $3"
	kubectl -n "$NS" apply -f - >/dev/null <<EOF
apiVersion: v1
kind: Pod
metadata: {name: $1}
spec:
  $rc
  $node
  terminationGracePeriodSeconds: 0
  containers:
  - name: c
    image: $IMAGE
    command: [sleep, "3600"]
    volumeMounts: [{name: v, mountPath: /data}]
  volumes: [{name: v, persistentVolumeClaim: {claimName: data}}]
EOF
}

pod writer "$WRITER_RC" "$WRITER_NODE"
pod reader "" "$READER_NODE"
for p in writer reader; do
	kubectl -n "$NS" wait --for=condition=Ready "pod/$p" --timeout=180s >/dev/null ||
		{ log "pod $p did not become Ready (is the PVC bound?)"; kubectl -n "$NS" get pvc,pod; exit 2; }
done
w() { kubectl -n "$NS" exec writer -- sh -c "$1"; }
r() { kubectl -n "$NS" exec reader -- sh -c "$1"; }

# capacity: the PVC size must be what a Pod sees. Whole-disk numbers mean one tenant can fill it.
kib=$(w "df -k /data | awk 'NR==2{print \$2}'")
want=$((SIZE_MIB * 1024))
if [ "$kib" -le $((want * 11 / 10)) ] && [ "$kib" -ge $((want * 8 / 10)) ]; then
	pass "capacity: df shows ${kib}KiB for a ${SIZE_MIB}MiB claim"
else
	fail "capacity: df shows ${kib}KiB for a ${SIZE_MIB}MiB claim (the limit is not enforced)"
fi

# visibility: the reader polls until the file shows. Both clocks are read where the event happens,
# so a clock skew between nodes shows up as error; run on one node first if that matters.
for round in 1 2 3; do
	w "rm -f /data/vis"
	r "until [ -s /data/vis ]; do :; done; date +%s%N" >"$seen_file" &
	reader_job=$!
	w "date +%s%N > /data/vis.tmp && mv /data/vis.tmp /data/vis"
	wait "$reader_job"
	t_write=$(w "cat /data/vis")
	seen=$(cat "$seen_file")
	ms=$(((seen - t_write) / 1000000))
	if [ "$ms" -le "$MAX_MS" ]; then pass "visibility round $round: ${ms}ms"; else fail "visibility round $round: ${ms}ms (limit ${MAX_MS}ms)"; fi
done

# atomicity: a reader must only ever see a whole old or whole new file while the writer renames.
w "i=0; while [ \$i -lt 300 ]; do echo AAAA\$i > /data/t.tmp; mv /data/t.tmp /data/t; i=\$((i+1)); done" &
writer_job=$!
torn=$(r "n=0; i=0; while [ \$i -lt 300 ]; do v=\$(cat /data/t 2>/dev/null); case \"\$v\" in ''|AAAA*) ;; *) n=\$((n+1));; esac; i=\$((i+1)); done; echo \$n")
wait "$writer_job"
if [ "$torn" = 0 ]; then pass "atomicity: no torn reads across 300 renames"; else fail "atomicity: $torn torn reads"; fi

w "rm -f /data/excl"
wins=$(
	for p in writer reader writer reader; do
		kubectl -n "$NS" exec "$p" -- sh -c 'set -C; echo x > /data/excl 2>/dev/null && echo won' 2>/dev/null &
	done | grep -c won || true
)
if [ "$wins" = 1 ]; then pass "atomicity: exactly one of 4 exclusive creates won"; else fail "atomicity: $wins of 4 exclusive creates won (expected 1)"; fi

# metadata: reported, not judged. Many small-file operations are what a git clone or checkout does.
ms=$(w "s=\$(date +%s%N); mkdir -p /data/m; i=0; while [ \$i -lt 200 ]; do echo x > /data/m/f\$i; mv /data/m/f\$i /data/m/g\$i; i=\$((i+1)); done; rm -rf /data/m; e=\$(date +%s%N); echo \$(((e-s)/1000000))")
log "INFO  metadata: 200 create+rename+remove took ${ms}ms (compare with the same run on a local disk)"

if [ "$failed" = 0 ]; then log "RESULT: all checks passed for $SC"; else log "RESULT: $SC must NOT back RWX Volumes"; fi
exit "$failed"
