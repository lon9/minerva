#!/usr/bin/env bash
# Count what the Platform zot served for blob GETs since a timestamp: "<requests> <bytes>".
# Usage: upstream-bytes.sh <since-RFC3339> [repo-substring]
source "$(dirname "$0")/lib.sh"
since=$1; repo=${2:-}
k -n registry logs deploy/zot --container zot --since-time="$since" 2>/dev/null \
 | python3 -I -c '
import sys,json
repo=sys.argv[1]; n=b=0
for l in sys.stdin:
    try: j=json.loads(l)
    except Exception: continue
    p=j.get("path","")
    if j.get("method")=="GET" and "/blobs/sha256:" in p and j.get("statusCode") in (200,206) and repo in p:
        n+=1; b+=int(j.get("bodySize",0))
print(n,b)' "$repo"
