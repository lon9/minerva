#!/usr/bin/env bash
# PreToolUse(Edit|Write|MultiEdit) hook: reject edits to non-test Go files under pkg/
# while air is running. Every air instance watches pkg/ (shared by ~all services), so
# one edit rebuilds every service at once and pushes WSL2 into swap. Ask the user to
# stop the servers first. Escape hatch (explicit user approval only): create the marker
# file tmp/allow-pkg-edit-with-air.
set -euo pipefail

file=$(jq -r '.tool_input.file_path // empty')
root=${CLAUDE_PROJECT_DIR:-$(pwd)}

case "$file" in
  "$root"/pkg/*.go | "$root"/pkg/*/*.go) ;;
  *) exit 0 ;;
esac
# air ignores _test.go (exclude_regex), so test edits cannot trigger rebuilds.
[[ "$file" == *_test.go ]] && exit 0
[[ -e "$root/tmp/allow-pkg-edit-with-air" ]] && exit 0

if pgrep -f '(^|/)air -c \.air/' >/dev/null; then
  cat >&2 <<MSG
Editing $file is blocked: air is running, and pkg/ is shared by nearly every service,
so this edit would rebuild all of them at once and push WSL2 into swap.

Ask the user to stop the dev servers (e.g. Ctrl-C the 'make dev' / goreman session, or
'pkill -x air'), then retry. Do NOT stop them yourself. If the user explicitly wants to
edit anyway, they can 'touch tmp/allow-pkg-edit-with-air' (remove it afterwards).
MSG
  exit 2
fi
exit 0
