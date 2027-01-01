#!/usr/bin/env bash
# `make doctor`: checks the local development environment and prints what is wrong and how to
# fix it. Read-only; never prints secret values (.env is compared by key name only).
#
# Exit status is non-zero only for a missing/too-old tool every workflow needs (go, pnpm, node).
# Everything else (Docker, kind, forwards, optional tools) is a warning because it matters only
# for the tier or stack you are about to use.
set -uo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

fails=0
warns=0
ok()      { printf '  \033[32mok\033[0m    %s\n' "$*"; }
warning() { printf '  \033[33mwarn\033[0m  %s\n' "$*"; warns=$((warns + 1)); }
bad()     { printf '  \033[31mFAIL\033[0m  %s\n' "$*"; fails=$((fails + 1)); }
section() { printf '\n\033[1m%s\033[0m\n' "$*"; }

# version_ge A B: true when A >= B (dotted versions).
version_ge() { [ "$(printf '%s\n%s\n' "$2" "$1" | sort -V | head -n1)" = "$2" ]; }
have() { command -v "$1" >/dev/null 2>&1; }
listening() { timeout 2 bash -c "</dev/tcp/127.0.0.1/$1" >/dev/null 2>&1; }

section "Required tools"
if have go; then
  want=$(awk '/^go [0-9]/ {print $2; exit}' go.mod)
  got=$(go env GOVERSION 2>/dev/null | sed 's/^go//')
  if version_ge "$got" "$want"; then ok "go $got (go.mod wants $want)"
  else bad "go $got is older than go.mod's $want (mise install go)"; fi
else
  bad "go not found"
fi

if have pnpm; then
  want=$(sed -n 's/.*"packageManager": *"pnpm@\([^"]*\)".*/\1/p' package.json)
  got=$(pnpm --version 2>/dev/null)
  if [ "$got" = "$want" ]; then ok "pnpm $got"
  else warning "pnpm $got, package.json pins $want (mise install pnpm, or npm install -g pnpm@$want)"; fi
else
  bad "pnpm not found"
fi

if have node; then
  want=$(sed -n 's/^ *NODE_VERSION: *"\([0-9]*\)".*/\1/p' .github/workflows/ci.yml | head -n1)
  got=$(node --version | sed 's/^v//')
  if [ "${got%%.*}" -ge "${want:-0}" ]; then ok "node $got (CI uses $want)"
  else warning "node $got is older than CI's $want"; fi
else
  bad "node not found"
fi

section "Optional tools"
# Runs the version command: a version-manager shim is on PATH even when it has nothing to run.
check_tool() { # name, purpose, version arguments...
  local name=$1 purpose=$2
  shift 2
  if ! have "$name"; then warning "$name not found - needed for $purpose"
  elif timeout 20 "$name" "$@" >/dev/null 2>&1; then ok "$name"
  else warning "$name does not run ('$name $*' failed; try mise install) - needed for $purpose"; fi
}
check_tool docker        "db/..., e2e/... tests, make dev-up, kind" --version
check_tool golangci-lint "make lint" --version
check_tool buf           "editing proto/paas/**/*.proto" --version
check_tool kind          "the kind dev stack (make dev-cluster-up)" version
check_tool helm          "the kind dev stack" version --short
check_tool kubectl       "the kind dev stack" version --client
check_tool goreman       "make dev" version
check_tool air           "make dev" -v
check_tool traefik       "make dev" version

section "Docker"
docker_ok=0
if have docker; then
  if timeout 10 docker ps -q >/dev/null 2>&1; then
    docker_ok=1
    ok "docker daemon reachable"
    printf '        note: this does not prove containers can publish ports; if db/... tests hit\n'
    printf '        "connection refused", run `go test ./db/cache/...` once (AGENTS.md).\n'
  else
    warning "docker is installed but the daemon is unreachable (WSL2: re-enable Docker Desktop's WSL integration)"
  fi
else
  warning "docker not found: db/..., e2e/... and kind are unavailable (WSL2: enable Docker Desktop's WSL integration)"
fi

section "Git hooks"
if [ "$(git config core.hooksPath 2>/dev/null || true)" = ".githooks" ]; then
  ok "core.hooksPath = .githooks (auto sign-off, gofmt check)"
else
  warning "repo git hooks are not enabled: commits will not be auto signed-off for DCO (make hooks)"
fi

section ".env"
if [ ! -f .env ]; then
  warning ".env missing (cp .env.example .env, then fill in the login provider and master key)"
elif [ ! -f .env.example ]; then
  warning ".env.example missing"
else
  missing=$(comm -23 \
    <(grep -oE '^[A-Z][A-Z0-9_]*=' .env.example | tr -d '=' | sort -u) \
    <(grep -oE '^(export +)?[A-Z][A-Z0-9_]*=' .env | sed 's/^export *//' | tr -d '=' | sort -u))
  if [ -z "$missing" ]; then
    ok ".env defines every key in .env.example"
  else
    count=$(printf '%s\n' "$missing" | wc -l)
    warning "$count key(s) in .env.example are absent from .env (sync-env-example skill):"
    printf '%s\n' "$missing" | head -n 10 | sed 's/^/          /'
    [ "$count" -gt 10 ] && printf '          ... and %s more\n' $((count - 10))
  fi
fi

section "kind dev stack"
cluster=${DEV_CLUSTER_NAME:-minerva-dev}
if [ "$docker_ok" -eq 1 ] && have kind; then
  if kind get clusters 2>/dev/null | grep -qx "$cluster"; then
    ok "kind cluster $cluster exists"
    ctx=$(kubectl config current-context 2>/dev/null || true)
    if [ "$ctx" = "kind-$cluster" ]; then ok "kubectl context $ctx"
    else warning "kubectl context is '${ctx:-none}', expected kind-$cluster (kubectl config use-context kind-$cluster)"; fi
    for p in 8000 8001 4444; do
      if listening "$p"; then ok "port-forward :$p listening"
      else warning ":$p not listening (make dev-stack-forward)"; fi
    done
  else
    ok "no kind cluster named $cluster (fine unless you plan to use the kind stack)"
  fi
else
  ok "skipped (needs a reachable docker daemon and kind)"
fi

printf '\n'
if [ "$fails" -gt 0 ]; then
  printf '\033[31m%d failure(s)\033[0m, %d warning(s)\n' "$fails" "$warns"
  exit 1
fi
printf '\033[32mno failures\033[0m, %d warning(s)\n' "$warns"
