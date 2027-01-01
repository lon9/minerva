#!/usr/bin/env bash
# Item 3: containerd mirror (hosts.toml) -> cache zot; does the kubelet credential provider's Pod token
# reach the cache, with the Pod's image reference unchanged?
# Usage: ENV_ID=<environment id of Project A> 03-mirror.sh
# Restores the node's hosts.toml on exit. The Environment namespace (env-<id>) must exist.
source "$(dirname "$0")/lib.sh"
ENV_ID=${ENV_ID:?set ENV_ID to an Environment id of Project A}
NS=env-$ENV_ID
NODE=${NODE:-minerva-dev-worker}
HOST=zot.registry.svc.cluster.local:5000
REPO=${REPO:-busybox}
DIGEST=${DIGEST:-sha256:b7f3d86d6e84fc17718c48bcde1450807faa2d56704205c697b4bd5df7b9e29f}
IMAGE=$HOST/$PROJECT_A/$REPO@$DIGEST
UP_IP=$(k -n registry get svc zot -o jsonpath='{.spec.clusterIP}')
CACHE_IP=$(k -n registry get svc zot-cache -o jsonpath='{.spec.clusterIP}')
HT=/etc/containerd/certs.d/$HOST/hosts.toml
POD=mirror-test

backup=$(docker exec "$NODE" cat "$HT")
restore() { printf '%s\n' "$backup" | docker exec -i "$NODE" sh -c "cat > $HT"; k -n "$NS" delete pod $POD --ignore-not-found >/dev/null 2>&1 || true; }
trap restore EXIT

printf 'server = "http://%s:5000"\n[host."http://%s:5000"]\n  capabilities = ["pull", "resolve"]\n' "$UP_IP" "$CACHE_IP" | docker exec -i "$NODE" sh -c "cat > $HT"
echo "== hosts.toml on $NODE:"; docker exec "$NODE" cat "$HT"

k -n "$NS" delete pod $POD --ignore-not-found >/dev/null
# Drop the image and ONLY its own blobs (manifest, config, layers) from the node, so the kubelet must fetch
# them. Never `ctr content rm` anything else: it ignores references and breaks every other image on the node.
blobs=$(skopeo_run sync-a inspect --raw "docker://$UPSTREAM/$PROJECT_A/$REPO@$DIGEST" | python3 -I -c '
import sys,json
m=json.load(sys.stdin); print(m["config"]["digest"]); [print(l["digest"]) for l in m["layers"]]')
docker exec "$NODE" sh -c "ctr -n k8s.io images rm $IMAGE >/dev/null 2>&1 || true"
for d in $DIGEST $blobs; do docker exec "$NODE" sh -c "ctr -n k8s.io content rm $d >/dev/null 2>&1 || true"; done
t0=$(date -u +%Y-%m-%dT%H:%M:%SZ); echo "t0=$t0"
k -n "$NS" apply -f - <<YAML
apiVersion: v1
kind: Pod
metadata: {name: $POD}
spec:
  nodeName: $NODE
  restartPolicy: Never
  runtimeClassName: gvisor
  securityContext: {runAsNonRoot: true, runAsUser: 65532, seccompProfile: {type: RuntimeDefault}}
  containers:
    - name: c
      image: "$IMAGE"
      command: [sleep, "300"]
      securityContext: {allowPrivilegeEscalation: false, capabilities: {drop: [ALL]}}
YAML
ph=
for _ in $(seq 1 30); do
  ph=$(k -n "$NS" get pod $POD -o jsonpath='{.status.phase}'); case "$ph" in Running|Failed) break;; esac; k -n "$NS" get pod $POD -o jsonpath="{.status.containerStatuses[0].state.waiting.reason}" | grep -qE "ImagePull|ErrImage" && break; sleep 2
done
echo "== pod phase: $ph"; k -n "$NS" get pod $POD -o wide
k -n "$NS" describe pod $POD | sed -n '/^Events:/,$p'
echo "== cache zot requests since t0 (count method path status):"
k -n registry logs deploy/zot-cache --since-time="$t0" 2>/dev/null | python3 -I -c '
import sys,json
for l in sys.stdin:
    try: j=json.loads(l)
    except Exception: continue
    if "method" in j and "path" in j: print(j["method"],j["path"][:90],j.get("statusCode"))' | sort | uniq -c | head -30
echo "== upstream blob GETs since t0 (n bytes):"; "$(dirname "$0")/upstream-bytes.sh" "$t0" "$REPO"
echo "== upstream requests by client since t0 (count, clientIP, method, status):"
k -n registry logs deploy/zot --container zot --since-time="$t0" 2>/dev/null | python3 -I -c '
import sys,json,collections
c=collections.Counter()
for l in sys.stdin:
    try: j=json.loads(l)
    except Exception: continue
    if "method" in j: c[(j.get("clientIP","?").rsplit(":",1)[0],j["method"],j.get("statusCode"))]+=1
for k,v in sorted(c.items()): print(v,k)'
