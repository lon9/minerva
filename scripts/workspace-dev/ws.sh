#!/usr/bin/env bash
# Run a scoped Go check of this repository in a minerva workspace and bring the result back.
#
#   ws.sh up   NAME   create the workspace, send the working tree, commit a baseline
#   ws.sh run  NAME -- COMMAND...   run COMMAND in /workspace/src (background, followed to the end)
#   ws.sh pull NAME   bring the changes made in the workspace back as a patch and apply it here
#   ws.sh down NAME   delete the workspace
#
# Settings (environment): WS_PROJECT, WS_ENVIRONMENT (required), WS_PROFILE, WS_IMAGE (required for
# up; the digest reference build-image.sh prints), WS_PLAN (default medium), WS_TTL (default 2h),
# WS_INCLUDE (space-separated paths to send; default "." = everything git knows) and
# WS_EXCLUDE (space-separated top-level paths left out of the upload; default "web docs"),
# WS_RUN_TIMEOUT (default 30m). WS_CREATE_ARGS adds flags to `workspaces create`, such as
# "--application pgtest:5432" to reach a Postgres Application of the Environment (ADR-0174).
#
# The workspace has no network and no credentials: the module cache is baked into the image. The
# source goes in as a tarball of the files git knows (tracked, plus untracked that are not
# ignored), so .env and other ignored files never leave this machine. A file is limited to 4 MiB,
# so the tarball is cut into pieces and checked by hash on arrival.
set -euo pipefail

: "${WS_PROJECT:?set WS_PROJECT}" "${WS_ENVIRONMENT:?set WS_ENVIRONMENT}"
profile=()
[ -n "${WS_PROFILE:-}" ] && profile=(--profile "$WS_PROFILE")
root=$(git rev-parse --show-toplevel)
piece_bytes=3500000
src=/workspace/src

mc() { minerva "${profile[@]}" "$@"; }
ws() { # ws SUBCOMMAND NAME ARGS...
  local sub=$1 name=$2; shift 2
  mc workspaces "$sub" "$name" --project "$WS_PROJECT" --environment "$WS_ENVIRONMENT" "$@"
}
# Run a shell snippet in the workspace; fails when the snippet fails.
sh_in() { ws exec "$1" --timeout "${2:-40s}" -- sh -c "$3"; }

cmd=${1:-}; name=${2:-}
[ -n "$cmd" ] && [ -n "$name" ] || { sed -n '2,8p' "$0" >&2; exit 2; }
shift 2

case "$cmd" in
up)
  : "${WS_IMAGE:?set WS_IMAGE to the image reference build-image.sh printed}"
  mc workspaces create --project "$WS_PROJECT" --environment "$WS_ENVIRONMENT" --name "$name" \
    --image "$WS_IMAGE" --plan "${WS_PLAN:-medium}" --ttl "${WS_TTL:-2h}" ${WS_CREATE_ARGS:-} --wait
  tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
  excludes=()
  for p in ${WS_EXCLUDE-web docs}; do excludes+=(":(exclude)$p"); done
  # -z lists survive any file name; a listed file deleted in the working tree is skipped by tar.
  (cd "$root" && git ls-files -z --cached --others --exclude-standard -- ${WS_INCLUDE:-.} "${excludes[@]}" \
     | tar --null -T - --ignore-failed-read -czf "$tmp/src.tgz" 2>/dev/null) || true
  want=$(sha256sum "$tmp/src.tgz" | cut -d' ' -f1)
  split -b "$piece_bytes" -d -a 3 "$tmp/src.tgz" "$tmp/piece."
  sh_in "$name" 20s "mkdir -p /workspace/parts $src"
  for f in "$tmp"/piece.*; do
    ws write "$name" "parts/$(basename "$f")" --file "$f" >/dev/null
  done
  sh_in "$name" 40s "cat /workspace/parts/piece.* | sha256sum | cut -d' ' -f1 | grep -qx $want" \
    || { echo "the source did not arrive intact (hash mismatch)" >&2; exit 1; }
  sh_in "$name" 40s "cat /workspace/parts/piece.* | tar -xzf - -C $src && rm -rf /workspace/parts"
  sh_in "$name" 40s "cd $src && git init -q && git add -A && git -c user.name=workspace -c user.email=workspace@localhost commit -qm baseline && git rev-parse --short HEAD"
  ;;
run)
  [ "${1:-}" = "--" ] && shift
  [ $# -gt 0 ] || { echo "run needs a command after --" >&2; exit 2; }
  # shellcheck disable=SC2016
  ws exec "$name" --timeout "${WS_RUN_TIMEOUT:-30m}" -- sh -c \
    'cd '"$src"' && export KUBEBUILDER_ASSETS="$(cat /opt/envtest.path 2>/dev/null)" && exec "$@"' sh "$@"
  ;;
pull)
  sh_in "$name" 40s "cd $src && git add -A && git diff --cached --binary HEAD > /workspace/out.patch && wc -c < /workspace/out.patch"
  out=$(mktemp); trap 'rm -f "$out"' EXIT
  ws read "$name" out.patch > "$out"
  if [ ! -s "$out" ]; then echo "no changes in the workspace"; exit 0; fi
  git -C "$root" apply --index "$out"
  git -C "$root" status --short
  ;;
down)
  ws delete "$name" --yes
  ;;
*)
  echo "unknown command: $cmd" >&2; exit 2 ;;
esac
