#!/usr/bin/env bash
# Build the workspace development image (deploy/images/workspace-dev) in a Project's Registry.
#
#   scripts/workspace-dev/build-image.sh [--profile P] [--node|--python] --project PROJECT --environment ENV
#
# --node builds the Node/pnpm image (deploy/images/workspace-dev-node, repository wsdev-node) and
# --python the Python/uv image (deploy/images/workspace-dev-python, repository wsdev-python)
# instead of the Go image.
#
# The Build context is a temporary directory holding the Dockerfile and the go.mod/go.sum files
# only, so the image changes when dependencies change and not on every source edit. On success the
# image reference by digest is printed, ready for `minerva workspaces create --image`.
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
profile=() project="" environment="" repository="" flavor=go
while [ $# -gt 0 ]; do
  case "$1" in
    --profile) profile=(--profile "$2"); shift 2 ;;
    --project) project=$2; shift 2 ;;
    --environment) environment=$2; shift 2 ;;
    --repository) repository=$2; shift 2 ;;
    --node) flavor=node; shift ;;
    --python) flavor=python; shift ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done
[ -n "$project" ] && [ -n "$environment" ] || { echo "--project and --environment are required" >&2; exit 2; }

ctx=$(mktemp -d)
trap 'rm -rf "$ctx"' EXIT
if [ "$flavor" = node ]; then
  : "${repository:=wsdev-node}"
  cp "$root/deploy/images/workspace-dev-node/Dockerfile" "$ctx/Dockerfile"
  files="package.json pnpm-lock.yaml pnpm-workspace.yaml"
  for d in $(sed -n 's/^ *- *"\(.*\)"$/\1/p' "$root/pnpm-workspace.yaml"); do
    for m in "$root"/$d/package.json; do files="$files ${m#"$root"/}"; done
  done
elif [ "$flavor" = python ]; then
  : "${repository:=wsdev-python}"
  cp "$root/deploy/images/workspace-dev-python/Dockerfile" "$ctx/Dockerfile"
  files="sdk/python/pyproject.toml sdk/python/uv.lock"
else
  : "${repository:=wsdev}"
  cp "$root/deploy/images/workspace-dev/Dockerfile" "$ctx/Dockerfile"
  files="go.work go.work.sum go.mod go.sum proto/paas/go.mod proto/paas/go.sum sdk/go/go.mod sdk/go/go.sum apps/agent-orchestrator/go.mod apps/agent-orchestrator/go.sum"
fi
for f in $files; do
  mkdir -p "$ctx/$(dirname "$f")"
  cp "$root/$f" "$ctx/$f"
done

minerva "${profile[@]}" builds trigger --project "$project" --environment "$environment" \
  --builder buildkit --upload-dir "$ctx" --repository "$repository" --wait -o json
