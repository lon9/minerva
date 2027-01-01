---
name: serialize-go-builds
description: "Use whenever two or more Go builds (go build, go vet, go test, go run) are about to run at the same time — two or more packages/binaries/services in one command or loop, parallel tool calls or subagents, several terminals, air + goreman, make dev, go test alongside another build — or when a whole-module ./... run was explicitly requested (normally blocked by the project hook); also when memory runs out, WSL2 becomes unstable, or the OOM killer fires. Serialize the builds with flock, cap parallelism, shrink the binaries, and narrow what triggers rebuilds"
metadata:
  version: "1.0.0"
  source: local-git-analysis
---

# Serialize concurrent Go builds to avoid memory exhaustion

> **Exception: envtest tests.** Tests that start `kube-apiserver`/`etcd` (`KUBEBUILDER_ASSETS`:
> `services/orchestrator`, `apis/paas/v1beta1`, `e2e/`) must NOT be wrapped in `flock`: the
> orphaned apiserver keeps the lock fd and blocks every later build. See `envtest-no-flock-orphan-lock`.

`go build` of a large module peaks at several GB (compile + link). minerva runs
~25 services under `make dev` (goreman → one `air` per service). When a shared
package changes, every air instance rebuilds at the same moment, the peaks add
up, and the host swaps or OOM-kills. The fix applied in `.air/*.toml`
has three parts.

## 1. Serialize builds with `flock` (the main fix)

Wrap every build command in a shared lock file so only one `go build` runs at
a time; the others wait instead of competing for RAM:

```toml
[build]
  cmd = "mkdir -p tmp && flock tmp/air-build.lock go build -ldflags='-s -w' -o ./tmp/<svc>/main ./cmd/<svc>"
```

Rules:

- **One lock path for all services** (`tmp/air-build.lock`, relative to the
  repo root, which air uses as cwd). Different lock files do not serialize.
- `mkdir -p tmp` first: `flock` creates the lock file but not its directory.
- `flock` blocks by default — keep it that way. Do not add `-n`/`-w`, or
  builds get skipped/fail instead of queueing.
- The lock is released when the `go build` process exits, including on kill,
  so a crashed build cannot leave it stuck.
- The Go build cache is shared, so queued builds after the first are mostly
  cache hits; serializing costs little wall-clock time.
- Same idea outside air: in scripts/Makefiles that build many binaries use
  `flock tmp/build.lock go build ...`, or run the loop sequentially
  (`for s in ...; do go build ...; done`, or `xargs -P1`). One
  `go build ./cmd/a ./cmd/b ...` is also fine — a single go process bounds its
  own parallelism.
- **Never nest the lock.** `flock` is not re-entrant: a process that already
  runs under `tmp/air-build.lock` and starts another `flock tmp/air-build.lock`
  waits on its own parent forever. `deploy/dev/cluster/stack.sh` (and any script
  that already takes the lock internally for `make image-*` / `go run
  ./scripts/...`) must therefore be run directly, not wrapped in `flock`. Check
  with `grep -n flock <script>` before wrapping a script. If it hangs anyway,
  look for an orphaned `flock tmp/air-build.lock ...` (`ps`, `fuser
  tmp/air-build.lock`), and avoid `pkill -f` — its pattern also matches your
  own shell; kill by PID.

## 2. Shrink the link step

`-ldflags='-s -w'` strips the symbol table and DWARF, which lowers linker
memory and binary size. Use it for dev binaries (not when you need to attach
a debugger/delve).

## 3. Rebuild less often (narrow the triggers)

In each `.air/<svc>.toml`:

```toml
  include_ext = ["go"]
  exclude_dir = ["tmp", "node_modules", "web", "dist", ".git", "docs", "e2e",
                 "scripts", "deploy", "cli", "cli-operator", "config", "sdk"]
  exclude_regex = ["_test.go"]
  delay = 300
```

- Exclude every directory that holds no code the service imports (web
  consoles, docs, e2e, CLI, SDK).
- Exclude `_test.go` so test edits never rebuild.
- Keep a `delay` so bursts of saves coalesce into one build.

## Builds for tests (`go test`)

The air `flock` only covers air's own `go build`. `go test` is a separate
process, so it is **not** serialized unless you wrap it. Each test package is
compiled and linked into its own test binary, so `go test ./...` has the same
memory peaks.

- Alone: a single `go test` bounds its own parallelism; cap it with
  `go test -p N ./...` if memory is tight. (`-p 3` in AGENTS.md for `./db/...`
  is for container load, not memory.)
- **While `make dev` is running**, or when several `go test` runs start in
  parallel (multiple terminals/agents), reuse the same lock so they queue
  behind air's builds:
  `flock tmp/air-build.lock go test ./pkg/...`
  This holds the lock for the whole test run, so air rebuilds wait until it
  finishes. To lock only the compile step, build the test binary under the
  lock and run it outside:
  `flock tmp/air-build.lock go test -c -o tmp/x.test ./pkg/foo && ./tmp/x.test`
  (per-package; use for a few packages, not `./...`).
- Docker-backed tiers (`db/...`, `e2e/...`) need `-p 3` for container reasons
  as well; combine: `flock tmp/air-build.lock go test -p 3 ./db/...`.

## Whole-module builds are blocked for agents

`go build ./...`, `go vet ./...` and `go test ./...` compile every package
(~25 services) and can run for 10+ minutes with multi-GB peaks even when
nothing else is running. The project hook
`.claude/hooks/block-whole-module-go.sh` rejects them, so scope the command to
what you changed and leave full verification to CI:

- `go build ./services/<svc>/... ./cmd/<svc>`, `go vet ./pkg/<pkg>/...`,
  `go test ./pkg/<pkg>/ -run TestName`.
- Several scoped builds at once still need the shared lock
  (`flock tmp/air-build.lock go build ...`, `mkdir -p tmp` first).
- Only when the user explicitly asks for a whole-module run, prefix the command
  with `ALLOW_WHOLE_MODULE_GO=1`, take the lock
  (`ALLOW_WHOLE_MODULE_GO=1 flock tmp/air-build.lock go build -p 2 ./...`),
  run it in the background (`run_in_background`, it can exceed the 10-minute
  foreground timeout), and do not start a second one while it runs.
- Humans can still use `make build` / `make test-go`; the hook only inspects
  literal `go ... ./...` commands.

## When adding a new service

Copy an existing `.air/*.toml` unchanged except for the service name/paths so
the `flock tmp/air-build.lock` prefix, ldflags and exclude lists come along.
A new `.air` file without the `flock` prefix reintroduces the problem for the
whole `make dev` stack.

## Further mitigations if it is still too heavy

Only after the above, and measure first:

- `GOMAXPROCS=N` / `go build -p N` to cap compile parallelism per build.
- `GOMEMLIMIT` / `GOGC` only affect the go tool's own heap, not the compiler
  subprocesses — low value here.
- Start fewer services (`make dev` vs. opt-in `FEATURES=audit`, `FEATURES=pubsub`).
- On WSL2, raise the memory cap in `%UserProfile%\.wslconfig` (`memory=`,
  `swap=`) — the VM limit, not the Linux host, is usually what is exhausted.

## Verify

```sh
grep -L 'flock tmp/air-build.lock' .air/*.toml   # must print nothing
```

During a forced rebuild (touch a shared package, e.g. `pkg/authz/*.go`),
`free -m` and `ps aux | grep -E '[c]ompile|[l]ink'` should show a single build
in flight and no swap spike.
