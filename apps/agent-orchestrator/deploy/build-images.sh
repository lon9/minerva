#!/usr/bin/env bash
# Builds the Application and workspace images in a Project's Registry. The Environment needs a
# workload already (its Namespace is made with the first one), so create the Application first.
#
#   deploy/build-images.sh --project PROJECT --environment ENV [--profile PROFILE] [--claude]
#
# --claude builds the Application image with the claude program instead (README.md), under a name
# of its own.
set -euo pipefail

root=$(cd "$(dirname "$0")/../../.." && pwd)
profile=() project="" environment="" app=app
while [ $# -gt 0 ]; do
  case "$1" in
    --profile) profile=(--profile "$2"); shift 2 ;;
    --project) project=$2; shift 2 ;;
    --environment) environment=$2; shift 2 ;;
    --claude) app=claude; shift ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done
[ -n "$project" ] && [ -n "$environment" ] || { echo "--project and --environment are required" >&2; exit 2; }

ctx=$(mktemp -d)
trap 'rm -rf "$ctx"' EXIT
mkdir "$ctx/$app" "$ctx/workspace"
# Only Go sources and module files, so that a key or .env left in these directories is not
# uploaded to the Build.
(cd "$root" && git ls-files -co --exclude-standard -z -- \
  ':(glob)proto/paas/**/*.go' ':(glob)proto/paas/**/go.[ms]??' \
  ':(glob)sdk/go/**/*.go' ':(glob)sdk/go/**/go.[ms]??' \
  ':(glob)apps/agent-orchestrator/**/*.go' ':(glob)apps/agent-orchestrator/**/go.[ms]??' |
  tar --null -T - -cf -) | tar -xf - -C "$ctx/$app"
cp "$root/apps/agent-orchestrator/deploy/$app.Dockerfile" "$ctx/$app/Dockerfile"
cp "$root/apps/agent-orchestrator/deploy/workspace.Dockerfile" "$ctx/workspace/Dockerfile"

for image in "$app" workspace; do
  minerva "${profile[@]}" builds trigger --project "$project" --environment "$environment" \
    --builder buildkit --upload-dir "$ctx/$image" --repository "agent-orchestrator-$image" --wait
done
