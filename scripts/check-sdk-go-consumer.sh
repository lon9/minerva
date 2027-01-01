#!/usr/bin/env bash
# Checks that a user can install the Go SDK at a version before it is tagged (ADR-0192).
# It tags a throwaway copy of the working tree and points git at that copy, so nothing is
# tagged or pushed for real. In-repository builds cannot check this: replace and go.work
# hide a wrong proto/paas requirement.
#
# Usage: scripts/check-sdk-go-consumer.sh vX.Y.Z
set -euo pipefail

version=${1:?usage: $0 vX.Y.Z}
root=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
work=$(mktemp -d)
trap 'chmod -R u+w "$work"; rm -rf "$work"' EXIT

required=$(awk '$1 == "github.com/lon9/minerva/proto/paas" && $2 ~ /^v/ {print $2}' "$root/sdk/go/go.mod")
if [ "$required" != "$version" ]; then
  echo "sdk/go/go.mod requires proto/paas $required, expected $version" >&2
  exit 1
fi

git clone --quiet "$root" "$work/repo"
for dir in proto/paas sdk/go; do
  rm -rf "${work:?}/repo/$dir"
  # Tracked and new files only, so ignored local files never get into the module.
  (cd "$root" && git ls-files -z --cached --others --exclude-standard -- "$dir" |
    while IFS= read -r -d '' f; do if [ -e "$f" ]; then cp --parents "$f" "$work/repo"; fi; done)
done
git -C "$work/repo" add -A proto/paas sdk/go
git -C "$work/repo" -c user.name=check -c user.email=check@example.invalid \
  commit --quiet --allow-empty --no-verify -m check
git -C "$work/repo" tag -f "proto/paas/$version" >/dev/null
git -C "$work/repo" tag -f "sdk/go/$version" >/dev/null

mkdir "$work/consumer"
cd "$work/consumer"
cat > go.mod <<MOD
module example.com/consumer

$(grep '^go ' "$root/sdk/go/go.mod")
MOD
cat > main.go <<'GO'
package main

import (
	_ "github.com/lon9/minerva/sdk/go"
	_ "github.com/lon9/minerva/sdk/go/auth"
	_ "github.com/lon9/minerva/sdk/go/operator"
	_ "github.com/lon9/minerva/sdk/go/platformadmin"
)

func main() {}
GO

# A separate module cache: this version does not exist yet and must not be left in the real one.
export GOWORK=off GOFLAGS=-mod=mod GOMODCACHE="$work/modcache"
export GOPRIVATE='github.com/lon9/*'
export GIT_CONFIG_COUNT=1
export GIT_CONFIG_KEY_0="url.file://$work/repo.insteadOf"
export GIT_CONFIG_VALUE_0=https://github.com/lon9/minerva

go get "github.com/lon9/minerva/sdk/go@$version"
go build -p 2 .
go list -m github.com/lon9/minerva/sdk/go github.com/lon9/minerva/proto/paas
echo "OK: sdk/go $version installs and builds from outside the repository"
