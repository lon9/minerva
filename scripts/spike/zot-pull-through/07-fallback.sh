#!/usr/bin/env bash
# Item 7: cache failure modes through the containerd mirror on node N1 (cold images fb1, fb2, fb3 pushed by `PREFIX=fb LAYER_MB=8 04a-push-images.sh`).
#   F1 cache Deployment scaled to 0 (connection refused / no endpoints)    -> image fb1
#   F2 mirror address that never answers (blackhole; hang)                 -> image fb3
#   F3 (zot-up -> zot-cp pair) upstream down: does the cache still answer cached tags / digests / uncached ones?
# Usage: ENV_ID=<env id of Project A> 07-fallback.sh
source "$(dirname "$0")/lib.sh"; set +e
ENV_ID=${ENV_ID:?}; NS=env-$ENV_ID; N1=${N1:-minerva-dev-worker}
HOST=zot.registry.svc.cluster.local:5000; HT=/etc/containerd/certs.d/$HOST/hosts.toml
UP_IP=$(k -n registry get svc zot -o jsonpath='{.spec.clusterIP}'); CACHE_IP=$(k -n registry get svc zot-cache -o jsonpath='{.spec.clusterIP}')
backup=$(docker exec $N1 cat $HT)
cleanup() { printf '%s\n' "$backup" | docker exec -i $N1 sh -c "cat > $HT"; k -n registry scale deploy/zot-cache --replicas=1 >/dev/null; k -n registry scale deploy/zot-up --replicas=1 >/dev/null; k -n "$NS" delete pod -l spike=fb --ignore-not-found >/dev/null; }
trap cleanup EXIT
printf 'server = "http://%s:5000"\n[host."http://%s:5000"]\n  capabilities = ["pull", "resolve"]\n' "$UP_IP" "$CACHE_IP" | docker exec -i $N1 sh -c "cat > $HT"
digest() { skopeo_run pub-a inspect --format '{{.Digest}}' "docker://$UPSTREAM/$PROJECT_A/$1:v1"; }
start_pod() { # <name> <image>
  local t=$(date +%s.%N) ph=
  cat <<YAML | k -n "$NS" apply -f - >/dev/null
apiVersion: v1
kind: Pod
metadata: {name: $1, labels: {spike: fb}}
spec:
  nodeName: $N1
  restartPolicy: Never
  runtimeClassName: gvisor
  tolerations: [{operator: Exists}]
  securityContext: {runAsNonRoot: true, runAsUser: 65532, seccompProfile: {type: RuntimeDefault}}
  containers:
    - name: c
      image: "$2"
      command: [sleep, "600"]
      securityContext: {allowPrivilegeEscalation: false, capabilities: {drop: [ALL]}}
YAML
  for _ in $(seq 1 240); do
    ph=$(k -n "$NS" get pod "$1" -o jsonpath='{.status.phase}'); [ "$ph" = Running ] && break; sleep 1
  done
  printf '  %-4s -> %s after %.1fs\n' "$1" "${ph:-?}" "$(echo "$(date +%s.%N)-$t" | bc -l)"
  [ "$ph" != Running ] && k -n "$NS" get pod "$1" -o jsonpath='{.status.containerStatuses[0].state.waiting.message}' | cut -c1-300
}
d1=$(digest fb1)
echo "### F1 cache scaled to 0"
k -n registry scale deploy/zot-cache --replicas=0 >/dev/null; sleep 5
start_pod f1 "$HOST/$PROJECT_A/fb1@$d1"
echo "### F2 mirror address that never answers (blackhole 10.255.255.1; a Cilium drop policy does not stop the node's own packets to a local Pod)"
k -n registry scale deploy/zot-cache --replicas=1 >/dev/null
printf 'server = "http://%s:5000"\n[host."http://10.255.255.1:5000"]\n  capabilities = ["pull", "resolve"]\n' "$UP_IP" | docker exec -i $N1 sh -c "cat > $HT"
d3=$(digest fb3)
start_pod f2 "$HOST/$PROJECT_A/fb3@$d3"
echo "### F3 upstream down (zot-up scaled to 0), cache zot-cp"
inpod() { k -n registry exec skopeo -- "$@"; }
ACC='Accept: application/vnd.oci.image.manifest.v1+json'
CP=http://zot-cp.registry.svc:5000; R=f3$RANDOM
inpod skopeo copy --dest-tls-verify=false --format oci docker://docker.io/library/busybox:1.36 docker://zot-up.registry.svc:5000/t/$R:cached >/dev/null 2>&1
inpod skopeo copy --dest-tls-verify=false --format oci docker://docker.io/library/busybox:1.35 docker://zot-up.registry.svc:5000/t/$R:uncached >/dev/null 2>&1
dg=$(inpod curl -s -I -H "$ACC" http://zot-up.registry.svc:5000/v2/t/$R/manifests/cached | tr -d '\r' | awk -F': ' 'tolower($1)=="docker-content-digest"{print $2}')
inpod curl -s -o /dev/null -H "$ACC" $CP/v2/t/$R/manifests/cached; inpod curl -s -o /dev/null -H "$ACC" $CP/v2/t/$R/manifests/$dg
k -n registry scale deploy/zot-up --replicas=0 >/dev/null; sleep 5
c() { inpod curl -s -m 60 -o /dev/null -w '%{http_code} in %{time_total}s' -H "$ACC" "$CP$1"; }
echo "  cached tag      : $(c /v2/t/$R/manifests/cached)"
echo "  cached digest   : $(c /v2/t/$R/manifests/$dg)"
echo "  cached blob     : $(inpod curl -s -m 60 -o /dev/null -w '%{http_code}' $CP/v2/t/$R/blobs/$(inpod curl -s -H "$ACC" $CP/v2/t/$R/manifests/cached | python3 -I -c 'import sys,json;print(json.load(sys.stdin)["config"]["digest"])'))"
echo "  uncached tag    : $(c /v2/t/$R/manifests/uncached)"
