#!/usr/bin/env bash
# Drives the KV Service on the *deployed* Kind stack (deployed kv-admin + Orchestrator) through the
# minerva CLI: create -> Available -> connection -> credentials -> stop/start -> rotate -> delete.
# e2e/devcluster/kv_test.go runs the Reconciler in-process; this covers the real deployments.
#
# Prereqs: `make dev-stack-up` with kv-admin, the port-forwards (deploy/dev/cluster/stack.sh forward),
# and a logged-in CLI profile (minerva auth login --profile kind).
# Usage: scripts/e2e/kv-deployed-stack.sh [profile]   (default: kind)
set -euo pipefail
cd "$(dirname "$0")/../.."

PROFILE="${1:-kind}"
M="${MINERVA_BIN:-tmp/minerva}"
mn() { "$M" --profile "$PROFILE" "$@"; }
step() { printf '\n== %s\n' "$*"; }
fail() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }

[ -x "$M" ] || { mkdir -p tmp && go build -o "$M" ./cli/cmd/minerva; }

PROJECT="kv-e2e-$(date +%s)"
ENVIRONMENT="e2e"
STORE="e2e"

step "preflight: port-forward and login"
curl -s -o /dev/null --max-time 3 http://127.0.0.1:8000/ || fail "8000 is not forwarded (deploy/dev/cluster/stack.sh forward)"
ORG="$(mn projects list -o json | python3 -c 'import json,sys; d=json.load(sys.stdin); d=d if isinstance(d,list) else d.get("projects",[]); print(next(p["organizationId"] for p in d))')"
[ -n "$ORG" ] || fail "no organization found"

cleanup() {
  set +e
  mn kv delete "$STORE" --project "$PROJECT" --environment "$ENVIRONMENT" --yes >/dev/null 2>&1
  mn projects delete "$PROJECT" --yes >/dev/null 2>&1
}
trap cleanup EXIT

step "create Project + Environment, enable kv"
mn projects create --name "$PROJECT" --organization "$ORG" >/dev/null
mn projects services enable kv --project "$PROJECT" --wait >/dev/null
mn projects environments create --name "$ENVIRONMENT" --project "$PROJECT" >/dev/null

kv() { mn kv "$@" --project "$PROJECT" --environment "$ENVIRONMENT"; }
available() { kv get "$STORE" -o json | grep -qi 'AVAILABLE\|READY'; }
wait_for() { # wait_for <description> <command...>
  local what="$1"; shift
  for _ in $(seq 1 60); do "$@" && return 0; sleep 3; done
  fail "never reached: $what"
}
stopped() { kv get "$STORE" -o json | grep -qi 'STOPPED'; }
gone() { ! kv get "$STORE" >/dev/null 2>&1; }
password() { kv credentials read "$STORE" -o json | python3 -c 'import json,sys; print(json.load(sys.stdin).get("password",""))'; }

step "create (nano) and wait for Available"
# The Environment Namespace is prepared asynchronously; retry create until it is ready.
for _ in $(seq 1 30); do
  if kv create --name "$STORE" --plan nano --wait --wait-timeout 5m >/dev/null 2>tmp/kv-e2e.err; then break; fi
  grep -qi "unavailable\|not ready\|preparing" tmp/kv-e2e.err || { cat tmp/kv-e2e.err >&2; fail "create failed"; }
  sleep 5
done
available || fail "store is not available"

step "connection info has no password"
CONN="$(kv connection "$STORE")"
echo "$CONN"
echo "$CONN" | grep -qi 'password=\|://app:' && fail "connection info leaked a password"

step "credentials read returns a password"
PW1="$(password)"
[ -n "$PW1" ] || fail "empty password"

step "stop -> stopped, start -> available"
kv stop "$STORE" --yes >/dev/null
wait_for STOPPED stopped
kv start "$STORE" >/dev/null
wait_for AVAILABLE available

step "rotate credentials changes the password and the store comes back"
kv credentials rotate "$STORE" --yes >/dev/null
wait_for AVAILABLE available
PW2="$(password)"
[ -n "$PW2" ] && [ "$PW1" != "$PW2" ] || fail "password did not change"

step "delete removes the store"
kv delete "$STORE" --yes >/dev/null
wait_for "store deleted" gone

echo; echo "OK: KV lifecycle works on the deployed stack"
