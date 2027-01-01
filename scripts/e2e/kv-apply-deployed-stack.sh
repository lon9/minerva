#!/usr/bin/env bash
# Drives `minerva apply|plan|export` with a KVStore on the *deployed* Kind stack: create ->
# idempotent re-plan -> display-name update -> plan change (warns the store is emptied) -> prune.
# `minerva export` is not covered: it fails on a Project that has not enabled every service it lists.
# Complements kv-deployed-stack.sh (the kv CLI itself).
#
# Prereqs: as kv-deployed-stack.sh (stack up with kv-admin, port-forwards, logged-in profile).
# Usage: scripts/e2e/kv-apply-deployed-stack.sh [profile]   (default: kind)
set -euo pipefail
cd "$(dirname "$0")/../.."

PROFILE="${1:-kind}"
M="${MINERVA_BIN:-tmp/minerva}"
mn() { "$M" --profile "$PROFILE" "$@"; }
step() { printf '\n== %s\n' "$*"; }
fail() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }

[ -x "$M" ] || { mkdir -p tmp && go build -o "$M" ./cli/cmd/minerva; }

PROJECT="kv-apply-$(date +%s)"
ENVIRONMENT="e2e"
DIR="$(mktemp -d)"
MANAGER="kv-apply-e2e"

step "preflight"
curl -s -o /dev/null --max-time 3 http://127.0.0.1:8000/ || fail "8000 is not forwarded (deploy/dev/cluster/stack.sh forward)"
ORG="$(mn projects list -o json | python3 -c 'import json,sys; d=json.load(sys.stdin); d=d if isinstance(d,list) else d.get("projects",[]); print(next(p["organizationId"] for p in d))')"

cleanup() {
  set +e
  mn kv delete sessions --project "$PROJECT" --environment "$ENVIRONMENT" --yes >/dev/null 2>&1
  mn projects delete "$PROJECT" --yes >/dev/null 2>&1
  rm -rf "$DIR"
}
trap cleanup EXIT

step "create Project + Environment, enable kv"
mn projects create --name "$PROJECT" --organization "$ORG" >/dev/null
mn projects services enable kv --project "$PROJECT" --wait >/dev/null
mn projects environments create --name "$ENVIRONMENT" --project "$PROJECT" >/dev/null

manifest() { # manifest <displayName> <plan>
  cat > "$DIR/kv.yaml" <<YAML
apiVersion: minerva.dev/v1
kind: KVStore
metadata:
  name: sessions
  project: $PROJECT
  environment: $ENVIRONMENT
spec:
  displayName: $1
  plan: $2
  evictionPolicy: KV_EVICTION_POLICY_ALLKEYS_LRU
YAML
}
apply() { mn apply -f "$DIR/kv.yaml" --manager "$MANAGER" --yes "$@"; }
plan() { mn plan -f "$DIR/kv.yaml" --manager "$MANAGER" "$@"; }
get_json() { mn kv get sessions --project "$PROJECT" --environment "$ENVIRONMENT" -o json; }

step "apply creates the KVStore (retry while the Environment Namespace is prepared)"
manifest Sessions KV_PLAN_NANO
for _ in $(seq 1 30); do
  if apply >tmp/kv-apply.out 2>&1; then break; fi
  grep -qi "unavailable\|not ready\|preparing" tmp/kv-apply.out || { cat tmp/kv-apply.out >&2; fail "apply failed"; }
  sleep 5
done
get_json | grep -qi 'nano' || fail "store was not created as nano"

step "re-plan is empty"
plan >tmp/kv-plan.out 2>&1 || { cat tmp/kv-plan.out >&2; fail "plan failed"; }
cat tmp/kv-plan.out
if grep -Eq 'to create|to update|to replace' tmp/kv-plan.out && ! grep -Eq '0 to create, 0 to update' tmp/kv-plan.out; then
  fail "second plan is not empty"
fi

step "display-name update"
manifest "Sessions v2" KV_PLAN_NANO
apply >/dev/null
get_json | grep -q 'Sessions v2' || fail "display name did not change"

step "plan change warns that the store is emptied"
manifest "Sessions v2" KV_PLAN_SMALL
plan 2>&1 | tee tmp/kv-plan.out
grep -qi 'empt' tmp/kv-plan.out || fail "no warning that the plan change empties the store"
apply >/dev/null
get_json | grep -qi 'small' || fail "plan did not change"

step "prune removes a marked KVStore the manifest no longer declares"
# Prune only looks at Environments the manifest declares a resource in, so keep one KVStore.
cat > "$DIR/keep.yaml" <<YAML
apiVersion: minerva.dev/v1
kind: KVStore
metadata:
  name: keep
  project: $PROJECT
  environment: $ENVIRONMENT
spec:
  plan: KV_PLAN_NANO
YAML
printf 'sessions\n' | mn apply -f "$DIR/keep.yaml" --manager "$MANAGER" --prune --force-prune --yes >tmp/kv-prune.out 2>&1 || { cat tmp/kv-prune.out >&2; fail "prune failed"; }
cat tmp/kv-prune.out
for _ in $(seq 1 30); do
  mn kv get sessions --project "$PROJECT" --environment "$ENVIRONMENT" >/dev/null 2>&1 || { echo "pruned"; exit 0; }
  sleep 3
done
fail "KVStore still present after prune"
