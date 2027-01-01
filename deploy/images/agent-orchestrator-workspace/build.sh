#!/usr/bin/env bash
# Builds the image of the Dockerfile beside this script.
#
#   deploy/images/agent-orchestrator-workspace/build.sh [TAG]
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../../.." && pwd)
tag=${1:-minerva-agent-workspace}

ctx=$(mktemp -d)
trap 'rm -rf "$ctx"' EXIT
# Only Go sources and module files, so that a key or .env left there is not put into the image.
(cd "$root" && git ls-files -co --exclude-standard -z -- \
  ':(glob)proto/paas/**/*.go' ':(glob)proto/paas/**/go.[ms]??' \
  ':(glob)sdk/go/**/*.go' ':(glob)sdk/go/**/go.[ms]??' \
  ':(glob)apps/agent-orchestrator/**/*.go' ':(glob)apps/agent-orchestrator/**/go.[ms]??' |
  tar --null -T - -cf -) | tar -xf - -C "$ctx"
docker build -t "$tag" -f "$here/Dockerfile" "$ctx"
