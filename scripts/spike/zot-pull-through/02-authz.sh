#!/usr/bin/env bash
# Item 2: with bearer auth on the cache zot, check that tokens for other Projects / no scope / tampered / push
# are refused, including for images already in the cache, and that refused requests do not trigger a sync.
source "$(dirname "$0")/lib.sh"
CACHE=http://zot-cache.registry.svc:5000
TOKEN=http://172.18.0.4:30103/token   # realm zot advertises (service minerva-dev-registry)
SVC=minerva-dev-registry
inpod() { k -n registry exec skopeo -- "$@"; }
tok() { # tok <cred> <scope...>
  local cred=$1; shift; read -r u p < "$SPIKE_DIR/$cred.cred"
  local q=""; for s in "$@"; do q="$q&scope=$s"; done
  inpod curl -s -m 10 -u "$u:$p" "$TOKEN?service=$SVC$q" | python3 -I -c 'import sys,json;print(json.load(sys.stdin)["token"])'
}
code() { # code <token|-> <method> <path>
  local h=(); [ "$1" != "-" ] && h=(-H "Authorization: Bearer $1")
  inpod curl -s -m 15 -o /dev/null -w '%{http_code}' -X "$2" "${h[@]}" -H 'Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json' "$CACHE$3"
}
# flip one character in the middle of the signature (the last char can be padding bits only)
flip() { local t=$1 n=${#1}; local i=$((n-8)); local c=${t:$i:1}; local r=A; [ "$c" = A ] && r=B; echo "${t:0:$i}$r${t:$((i+1))}"; }
A=$PROJECT_A; B=$PROJECT_B
M=/v2/$A/busybox/manifests/v1            # cached by item 1
U=/v2/$A/other/manifests/v1              # present upstream only
tA=$(tok pub-a "repository:$A/busybox:pull"); tAu=$(tok pub-a "repository:$A/other:pull")
tB=$(tok pub-b "repository:$A/busybox:pull"); tBu=$(tok pub-b "repository:$A/other:pull"); tB_own=$(tok pub-b "repository:$B/busybox:pull")
tPush=$(tok pub-a "repository:$A/busybox:pull,push"); tNone=$(tok pub-a)
echo "A token, cached A image            : $(code "$tA" GET $M)   (want 200)"
echo "no token                           : $(code - GET $M)   (want 401)"
echo "B asks scope of A, cached A image  : $(code "$tB" GET $M)   (want 401)"
echo "B own-scope token, cached A image  : $(code "$tB_own" GET $M)   (want 401)"
echo "token without scope                : $(code "$tNone" GET $M)   (want 401)"
echo "tampered signature                 : $(code "$(flip "$tA")" GET $M)   (want 401)"
echo "B token, A image NOT cached        : $(code "$tBu" GET $U)   (want 401, and no sync)"
echo "A token, A image NOT cached (sync) : $(code "$tAu" GET $U)   (want 200)"
echo "push token, POST blob upload       : $(code "$tPush" POST /v2/$A/busybox/blobs/uploads/)   (push to a cache: 202 means the cache accepts writes)"
echo "pull-only token, POST blob upload  : $(code "$tA" POST /v2/$A/busybox/blobs/uploads/)   (want 401)"
