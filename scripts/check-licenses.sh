#!/usr/bin/env bash
# Fails when a dependency uses a license that is not compatible with distributing this repo
# under AGPL-3.0 / Apache-2.0 (see docs/oss-license-audit.md).
set -euo pipefail
cd "$(dirname "$0")/.."

go list -deps -test -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}' ./... \
  | sort -u | python3 -I scripts/go-license-scan.py

allow='^(MIT|MIT-0|Apache-2\.0|ISC|0BSD|BSD-2-Clause|BSD-3-Clause|CC0-1\.0|BlueOak-1\.0\.0|MPL-2\.0|\(Apache-2\.0 AND BSD-3-Clause\)|\(MPL-2\.0 OR Apache-2\.0\)|\(MIT OR CC0-1\.0\)|MIT OR Apache-2\.0)$'
bad=$(pnpm licenses list --json | python3 -c '
import json,re,sys
allow=re.compile(sys.argv[1])
for lic,pkgs in json.load(sys.stdin).items():
    if not allow.match(lic):
        print(lic+": "+", ".join(p["name"] for p in pkgs))
' "$allow")
if [[ -n $bad ]]; then
  echo "npm dependencies with unreviewed licenses:" >&2
  echo "$bad" >&2
  exit 1
fi
