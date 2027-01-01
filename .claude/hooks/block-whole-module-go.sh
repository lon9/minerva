#!/usr/bin/env bash
# PreToolUse(Bash) hook: reject whole-module `go build|vet|test|install ./...`.
# Compiling ~25 services peaks at several GB and destabilises WSL2; scope the
# command to the packages you changed instead. Escape hatch (explicit user
# approval only): prefix the command with ALLOW_WHOLE_MODULE_GO=1.
set -euo pipefail

command=$(jq -r '.tool_input.command // empty')

if [[ "$command" == *ALLOW_WHOLE_MODULE_GO=1* ]]; then
  exit 0
fi

# `go <build|vet|test|install>` whose arguments include a bare `./...` token.
pattern='(^|[;&|(]|[[:space:]])go[[:space:]]+(build|vet|test|install)([[:space:]]+[^;&|]*)?[[:space:]]\./\.\.\.([[:space:]]|$|[;&|)])'
if [[ "$command" =~ $pattern ]]; then
  cat >&2 <<'MSG'
Whole-module Go build/vet/test (`./...`) is blocked in this repo: it compiles every
service and can exhaust memory under WSL2.

Scope it to what you changed, e.g.
  go build ./services/<svc>/... ./cmd/<svc>
  go vet   ./pkg/<pkg>/...
  go test  ./pkg/<pkg>/ -run TestName
Full verification is CI's job. If the user explicitly asked for a whole-module run,
prefix the command with ALLOW_WHOLE_MODULE_GO=1 (and see the serialize-go-builds skill).
MSG
  exit 2
fi
exit 0
