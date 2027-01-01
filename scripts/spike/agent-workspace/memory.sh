#!/usr/bin/env bash
# Memory of one Pod's cgroup, read on its Kind node: memory.sh <namespace> <pod>
set -euo pipefail
uid=$(kubectl -n "$1" get pod "$2" -o jsonpath='{.metadata.uid}')
node=$(kubectl -n "$1" get pod "$2" -o jsonpath='{.spec.nodeName}')
u=${uid//-/_}
docker exec "$node" sh -c "d=\$(find /sys/fs/cgroup -type d -name '*pod$u.slice' | head -1); echo \"$2 current=\$(cat \$d/memory.current) anon=\$(awk '/^anon /{print \$2}' \$d/memory.stat) file=\$(awk '/^file /{print \$2}' \$d/memory.stat)\""
