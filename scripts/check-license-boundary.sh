#!/usr/bin/env bash
# Fails if an Apache-2.0 directory (see LICENSING.md) imports an AGPL package of this repo.
set -euo pipefail
cd "$(dirname "$0")/.."

apache=(./cli/... ./pkg/auditarchive/... ./pkg/natsinbox/...)
allowed='^github.com/lon9/minerva/(cli|sdk/go|proto/paas|pkg/auditarchive|pkg/natsinbox)(/|$)'
fail=0
for pkg in $(go list -deps "${apache[@]}" | grep '^github.com/lon9/minerva' | sort -u); do
  if ! [[ $pkg =~ $allowed ]]; then
    echo "Apache-2.0 code depends on AGPL package: $pkg" >&2
    fail=1
  fi
done
# Separate Apache-2.0 modules must not depend on the root module either.
for mod in sdk/go proto/paas; do
  if (cd "$mod" && go list -deps ./... | grep '^github.com/lon9/minerva' | grep -v -E 'github.com/lon9/minerva/(sdk/go|proto/paas)(/|$)'); then
    echo "$mod depends on AGPL packages" >&2
    fail=1
  fi
done
# apps/ is Apache-2.0 sample-like code: it builds on the SDK and nothing else of this repo.
if (cd apps/agent-orchestrator && go list -deps ./... | grep '^github.com/lon9/minerva' | grep -v -E 'github.com/lon9/minerva/(apps/agent-orchestrator|sdk/go|proto/paas)(/|$)'); then
  echo "apps/agent-orchestrator depends on AGPL packages" >&2
  fail=1
fi
exit $fail
