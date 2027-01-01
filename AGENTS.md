# AGENTS.md

Guidance for AI coding agents working in this repository.

## Project overview

minerva is a Go + gRPC control-plane for a Kubernetes-based PaaS, made up of
independent services communicating over gRPC. `docs/architecture/control-plane-architecture.md`
is the overall design. Each service has its own design doc and phased
implementation checklist under `docs/` (check the relevant `*-implementation-todo.md`
for what's done vs. pending before starting new work in that service). Architecture
decisions are recorded as ADRs in `docs/adr/` (see `docs/adr/README.md` for the
index); check there before revisiting a decision that looks arbitrary.

## Compatibility policy (pre-release)

minerva is **not released yet**. There are no production users, no deployed
data, and no external API consumers that compatibility is promised to (the Go
SDK is published as v0.x, ADR-0192). Backward compatibility is **not a
requirement**; breaking changes are explicitly allowed and preferred over
compatibility shims.

- Change or remove APIs, proto fields/messages/RPCs, DB schema, CRDs, and
  config formats directly. Do not keep the old form alongside the new one.
- Do not add deprecated aliases, fallbacks, feature flags, dual-read/dual-write,
  or "legacy" code paths solely for compatibility.
- Proto: renumber/remove fields freely; no `reserved` entries needed and
  `buf breaking` is not a gate. Just run `buf generate` afterwards.
- DB: edit existing migrations / schema in place when that is simpler than
  adding a new migration; no data-migration or backfill code.
- Update all call sites, tests, and docs (`docs/*-implementation-todo.md`, and
  ADRs if a decision changes) in the same change instead of leaving old
  behavior working.
- If a change seems to need compatibility handling, treat it as a signal to
  simplify instead; ask only if it is genuinely ambiguous.

Remove this section when the first release is cut.

## Samples

Sample Applications and Functions (Database, Storage, PubSub, Workload Identity, ...) live in the
separate repository `minerva-samples` (Apache-2.0), not in this one; its README has the layout and
how to add a sample. They must not import this repository's `pkg/` or `services/`. Samples
are deployed from it as a private Git source (ADR-0121), so a breaking API change needs a matching
change there.

## SDKs

`sdk/go`, `sdk/typescript` and `sdk/python` (ADR-0152) wrap the user-facing proto services. A proto
change needs the matching change in every SDK in the same commit, and cross-language behaviour is
fixed by `docs/design/sdk-common-behavior.md` + `sdk/testdata/`. Steps are in `docs/CONTRIBUTING.md`
("Changing the API: keep every SDK in step").

## Commits

CI (`.github/workflows/dco.yml`) rejects any commit without a DCO sign-off, so always commit with
`git commit -s` (adds `Signed-off-by: Name <email>`). Agent-authored commits use
`Signed-off-by: Claude <noreply@anthropic.com>`. See the DCO section of `docs/CONTRIBUTING.md`.

## Commands

```sh
go build ./services/<svc>/... ./cmd/<svc>   # compile only what you changed
go vet ./services/<svc>/...                 # static checks, scoped
go test ./pkg/rbac/...                      # a single package
go test ./pkg/rbac/ -run TestEffective      # a single test
go test ./pkg/rbac/... -cover               # with coverage
```

**Do not run whole-module `go build|vet|test ./...`.** It compiles every service (~25), peaks
at several GB and destabilises WSL2. A PreToolUse hook (`.claude/hooks/block-whole-module-go.sh`)
rejects it for agents; scope commands to the packages you changed and leave full verification
to CI. When a shared package (e.g. `pkg/authz`) changed, build its direct importers rather than
everything. Humans can still use `make build` / `make test-go`; an agent may bypass the hook only
when the user explicitly asks, by prefixing the command with `ALLOW_WHOLE_MODULE_GO=1` (and per
the `serialize-go-builds` skill, under `flock tmp/air-build.lock`).

Tool versions are pinned in `mise.toml` and installed with mise (see
"Installing the tools" in `docs/CONTRIBUTING.md`). Proto stubs are generated with `buf` (run
`buf --version` to confirm it is available before assuming otherwise):

```sh
buf generate   # regenerates proto/paas/**/*.pb.go from proto/paas/**/*.proto
buf lint
buf breaking --against '.git#branch=main'   # informational only while pre-release
```

### Test tiers and the Docker/WSL2 caveat

- `pkg/...` tests are pure unit tests, no external dependencies.
- `db/...`, `db/repo/...`, `db/cache/...` are integration tests that spin up real
  Postgres/Redis via `testcontainers-go` (`db/dbtest`), requiring a working Docker.
- Postgres-backed `db/...` tests can use an existing server instead of testcontainers: set
  `MINERVA_TEST_POSTGRES_URL` (a `postgres://` URL of a role that may `CREATE DATABASE`); every test gets its
  own database. Run those packages with `-p 1` (or a small `-p`) on one server. This is how a minerva
  workspace runs them (`.claude/skills/workspace-dev/SKILL.md`). Valkey and ClickHouse tests still need Docker.
- `services/orchestrator/...` are envtest-based (real kube-apiserver/etcd binaries, no Docker). Run `make test-orchestrator`; it fetches the binaries via `setup-envtest` on first use. Without `KUBEBUILDER_ASSETS` the reconciler tests skip. CRD Go types live in `apis/paas/v1beta1`; after editing them run `make generate-crds` (controller-gen, dev-time only).
- `e2e/...` runs full cross-service flows against real dependencies (via
  `testcontainers-go`); only genuinely external third parties (e.g. an OAuth
  provider) are mocked. No build tag gates it — `go test ./e2e/...` needs Docker
  just like the `db/...` tier.
- In a WSL2 + Docker Desktop environment, Docker availability can be intermittent
  across sessions (WSL2 integration on the Windows side can silently drop). Before
  starting DB/Redis-dependent work, run one integration test (e.g.
  `go test ./db/cache/...`) to confirm Docker actually works — `docker info` alone
  can report success spuriously. If Docker is unavailable: swap Redis-only tests to
  `github.com/alicebob/miniredis/v2` (already a dependency) to get real RED/GREEN,
  and for Postgres-dependent code fall back to `go build ./...` / `go vet ./...`
  compile-time verification only, explicitly noting in any TDD evidence report that
  the runtime GREEN wasn't confirmed.
- When running several Docker-backed packages at once (e.g. `go test ./db/...`,
  which starts dozens of containers in parallel), limit package parallelism:
  `go test -p 3 ./db/...`. Under full parallelism, some containers' host-side
  ports are never forwarded (`connection refused` for 30-60s+), and the
  failures land on random tests; readiness waits and connection retries do not
  fix it. Details in `docs/todo/notification-service-implementation-todo.md` (known
  gaps).

### Web UI debugging without a backend

`make debug-ui` (`pnpm debug:ui`) starts web/console and web/operator-console with MSW + a mock IdP (no Postgres/Hydra); `make test-ui-mock` (`pnpm test:ui-mock`) runs the Playwright smoke tests against them. See `web/e2e/README.md`.

## Architecture

### Service boundaries

The control plane is a set of independent Go services under `services/<name>`
(with entrypoints in `cmd/`), communicating over gRPC, sitting behind Traefik
(chosen in ADR-0002) which handles AuthN/TLS/rate-limiting only — AuthZ is
delegated to each service. Before working in a given service, read its own design
doc and ADRs rather than assuming another service's conventions carry over —
services can and do have different internal process splits, scaling needs, and
caching strategies for good, documented reasons.

`pkg/authz` is the shared Go client every service is meant to use to call the IAM
authz service: it dials the local node agent's UDS first and falls back to a
direct gRPC call if the socket is unreachable (ADR-0012, fail-closed only if IAM
Authz itself is down). The one exception is Organization Admin, which has no
`pkg/authz` client and decides authorization from its own `organization_members`
table (ADR-0058).

### Proto / codegen

`proto/paas/**/*.proto` is the schema for the control plane's gRPC services,
generated into `*.pb.go` via `buf generate` (config: `buf.yaml`, `buf.gen.yaml`).
Regenerate after editing any `.proto` file rather than hand-editing the generated
Go.
