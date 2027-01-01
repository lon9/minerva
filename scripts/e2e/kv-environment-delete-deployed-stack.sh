#!/usr/bin/env bash
# Environment deletion on the *deployed* Kind stack: a KVStore must be removed (CRD gone) and its
# quota units returned when its Environment is deleted (kv-admin OnEnvironmentDeleted, hooked by the
# Project Service). The KVStore is deliberately NOT deleted by hand.
#
# Prereqs: same as kv-deployed-stack.sh, plus kubectl access to the Kind cluster.
# Usage: scripts/e2e/kv-environment-delete-deployed-stack.sh [profile]   (default: kind)
set -euo pipefail
cd "$(dirname "$0")/../.."

PROFILE="${1:-kind}"
CTX="${KUBE_CONTEXT:-kind-minerva-dev}"
M="${MINERVA_BIN:-tmp/minerva}"
mn() { "$M" --profile "$PROFILE" "$@"; }
step() { printf '\n== %s\n' "$*"; }
fail() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }

[ -x "$M" ] || { mkdir -p tmp && go build -o "$M" ./cli/cmd/minerva; }

PROJECT="kv-envdel-$(date +%s)"
ENVIRONMENT="e2e"
STORE="e2e"

curl -s -o /dev/null --max-time 3 http://127.0.0.1:8000/ || fail "8000 is not forwarded (deploy/dev/cluster/stack.sh forward)"
ORG="$(mn projects list -o json | python3 -c 'import json,sys; d=json.load(sys.stdin); d=d if isinstance(d,list) else d.get("projects",[]); print(next(p["organizationId"] for p in d))')"

cleanup() { set +e; mn projects delete "$PROJECT" --yes >/dev/null 2>&1; }
trap cleanup EXIT

wait_for() { # wait_for <description> <command...>
  local what="$1"; shift
  for _ in $(seq 1 60); do "$@" && return 0; sleep 3; done
  fail "never reached: $what"
}

step "create Project + Environment, enable kv, create a nano KVStore"
mn projects create --name "$PROJECT" --organization "$ORG" >/dev/null
mn projects services enable kv --project "$PROJECT" --wait >/dev/null
mn projects environments create --name "$ENVIRONMENT" --project "$PROJECT" >/dev/null
for _ in $(seq 1 30); do
  if mn kv create --name "$STORE" --plan nano --wait --wait-timeout 5m --project "$PROJECT" --environment "$ENVIRONMENT" >/dev/null 2>tmp/kv-envdel.err; then break; fi
  grep -qi "unavailable\|not ready\|preparing" tmp/kv-envdel.err || { cat tmp/kv-envdel.err >&2; fail "create failed"; }
  sleep 5
done

PID="$(mn projects get "$PROJECT" -o json | python3 -c 'import json,sys; d=json.load(sys.stdin); d=d.get("project") or d; print(d.get("projectId") or d.get("id"))')"
kvs() { kubectl --context "$CTX" get kvstores -A -l "paas.dev/project-id=$PID" --no-headers 2>/dev/null; }
[ -n "$(kvs)" ] || fail "KVStore CRD was not created"

# `minerva projects quota` does not list kv, so read the reservation straight from the Project DB.
quota() {
  kubectl --context "$CTX" -n postgres exec postgres-1 -c postgres -- \
    psql -U postgres -d project -tA -c "SELECT COALESCE(SUM(reserved),0) FROM project_quotas WHERE project_id='$PID' AND kind='kv'"
}

step "kv quota reserved before"
BEFORE="$(quota)"; echo "$BEFORE"
[ "$BEFORE" -gt 0 ] || fail "no kv quota was reserved on create"

step "delete the Environment (KVStore is left to the hook)"
mn projects environments delete "$ENVIRONMENT" --project "$PROJECT" --yes >/dev/null
none() { [ -z "$(kvs)" ]; }
wait_for "KVStore CRD removed" none

step "kv quota reserved after"
AFTER="$(quota)"
wait_zero() { AFTER="$(quota)"; [ "$AFTER" = "0" ]; }
wait_for "kv quota returned to 0" wait_zero
echo "$AFTER"

echo; echo "OK: Environment deletion removed the KVStore and returned its quota"
