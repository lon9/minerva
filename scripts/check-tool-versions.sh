#!/usr/bin/env bash
# Fails when the versions pinned in mise.toml drift from the ones CI, go.mod and package.json use,
# so a local install always matches what CI runs. Read-only and does not need mise; run from anywhere.
#
#   go      == go.mod's `go` line == CI's GO_VERSION
#   node    has CI's NODE_VERSION as its major
#   buf     == CI's BUF_VERSION
#   helm    == CI's HELM_VERSION
#   pnpm    == CI's PNPM_VERSION == package.json's packageManager
#   golangci-lint == every `version: vX.Y.Z` in ci.yml
#   Go tools      == the `go install ...@vX.Y.Z` lines in ci.yml
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

ci=.github/workflows/ci.yml
status=0

mise_version() { sed -n "s|^\"\{0,1\}$1\"\{0,1\} *= *\"\([^\"]*\)\".*|\1|p" mise.toml; }
# Every distinct match, so two CI jobs that disagree with each other fail the comparison too.
ci_install() { grep -o "$1@v[0-9][0-9.]*" "$ci" | sed 's/.*@v//' | sort -u; }
ci_env() { sed -n "s/^ *$1: *\"\\([^\"]*\\)\".*/\\1/p" "$ci" | head -n1; }

expect() { # label, pinned, wanted, source
  if [ -z "$2" ] || [ -z "$3" ]; then
    echo "FAIL $1: could not read the version (pinned='$2', $4='$3')"; status=1
  elif [ "$2" != "$3" ]; then
    echo "FAIL $1: mise.toml has $2 but $4 has $3"; status=1
  else
    echo "ok   $1 $2"
  fi
}

expect_mise() { # tool key in mise.toml, wanted, source
  expect "$1" "$(mise_version "$1")" "$2" "$3"
}

expect_mise go "$(awk '/^go [0-9]/ {print $2; exit}' go.mod)" "go.mod"
expect_mise go "$(ci_env GO_VERSION)" "ci.yml GO_VERSION"

node=$(mise_version node)
expect "node (major)" "${node%%.*}" "$(ci_env NODE_VERSION)" "ci.yml NODE_VERSION"

expect_mise buf "$(ci_env BUF_VERSION)" "ci.yml BUF_VERSION"
expect_mise helm "$(ci_env HELM_VERSION)" "ci.yml HELM_VERSION"

expect_mise pnpm "$(ci_env PNPM_VERSION)" "ci.yml PNPM_VERSION"
expect_mise pnpm "$(sed -n 's/.*"packageManager": *"pnpm@\([^"]*\)".*/\1/p' package.json)" "package.json"
expect_mise golangci-lint \
  "$(sed -n 's/^ *version: *v\([0-9][0-9.]*\).*/\1/p' "$ci" | sort -u)" "ci.yml golangci-lint-action"
expect_mise actionlint "$(ci_install actionlint/cmd/actionlint)" "ci.yml go install"
for module in \
  go:golang.org/x/vuln/cmd/govulncheck \
  go:google.golang.org/protobuf/cmd/protoc-gen-go \
  go:google.golang.org/grpc/cmd/protoc-gen-go-grpc \
  go:connectrpc.com/connect/v2/cmd/protoc-gen-connect-go \
  go:github.com/pseudomuto/protoc-gen-doc/cmd/protoc-gen-doc; do
  expect_mise "$module" "$(ci_install "${module#go:}")" "ci.yml go install"
done

exit "$status"
