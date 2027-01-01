#!/usr/bin/env bash
# Regenerates the SDK reference (docs/design/docs-portal-design.md 3.4) by running
# `go doc -all` over every sdk/go package, converting it to Markdown (scripts/godoc-to-md.awk), writing each package's output to
# web/packages/docs-content/generated/sdk/<package>.md. Run via `make docs`.
#
# Operator-facing packages (the operator facade and every *platform* client) go to generated/sdk-operator/
# so the tenant Web Console bundle never contains them.
#
# Sub-packages are discovered dynamically (not hardcoded) so a new sdk/go
# package needs no change to this script (docs-portal-implementation-todo.md
# Phase 4). sdk/go/internal/... is skipped: it is not importable outside
# this module and is not part of the SDK's public API.
set -euo pipefail

cd "$(dirname "$0")/.."

out_dir="web/packages/docs-content/generated/sdk"
operator_out_dir="web/packages/docs-content/generated/sdk-operator"
rm -rf "$out_dir" "$operator_out_dir"
mkdir -p "$out_dir" "$operator_out_dir"

while IFS= read -r dir; do
  rel="${dir#sdk/go}"
  rel="${rel#/}"
  if [[ "$rel" == internal || "$rel" == internal/* ]]; then
    continue
  fi
  name="${rel:-index}"
  name="${name//\//_}"
  target="$out_dir"
  if [[ "$name" == operator || "$name" == *platform* ]]; then
    target="$operator_out_dir"
  fi
  go doc -all "./$dir" | awk -f scripts/godoc-to-md.awk | cat -s > "$target/$name.md"
done < <(find sdk/go -name '*.go' ! -name '*_test.go' -exec dirname {} \; | sort -u)
