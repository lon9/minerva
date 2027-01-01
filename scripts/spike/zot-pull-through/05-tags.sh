#!/usr/bin/env bash
# Item 5: tag overwrite and upstream deletion. Does the cache follow a moved tag, does a digest pull stay correct,
# and does an image deleted upstream stay in the cache? Prereq: cache zot with bearer (01-sync.sh auth), `skopeo` Pod in ns registry.
source "$(dirname "$0")/lib.sh"
CACHE=http://zot-cache.registry.svc:5000
UP=http://zot.registry.svc:5000
TOKEN=http://172.18.0.4:30103/token; SVC=minerva-dev-registry
REPO=${REPO:-tag5-$(date +%H%M%S)}
A=$PROJECT_A
inpod() { k -n registry exec skopeo -- "$@"; }
tok() { local cred=$1; shift; read -r u p < "$SPIKE_DIR/$cred.cred"; local q=""; for s in "$@"; do q="$q&scope=$s"; done
  inpod curl -s -m 10 -u "$u:$p" "$TOKEN?service=$SVC$q" | python3 -I -c 'import sys,json;print(json.load(sys.stdin)["token"])'; }
ACC='Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json'
# req <base> <token> <method> <path>: "<code> <Docker-Content-Digest>"
req() { inpod curl -s -m 20 -o /dev/null -D - -X "$3" -H "Authorization: Bearer $2" -H "$ACC" "$1$4" \
  | python3 -I -c 'import sys
c="?";d="-"
for l in sys.stdin:
    if l.startswith("HTTP/"): c=l.split()[1]
    if l.lower().startswith("docker-content-digest"): d=l.split(":",1)[1].strip()
print(c,d)'; }
push() { # push <tag> <marker>: build a tiny image whose content depends on <marker>, push it as $REPO:<tag> upstream
  local w=$SPIKE_DIR/tag5; mkdir -p "$w"
  printf 'FROM busybox:1.36\nRUN echo %s-%s > /marker\n' "$2" "$RANDOM" > "$w/Dockerfile"
  docker build -q --no-cache -f "$w/Dockerfile" -t spike-$REPO:$2 "$w" >/dev/null
  docker save spike-$REPO:$2 -o "$w/$2.tar"
  read -r u p < "$SPIKE_DIR/pub-a.cred"
  docker run --rm --network kind -v "$w:/w:ro" "$SKOPEO_IMAGE" copy --dest-tls-verify=false --dest-creds "$u:$p" \
    docker-archive:/w/$2.tar "docker://$UPSTREAM/$A/$REPO:$1" >/dev/null
  rm -f "$w/$2.tar"
}
pull_tok() { tok pub-a "repository:$A/$REPO:pull"; }
del_tok()  { tok pub-a "repository:$A/$REPO:pull,push,delete"; }
t0=$(date -u +%Y-%m-%dT%H:%M:%SZ)

echo "== overwrite =="
push v1 one
P=$(pull_tok)
read -r c1 d1 <<<"$(req $UP "$P" GET /v2/$A/$REPO/manifests/v1)"; echo "upstream v1 (image one)          : $c1 $d1"
read -r c d <<<"$(req $CACHE "$P" GET /v2/$A/$REPO/manifests/v1)"; echo "cache    v1 (first, syncs)       : $c $d"
push v1 two
read -r c2 d2 <<<"$(req $UP "$P" GET /v2/$A/$REPO/manifests/v1)"; echo "upstream v1 (overwritten, two)   : $c2 $d2"
read -r c d <<<"$(req $CACHE "$P" GET /v2/$A/$REPO/manifests/v1)"; echo "cache    v1 after overwrite      : $c $d   (== $d2 means it follows the tag; == $d1 means stale)"
sleep 5
read -r c d <<<"$(req $CACHE "$P" GET /v2/$A/$REPO/manifests/v1)"; echo "cache    v1 5 s later            : $c $d"
read -r c d <<<"$(req $CACHE "$P" GET /v2/$A/$REPO/manifests/$d1)"; echo "cache    by digest old ($d1): $c $d"
read -r c d <<<"$(req $CACHE "$P" GET /v2/$A/$REPO/manifests/$d2)"; echo "cache    by digest new ($d2): $c $d"

echo "== delete upstream =="
D=$(del_tok)
read -r c d <<<"$(req $UP "$D" DELETE /v2/$A/$REPO/manifests/$d2)"; echo "upstream DELETE new digest       : $c"
read -r c d <<<"$(req $UP "$D" DELETE /v2/$A/$REPO/manifests/$d1)"; echo "upstream DELETE old digest       : $c"
read -r c d <<<"$(req $UP "$P" GET /v2/$A/$REPO/manifests/v1)"; echo "upstream v1 after delete         : $c"
read -r c d <<<"$(req $UP "$P" GET /v2/$A/$REPO/manifests/$d2)"; echo "upstream digest new after delete : $c"
read -r c d <<<"$(req $CACHE "$P" GET /v2/$A/$REPO/manifests/v1)"; echo "cache    v1 after upstream delete: $c $d"
read -r c d <<<"$(req $CACHE "$P" GET /v2/$A/$REPO/manifests/$d2)"; echo "cache    digest new after delete : $c $d"
read -r c d <<<"$(req $CACHE "$P" GET /v2/$A/$REPO/manifests/$d1)"; echo "cache    digest old after delete : $c $d"
echo "== upstream requests for $REPO since $t0 (method path status) =="
k -n registry logs deploy/zot --container zot --since-time="$t0" 2>/dev/null | python3 -I -c '
import sys,json
for l in sys.stdin:
    try: j=json.loads(l)
    except Exception: continue
    p=j.get("path","")
    if sys.argv[1] in p and j.get("method") in ("GET","HEAD","DELETE"): print(j["method"],p.split("/",3)[-1][:90],j.get("statusCode"))' "$REPO" | sort | uniq -c
