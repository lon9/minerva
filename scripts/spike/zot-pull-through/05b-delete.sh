#!/usr/bin/env bash
# Item 5 (part 2): upstream deletion and manifest-format conversion, on the throwaway no-auth pair zot-up -> zot-cp
# (zot-pair.yaml). The real registry-admin tokens never carry `delete` (registry-admin signs its own delete token), so the
# delete semantics are checked at the zot level here. Usage: 05b-delete.sh [gc-wait-seconds, default 200]
source "$(dirname "$0")/lib.sh"
UP=http://zot-up.registry.svc:5000; CP=http://zot-cp.registry.svc:5000
WAIT=${1:-200}
inpod() { k -n registry exec skopeo -- "$@"; }
ACC='Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json'
req() { inpod curl -s -m 20 -o /dev/null -D - -X "$2" -H "$ACC" "$1$3" | python3 -I -c 'import sys
c="?";d="-"
for l in sys.stdin:
    if l.startswith("HTTP/"): c=l.split()[1]
    if l.lower().startswith("docker-content-digest"): d=l.split(":",1)[1].strip()
print(c,d[:19])'; }
R=r$RANDOM
cp() { inpod skopeo copy --dest-tls-verify=false --format "$1" docker://docker.io/library/busybox:1.36 docker://zot-up.registry.svc:5000/t/$R:$2 >/dev/null 2>&1; }
cp v2s2 dock; cp oci oci
echo "== manifest format (upstream vs cache, by tag) =="
for t in dock oci; do echo "$t upstream: $(req $UP GET /v2/t/$R/manifests/$t)   cache: $(req $CP GET /v2/t/$R/manifests/$t)"; done
read -r _ du <<<"$(req $UP GET /v2/t/$R/manifests/dock)"; full_du=$(inpod curl -s -I -H "$ACC" $UP/v2/t/$R/manifests/dock | tr -d '\r' | awk -F': ' 'tolower($1)=="docker-content-digest"{print $2}')
echo "== by digest of the docker-format image (cache already holds its OCI conversion under the tag) =="
echo "cache by digest $full_du: $(req $CP GET /v2/t/$R/manifests/$full_du)"
echo "== delete upstream tag 'oci' and 'dock' manifests =="
full_oci=$(inpod curl -s -I -H "$ACC" $UP/v2/t/$R/manifests/oci | tr -d '\r' | awk -F': ' 'tolower($1)=="docker-content-digest"{print $2}')
echo "upstream DELETE dock by digest: $(req $UP DELETE /v2/t/$R/manifests/$full_du)"
echo "upstream DELETE oci  by digest: $(req $UP DELETE /v2/t/$R/manifests/$full_oci)"
echo "upstream dock/oci after delete: $(req $UP GET /v2/t/$R/manifests/dock) / $(req $UP GET /v2/t/$R/manifests/oci)"
check() { echo "[$1] cache dock tag: $(req $CP GET /v2/t/$R/manifests/dock) | oci tag: $(req $CP GET /v2/t/$R/manifests/oci) | by digest dock: $(req $CP GET /v2/t/$R/manifests/$full_du) oci: $(req $CP GET /v2/t/$R/manifests/$full_oci)"; }
check "right after delete"
echo "waiting ${WAIT}s for upstream/cache GC"; sleep "$WAIT"
echo "upstream blob still present (HEAD config): $(inpod curl -s -o /dev/null -w '%{http_code}' -I $UP/v2/t/$R/blobs/sha256:b116e155074440ffd9e449559433feb4cd2341eb3554b1da1c638c976e56451d)"
check "after GC wait"
