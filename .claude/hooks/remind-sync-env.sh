#!/usr/bin/env bash
# PostToolUse(Edit|Write|MultiEdit) hook: after .env.example changes, tell the agent to
# apply the same change to the gitignored .env (skill: sync-env-example).
set -euo pipefail

file_path=$(jq -r '.tool_input.file_path // empty')

if [[ "$(basename "$file_path")" != ".env.example" ]]; then
  exit 0
fi

jq -n '{hookSpecificOutput: {hookEventName: "PostToolUse", additionalContext: ".env.example was modified. Before finishing, invoke the sync-env-example skill and apply the same change to the local .env (key names only; keep existing values; never print secrets)."}}'
