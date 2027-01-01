#!/usr/bin/env bash
# Item 5/6 follow-up: is an image that was only ever pulled BY DIGEST (Minerva's deploy mode) kept by the cache's GC?
# zot-cp has gcDelay=1m, gcInterval=1m. Pull by digest only, wait, then pull again and count upstream blob GETs.
source "$(dirname "$0")/lib.sh"
UP=http://zot-up.registry.svc:5000; CP=http://zot-cp.registry.svc:5000
WAIT=${1:-180}
inpod() { k -n registry exec skopeo -- "$@"; }
ACC='Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json'
R=d$RANDOM
inpod skopeo copy --dest-tls-verify=false --format oci docker://docker.io/library/busybox:1.35 docker://zot-up.registry.svc:5000/t/$R:only >/dev/null 2>&1
dg=$(inpod curl -s -I -H "$ACC" $UP/v2/t/$R/manifests/only | tr -d '\r' | awk -F': ' 'tolower($1)=="docker-content-digest"{print $2}')
# remove the tag upstream so the digest is reachable only by digest (like a Build-resolved deploy)
inpod curl -s -o /dev/null -X DELETE $UP/v2/t/$R/manifests/only
inpod skopeo copy --dest-tls-verify=false --format oci docker://docker.io/library/busybox:1.35 docker://zot-up.registry.svc:5000/t/$R:keep >/dev/null 2>&1
t0=$(date -u +%Y-%m-%dT%H:%M:%SZ)
echo "digest $dg"
echo "first by-digest pull via cache: $(inpod skopeo copy --src-tls-verify=false --dest-tls-verify=false docker://zot-cp.registry.svc:5000/t/$R@$dg dir:/tmp/x$R 2>&1 | tail -1)"
n() { k -n registry logs deploy/zot-up --since-time="$t0" 2>/dev/null | grep -c "\"path\":\"/v2/t/$R/blobs/sha256:[0-9a-f]*\".*\"method\":\"GET\"\|\"method\":\"GET\".*\"path\":\"/v2/t/$R/blobs/sha256:"; }
echo "upstream blob GETs after first pull: $(n)"
echo "waiting ${WAIT}s (cache gcDelay 1m)"; sleep "$WAIT"
echo "cache by digest after wait: $(inpod curl -s -o /dev/null -w '%{http_code}' -H "$ACC" $CP/v2/t/$R/manifests/$dg)"
echo "second pull: $(inpod skopeo copy --src-tls-verify=false --dest-tls-verify=false docker://zot-cp.registry.svc:5000/t/$R@$dg dir:/tmp/y$R 2>&1 | tail -1)"
echo "upstream blob GETs after second pull: $(n)  (more than before = the cache lost the digest-only image and refetched)"
