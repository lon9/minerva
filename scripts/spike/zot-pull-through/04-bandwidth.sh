#!/usr/bin/env bash
# Item 4: bandwidth. Upstream bytes vs cache bytes for
#   S1  4 clients pull the same cold image from the cache at once (stampede at the cache)   -> image ${PREFIX}1
#   S2  both kind nodes pull a cold image at once through the containerd mirror              -> image ${PREFIX}2
#   S3  node 1 pulls (cold), node 2 pulls (warm), then node 1's image is removed and re-pulled -> image ${PREFIX}3
# Prereq: PREFIX=<p> 04a-push-images.sh (images <p>1..<p>3 in Project A upstream, cold in the cache), the Environment namespace env-<ENV_ID>.
# Usage: ENV_ID=<environment id of Project A> 04-bandwidth.sh
source "$(dirname "$0")/lib.sh"
ENV_ID=${ENV_ID:?set ENV_ID to an Environment id of Project A}
NS=env-$ENV_ID
PREFIX=${PREFIX:-bw}
N1=${N1:-minerva-dev-worker}; N2=${N2:-minerva-dev-control-plane}
HOST=zot.registry.svc.cluster.local:5000
CACHE=zot-cache.registry.svc:5000
UP_IP=$(k -n registry get svc zot -o jsonpath='{.spec.clusterIP}')
CACHE_IP=$(k -n registry get svc zot-cache -o jsonpath='{.spec.clusterIP}')
HT=/etc/containerd/certs.d/$HOST/hosts.toml
digest() { skopeo_run pub-a inspect --format '{{.Digest}}' "docker://$UPSTREAM/$PROJECT_A/$1:v1"; }
now() { date -u +%Y-%m-%dT%H:%M:%SZ; }

declare -A backup
for n in $N1 $N2; do backup[$n]=$(docker exec "$n" cat "$HT"); done
cleanup() {
  for n in $N1 $N2; do printf '%s\n' "${backup[$n]}" | docker exec -i "$n" sh -c "cat > $HT"; done
  k -n "$NS" delete pod -l spike=bw --ignore-not-found >/dev/null 2>&1 || true
}
trap cleanup EXIT
for n in $N1 $N2; do
  printf 'server = "http://%s:5000"\n[host."http://%s:5000"]\n  capabilities = ["pull", "resolve"]\n' "$UP_IP" "$CACHE_IP" | docker exec -i "$n" sh -c "cat > $HT"
done

# bytes_since <deploy> <container> <since> <repo>: "<blob GETs> <bytes>" served by that zot for blobs of <repo>
bytes_since() {
  k -n registry logs "deploy/$1" --container "$2" --since-time="$3" 2>/dev/null | python3 -I -c '
import sys,json
repo=sys.argv[1]; n=b=0
for l in sys.stdin:
    try: j=json.loads(l)
    except Exception: continue
    p=j.get("path","")
    if j.get("method")=="GET" and "/blobs/sha256:" in p and j.get("statusCode") in (200,206) and repo in p:
        n+=1; b+=int(j.get("bodySize",0))
print(n,b)' "$4"
}
report() { # report <label> <since> <repo>
  read -r un ub <<<"$(bytes_since zot zot "$2" "$3")"; read -r cn cb <<<"$(bytes_since zot-cache zot "$2" "$3")"
  printf '%-34s upstream: %3s GETs %6.1f MiB | cache: %3s GETs %6.1f MiB\n' "$1" "$un" "$(echo "$ub/1048576" | bc -l)" "$cn" "$(echo "$cb/1048576" | bc -l)"
}

pod_yaml() { # pod_yaml <name> <node> <image>
  cat <<YAML
apiVersion: v1
kind: Pod
metadata: {name: $1, labels: {spike: bw}}
spec:
  nodeName: $2
  restartPolicy: Never
  runtimeClassName: gvisor
  tolerations: [{operator: Exists}]
  securityContext: {runAsNonRoot: true, runAsUser: 65532, seccompProfile: {type: RuntimeDefault}}
  containers:
    - name: c
      image: "$3"
      command: [sleep, "600"]
      securityContext: {allowPrivilegeEscalation: false, capabilities: {drop: [ALL]}}
YAML
}
# start_pod <name> <node> <image>: apply, wait for Running (prints seconds to Running)
start_pod() {
  local t=$(date +%s.%N) ph=
  pod_yaml "$1" "$2" "$3" | k -n "$NS" apply -f - >/dev/null
  for _ in $(seq 1 180); do
    ph=$(k -n "$NS" get pod "$1" -o jsonpath='{.status.phase}'); [ "$ph" = Running ] && break
    k -n "$NS" get pod "$1" -o jsonpath='{.status.containerStatuses[0].state.waiting.reason}' | grep -qE 'ImagePull|ErrImage' && { ph=ImagePullFail; break; }
    sleep 1
  done
  printf '  pod %-8s on %-26s %s after %.1fs\n' "$1" "$2" "$ph" "$(echo "$(date +%s.%N)-$t" | bc -l)"
}
img() { echo "$HOST/$PROJECT_A/$1@$2"; }

echo "### S1: 4 clients at once against the cold cache (image ${PREFIX}1)"
d1=$(digest ${PREFIX}1); t0=$(now)
read -r cu cp < "$SPIKE_DIR/pub-a.cred"
for i in 1 2 3 4; do
  ( k -n registry exec skopeo -- skopeo copy --src-tls-verify=false --src-creds "$cu:$cp" "docker://$CACHE/$PROJECT_A/${PREFIX}1@$d1" "dir:/tmp/s1-$i" >/dev/null 2>&1; echo "  client $i exit=$?" ) &
done; wait
k -n registry exec skopeo -- sh -c 'du -sm /tmp/s1-1 | cut -f1; rm -rf /tmp/s1-*' | sed 's/^/  per-client download MiB: /'
report "S1 4 concurrent clients" "$t0" ${PREFIX}1
t1=$(now)
k -n registry exec skopeo -- skopeo copy --src-tls-verify=false --src-creds "$cu:$cp" "docker://$CACHE/$PROJECT_A/${PREFIX}1@$d1" dir:/tmp/s1-w >/dev/null 2>&1
k -n registry exec skopeo -- rm -rf /tmp/s1-w
report "S1 one more (warm) client" "$t1" ${PREFIX}1

echo "### S2: both nodes pull a cold image at once (image ${PREFIX}2)"
d2=$(digest ${PREFIX}2); t0=$(now)
start_pod p-n1 $N1 "$(img ${PREFIX}2 $d2)" & start_pod p-n2 $N2 "$(img ${PREFIX}2 $d2)" & wait
report "S2 2 nodes, simultaneous" "$t0" ${PREFIX}2

echo "### S3: node 1 cold, node 2 warm, node 1 image removed + re-pull (image ${PREFIX}3)"
d3=$(digest ${PREFIX}3); I3=$(img ${PREFIX}3 $d3); t0=$(now)
start_pod q-n1 $N1 "$I3"; report "S3a node 1 (cold cache)" "$t0" ${PREFIX}3
t1=$(now); start_pod q-n2 $N2 "$I3"; report "S3b node 2 (cache warm)" "$t1" ${PREFIX}3
k -n "$NS" delete pod q-n1 --wait=true >/dev/null
docker exec "$N1" crictl rmi "$I3" >/dev/null   # synchronous delete; `ctr images rm` keeps the unpacked snapshots, so a re-pull fetches nothing
sleep 3
t2=$(now); start_pod q-n1b $N1 "$I3"; report "S3c node 1 re-pull after rm" "$t2" ${PREFIX}3
echo "### done"
