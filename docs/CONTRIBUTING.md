# Contributing to minerva

This is the full contributor walkthrough: prerequisites, local stack setup and bootstrap,
testing, and the PR checklist. For the end-user quickstart — installing and using
`minerva`/`minerva-operator`, or connecting an MCP host to a running instance — see the root
[README.md](../README.md); for repository conventions and service-boundary guidance, see
[AGENTS.md](../AGENTS.md). Security problems are not reported as issues: see
[SECURITY.md](../SECURITY.md).

```sh
git clone https://github.com/lon9/minerva.git && cd minerva
```

## Prerequisites

- Go 1.27+
- [`pnpm`](https://pnpm.io/) (JS workspace: `web/console`, `web/operator-console`, `web/e2e`)
- Docker (for `db/...`/`e2e/...` tests and local Postgres/Valkey/Hydra - see AGENTS.md's
  Docker/WSL2 caveat if you're on WSL2)
- [`goreman`](https://github.com/mattn/goreman), [`air`](https://github.com/air-verse/air), and
  [`traefik`](https://github.com/traefik/traefik) v3.1.x on `PATH` - only needed for the full
  local stack (`make dev`), not for `go build`/`go test` alone
- [`golangci-lint`](https://golangci-lint.run/) v2 - for `make lint` / `make fmt-check` (rule set in
  `.golangci.yml`; CI pins v2.15.0)
- [`buf`](https://buf.build/) - only needed when editing `proto/paas/**/*.proto` (not installed
  in every environment; check before assuming it's available)

### Installing the tools

[mise](https://mise.jdx.dev/) installs everything above except Docker, at the versions this
repository pins:

```sh
mise install
```

The versions are in `mise.toml` (OpenTofu, only needed for the cloud test environment, is in
`deploy/infra/vultr/mise.toml`; run `mise install opentofu` in that directory). CI checks `mise.toml` against `go.mod`, `package.json` and the
versions pinned in `ci.yml` (`scripts/check-tool-versions.sh`), so they cannot drift apart. When you
bump a tool in CI, bump it there in the same commit.

Activate mise in your shell rc: `eval "$(mise activate bash --shims)"`. If you also have asdf for
other projects, put this line after the asdf lines, and note that a bare `mise install` also installs
what your `~/.tool-versions` lists.

`make doctor` checks all of the above in one go (tool versions, Docker daemon reachability, `.env`
keys missing against `.env.example`, and the kind stack's port-forwards when that cluster exists).
Run it first when something that worked yesterday does not.

## Setup

```sh
make deps          # go mod download + pnpm install
make dev-up         # start Postgres/Valkey/Hydra (docker-compose.yml) + apply migrations
cp .env.example .env   # fill in the login provider (IAM_ADMIN_LOGIN_PROVIDERS + its secret), IAM_ADMIN_DEV_MASTER_KEY and IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL
make dev            # iam-authz/iam-nodeagent/iam-admin/project-admin/mcp-adapter (hot-reloaded) + both web consoles
```

Then, in a second terminal, bootstrap IAM's permissions and Project Service's credentials:

```sh
make dev-bootstrap   # idempotent one-shot: seed + trust IAM Admin's own and Project Service's
                      # ServiceAccounts, write their Hydra creds into .env, restart both via goreman
```

`make dev-bootstrap` is the recommended one-shot path; see "Full stack walkthrough" below for what
it does step by step and how to debug it if one step fails.

To also run the application execution platform (orchestrator, application/build/release admins,
webhook, controllers, registry, SeaweedFS), run `make dev-cluster-up` once and start `make dev FEATURES=application`
instead of `make dev` (add `audit` for the Audit Log Service: `make dev FEATURES="audit application"`; services are named in `mk/features.mk`; selecting one also starts what it depends on, e.g. `FEATURES=function` brings up application, registry and pubsub too, and `FEATURES=all` takes every one), then rerun `make dev-bootstrap`.
See "Local dev (`make dev FEATURES=application`)" in [RUNBOOK.md](./guides/RUNBOOK.md) for the cluster prerequisites.

## Full stack walkthrough

This is what `make dev-bootstrap` (`scripts/dev-bootstrap.sh`) automates. Read it when a bootstrap
step fails and you need to run (or debug) one piece by hand, or when you want to understand why
the pieces are wired the way they are.

**Requirements** (beyond `make dev`): [goreman](https://github.com/mattn/goreman),
[air](https://github.com/air-verse/air) and [traefik](https://github.com/traefik/traefik) on `PATH`
(`mise install` provides all three, see "Installing the tools"). `make dev` runs `goreman start` with an explicit process list,
which brings up iam-authz, iam-nodeagent, iam-admin, project-admin, mcp-adapter (`:8443` Tenant,
`:8444` Operator), traefik (`:8000` public + `:8001` internal), web-console (`:5173`), and
operator-console (`:5174`). `make dev FEATURES=audit` runs the same list plus `audit-writer`/`audit-admin`
(see "Audit Log Service (optional)" below).

### 1. Become the first Operator

```sh
go run ./cli-operator/cmd/minerva-operator config profiles create default --url http://localhost:8081
go run ./cli-operator/cmd/minerva-operator auth login
```

Sign in as `IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL` to become the instance's first Operator (design doc
10.4). `:8081` is `iam-admin`'s own `IAM_ADMIN_HTTP_ADDR`: neither local Traefik entrypoint
(`:8000`/`:8001`) routes the `/iam/device/*` sign-in pages (ADR-0166), only Connect service
paths.

### 2. Seed permissions and wire up Project Service

```sh
go run ./cli-operator/cmd/minerva-operator bootstrap seed-iam-permissions
go run ./cli-operator/cmd/minerva-operator service-accounts create --name=project-service
```

These RPCs are served through Traefik/`iam-admin` (unlike before ADR-0027 retired `cmd/iam-admin`'s
CLI flags), so they must run *after* `make dev`/`goreman start`, not before.

`seed-iam-permissions` registers IAM's own `iam.*` permission_keys (RoleBinding/Group/
ServiceAccount/CustomRole CRUD) and grants them to the Strategos basic role — every IAM Admin mutating
RPC now calls `CheckPermission` first and fails closed on an unrecognized key, so skipping this
step means every write (including a legitimate Strategos's) gets denied. It's a one-shot
migration-style step, not part of normal serving; rerun it only when `admin.AllPermissionKeys`
changes.

`service-accounts create --name=project-service` provisions Project Service's own ServiceAccount
and prints its `id` and Hydra `client_id`/`client_secret`. No project needs to exist first — that
would be circular, since `CreateProject`'s own owner-grant call needs this exact ServiceAccount to
already exist. The `client_secret` is shown only once; if it's lost, `minerva-operator
service-accounts rotate-secret <id>` issues a new one.

Set the printed `client_id`/`client_secret` as `PROJECT_ADMIN_HYDRA_CLIENT_ID`/`_SECRET` in `.env`,
register the ServiceAccount as trusted, then restart `project-admin`:

```sh
go run ./cli-operator/cmd/minerva-operator trusted-system-services register --service-account=<id printed above>
goreman run restart project-admin
```

Registering the ServiceAccount as **trusted** (ADR-0025) is required because `CreateProject`'s
owner grant calls `IamPlatformAdminService.GrantProjectAdminRole` (ADR-0031), which only a
`trusted_system_services` entry may call — there's deliberately no self-registration path
(ADR-0025 Consequences: "自己登録の仕組みは意図的に作らない"), only a human Operator can do this
(also reachable from Operator Console's `/trusted-system-services` screen).

#### Registering an automation ServiceAccount (`platform-automation`)

CI/CD and other operational automation that must call the Platform RPCs without a human's
credentials (catalog, identity-provider and internal ServiceAccount management, and so on) uses a
ServiceAccount registered into the `platform-automation` service group (ADR-0125). Each Platform
RPC admits only its real caller services plus this group, so a ServiceAccount of another trusted
service (for example `storage`) is still rejected there. Only a human Operator can register it:

```sh
go run ./cli-operator/cmd/minerva-operator service-accounts create --name=<automation-name>
go run ./cli-operator/cmd/minerva-operator trusted-system-services register \
  --service-account=<id printed above> --service-group=platform-automation
```

Identity and trust changes (`GrantOperator` and the like) stay Operator-only and are not available
to this group. Keep the printed `client_secret` in the CI secret store, and rotate it with
`service-accounts rotate-secret <id>`.

`goreman run restart project-admin` is required, not optional: `goreman` reads `.env` once, at its
own startup, and hands that snapshot to every child process — it never notices later edits, so only
restarting `project-admin` picks up the credentials you just wrote. `.env.example` ships
`PROJECT_ADMIN_HYDRA_CLIENT_ID`/`_SECRET` as non-empty placeholders, so `project-admin` starts fine
at `make dev` time — it just fails every `CreateProject` call with credentials that don't exist yet,
until this restart.

All of the above, plus internal ServiceAccount create/list (ADR-0026), Operator management
(grant/revoke/list), and the cross-Operator access-request queue, are also reachable from Operator
Console's `/bootstrap`, `/trusted-system-services`, and `/operators` screens — every one of these
RPCs requires the Operator claim in the access token (`is_operator`, ADR-0024/ADR-0049).

### 3. Sign in as a user

```sh
minerva config profiles create default --url http://localhost:8081
minerva auth login
```

`--url` goes straight to `iam-admin`'s own `:8081` (neither local Traefik entrypoint routes the
device-flow bridge); the gateway address it publishes (`IAM_ADMIN_GATEWAY_ENDPOINT`) must be Traefik's
local address (`:8000`), not `iam-authz`'s `:9095` — that port only
serves `IamAuthzService.CheckPermission`, not the `IamAdminService`/`ProjectService` the CLI
actually calls, and reaching either of those without crossing Traefik's ForwardAuth chain first
always fails `Unauthenticated` (`iam-admin`'s Connect handlers resolve the caller entirely from
ForwardAuth's `X-Minerva-Principal-*` response headers).

Or open http://localhost:5173 (Web Console) / http://localhost:5174 (Operator Console) in a
browser — both proxy Connect calls to local Traefik (`:8000`, `deploy/dev/traefik/local/*.yml`), which
applies the same ForwardAuth chain as production (`deploy/helm/traefik/dynamic/routers.yml`/`middlewares.yml`).
Operator Console additionally proxies `IamPlatformAdminService` calls to a second local entrypoint
(`:8001`, `deploy/dev/traefik/local/platform-admin-routers.yml`) mirroring production's internal-only
entrypoint (ADR-0022) — never the public `:8000` entrypoint the other services share.

### Hot reload & the Node Agent

`iam-authz`/`iam-nodeagent`/`iam-admin` run under [air](https://github.com/air-verse/air) (config
per service in `.air/*.toml`), which rebuilds and restarts the binary on any edit to its `.go`
files or an imported package (`pkg/`, `sdk/go`, `services/`); the web consoles get the same via
Vite's HMR. Build output goes to `tmp/` (gitignored) — check that directory's `build-errors.log` or
the goreman pane if a service gets stuck after a build error.

`make dev` also runs `cmd/iam-nodeagent` (design doc 6.2-6.4), listening on
`IAM_NODEAGENT_SOCKET_PATH`'s default `/tmp/minerva-iam-authz.sock` and forwarding L1 cache misses
to `IAM_NODEAGENT_BACKEND_ADDR` (`localhost:9095`, the same `iam-authz` instance) — the identical
UDS-primary/gRPC-fallback path `pkg/authz.Dial` expects in production, so any service adopting
`pkg/authz` behaves the same locally as it will on a real DaemonSet-equipped node.

Login needs a real identity provider (ADR-0120): create a Google OAuth2 client (Google Cloud
Console) or a GitHub OAuth App with `http://localhost:8081/iam/login/callback` as its redirect/callback
URL, put its client id in `IAM_ADMIN_LOGIN_PROVIDERS` and its secret in the env var that entry's
`client_secret_ref` (`env:NAME`) points at. Any other OIDC issuer works the same way (`"type":"oidc"`
plus its `issuer`). `IAM_ADMIN_DEV_MASTER_KEY` is a base64 32-byte key (`openssl rand -base64 32`)
used to encrypt secrets of providers registered later through the Operator API.

Stop the servers without killing the goreman supervisor with `make dev-stop`
(`goreman run stop-all`). Tear down with `make dev-down` (`make dev-down-v` also wipes the
Postgres/Hydra volumes).

### Connecting an MCP host locally

After `make dev`, point an MCP host at `http://localhost:8443` (Tenant tools) or
`http://localhost:8444` (Tenant+Operator tools, ADR-0036). The host registers its own OAuth client
at `POST /iam/register`, which it finds through Hydra's metadata (ADR-0165), so there is no client
id to configure. Signing in shows a consent page; choose "Read and change" if the host should be
able to write (ADR-0034). The token of the CLI or
the Console is refused by the adapter.

### Observability (optional)

Start the opt-in profile with `make dev-up FEATURES=o11y` (or `./scripts/dev-up.sh --observability`; runs
an OTel Collector plus Jaeger, UI at http://localhost:16686), then set
`OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4317` in `.env` (see `.env.example`) before
`make dev` — `pkg/observability.Init` no-ops when that variable is unset, which is why the
services above produce no traces by default. This profile is excluded from `make dev-up`'s default
target on purpose so the default stack's startup speed and resource usage don't change for anyone
who doesn't need traces.

Metrics are pull-based and need no `.env` change: the same profile also starts Prometheus (UI at
http://localhost:9090), which scrapes each service's `/metrics` endpoint
(`deploy/dev/compose/prometheus/local-config.yaml`) directly over `host.docker.internal`, independent of the
OTel Collector/Jaeger trace pipeline above.

### Audit Log Service (optional)

`audit-writer`/`audit-admin` are in the `Procfile` but excluded from plain `make dev`, same reasoning
as observability above: ClickHouse (`audit-admin`/`audit-writer`'s event store) is the heaviest local
dependency, off by default. Bring it up and use `make dev FEATURES=audit` instead of `make dev`:

```sh
make dev-up FEATURES=audit   # docker compose --profile audit up -d --wait clickhouse, then migrate its schema
make dev FEATURES=audit       # instead of `make dev` - adds audit-writer/audit-admin to the goreman process set
```

See [docs/guides/RUNBOOK.md](guides/RUNBOOK.md)'s "Audit Log Service" section for the two listeners
`audit-admin` serves, registering its permission catalog in IAM, and wiring `iam-admin`/`project-admin`
up as ingest senders (`IAM_ADMIN_AUDIT_WRITER_ADDR`/`PROJECT_ADMIN_AUDIT_WRITER_ADDR` in `.env.example`,
both unset/off by default).

### Web Console only (frontend, no backend hot-reload)

`web/console` (Tenant Console) is a Vite + React SPA (`docs/design/web-console-design.md`) that talks to
IAM Admin over Connect RPC (gRPC-Web-compatible, browser-friendly). To iterate on it without
running the full Go stack under `air`:

```sh
pnpm install
pnpm --filter @minerva/web-console dev       # http://localhost:5173
```

Local `vite dev` has no delivery-container entrypoint to generate `config.json` (see
`deploy/images/web-console/docker-entrypoint.d/40-generate-runtime-config.sh`), so it falls back to Vite
env vars — set `VITE_HYDRA_PUBLIC_URL`, `VITE_HYDRA_CLIENT_ID`, `VITE_WEB_CONSOLE_REDIRECT_URI`,
and (if IAM Admin isn't same-origin) `VITE_API_BASE_URL` in a `.env.local` file, pointing at a real
Hydra + IAM Admin instance. To work without any backend, `make debug-ui` starts both consoles with MSW and
a mock identity provider (see [web/e2e/README.md](../web/e2e/README.md)).

Component tests (Vitest + React Testing Library) run per-package:

```sh
pnpm --filter @minerva/web-console test
```

For a full browser-driven login → ServiceAccount → RoleBinding → logout run against a real
Postgres/Valkey/Hydra stack (only the identity provider is mocked), see [web/e2e/README.md](../web/e2e/README.md)
- it requires Docker (same `testcontainers-go` requirement as `go test ./e2e/...`, see
[AGENTS.md](../AGENTS.md)'s Docker/WSL2 caveat) and is not part of the default `pnpm`/`go test`
runs. That suite's `MINERVA_E2E_SERVE=1` mode is also the fastest way to click through a real
(identity provider itself mocked) Web Console login by hand without setting up anything above - see its
README.

<!-- AUTO-GENERATED:commands -->
## Commands reference

Generated from `Makefile` - run `make help` for the live version.

| Command | Description |
|---------|--------------|
| `make deps` | Install Go module deps and JS workspace deps (pnpm) |
| `make dev-up` | Start Postgres/Valkey/Hydra (docker-compose.yml) and apply migrations |
| `make dev-up FEATURES=audit` | Same as `dev-up`, plus ClickHouse (`docker-compose.yml`'s "audit" profile) and Audit Log Service's schema migration |
| `make dev-down` | Stop local dev infra (keeps data volumes) |
| `make dev-down-v` | Stop local dev infra and wipe data volumes |
| `make seed` | One-time: register IAM's permission_keys and seed the Strategos basic role. Requires `minerva-operator auth login` |
| `make dev-bootstrap` | Idempotent one-shot: seed + trust IAM Admin's own and Project Service's ServiceAccounts, write their Hydra creds into `.env`, restart both via goreman, and pull Project Service's catalog |
| `make dev` | Run iam-authz/iam-nodeagent/iam-admin/project-admin/mcp-adapter (hot-reloaded via air) + both web consoles via goreman (foreground) |
| `make dev FEATURES=audit` | Same as `dev`, plus `audit-writer`/`audit-admin` (requires `make dev-up FEATURES=audit` first) |
| `make build` | Compile all Go packages |
| `make vet` | Run `go vet` |
| `make lint-changed` | golangci-lint on the Go packages changed vs `main` (`make lint PKG=...` for specific ones) |
| `make lint-web` | Biome lint + format check for the web consoles and `web/packages` (config in `biome.json`) |
| `make fmt-web` | Biome auto-fix (format + safe lint fixes) for the same workspaces |
| `make doctor` | Check tool versions, Docker, `.env` drift and the kind stack's port-forwards |
| `make build-cli` | Cross-compile the minerva CLI into `dist/` |
| `make test-unit` | Go unit tests (`pkg/...`, no external deps) |
| `make test-integration` | Go integration tests against real Postgres/Valkey (`db/...`, requires Docker) |
| `make test-e2e` | Go cross-service E2E tests (`e2e/...`, requires Docker) |
| `make test-go` | All Go tests, every tier (requires Docker) |
| `make test-web-console` | Vitest for `web/console` |
| `make test-operator-console` | Vitest for `web/operator-console` |
| `make test-web` | Vitest for both web consoles |
| `make test-web-e2e` | Playwright browser E2E for `web/console` (requires Docker; see `web/e2e/README.md`) |
| `make test` | Fast default: `vet` + `test-unit` + `test-web` (no Docker required) |
| `make test-all` | Everything, including Docker-dependent tiers |

### Per-package JS scripts

Generated from each `package.json`; run via `pnpm --filter <name> <script>`.

| Package | Script | Description |
|---------|--------|--------------|
| `@minerva/web-console` (`web/console`) | `dev` | Start Vite dev server (`:5173`) |
| | `build` | `tsc` + `vite build` |
| | `preview` | Preview the production build |
| | `test` | `vitest run` |
| | `test:watch` | `vitest` in watch mode |
| | `typecheck` | `tsc --noEmit` |
| `@minerva/operator-console` (`web/operator-console`) | `dev` | Start Vite dev server (`:5174`) |
| | `build` | `tsc` + `vite build` |
| | `preview` | Preview the production build |
| | `test` | `vitest run` |
| | `test:watch` | `vitest` in watch mode |
| | `typecheck` | `tsc --noEmit` |
| `web/e2e` (unnamed package) | `test` | `playwright test` (requires Docker + `npx playwright install chromium` once - see `web/e2e/README.md`) |
| | `test:headed` | `playwright test --headed` |
| | `typecheck` | `tsc --noEmit` |

### Proto codegen (when editing `proto/paas/**/*.proto`)

```sh
buf generate   # regenerates *.pb.go (buf.gen.yaml) and the generated TypeScript and Python code (web/packages/api-client, sdk/typescript, sdk/python)
buf lint
buf breaking --against '.git#branch=main'
```
<!-- /AUTO-GENERATED:commands -->

### Changing the API: keep every SDK in step

Breaking changes are allowed pre-release, but the SDKs are call sites of the proto. When you
change a `proto/paas/**/*.proto` file that a user-facing service exposes, update in the same change:

1. `buf generate` (regenerates Go, the web clients and every SDK's generated code; never edit generated files).
2. `sdk/go/<service>` (the thin wrapper), then `sdk/typescript/src/services/<service>.ts`, and `sdk/python/src/minerva_paas` (run `buf generate` after `uv sync` in `sdk/python`; the generated `sdk/python/src/minerva_paas/gen` is checked in).
3. Behaviour shared across languages (resolution order, token refresh, paging, polling) is defined by
   `docs/design/sdk-common-behavior.md` and the fixtures in `sdk/testdata/`. Change the doc and the fixture first,
   then make every language pass it. Do not change one language's behaviour alone.
4. Run the SDK tests of each language you touched: `cd sdk/go && go test ./...` and
   `cd sdk/typescript && pnpm test` (the Kind integration test runs only with `MINERVA_SDK_IT=1`).
5. The SDKs must not import `pkg/` or `services/`; each has a test that enforces it.
6. A new RPC or service with no wrapper fails `sdk/go/rpc_coverage_test.go`, `sdk/typescript/src/rpccoverage.test.ts`
   and `sdk/python/tests/test_rpccoverage.py`. Wrap it, or list it with a reason in `sdk/testdata/rpc-coverage.json`
   (TypeScript and Python) / the `notInSDK` maps in the Go test.

### Releasing the SDKs

Releases are manual. A published version cannot be changed or reused on the Go module proxy, npm or
PyPI ([ADR-0192](adr/0192-publish-the-sdks-as-v0.md)).

#### Go

The Go SDK is two modules, `proto/paas` and `sdk/go`, released together under the same version.
The tags are `proto/paas/vX.Y.Z` and `sdk/go/vX.Y.Z`; they do not start the CLI release (`v*`). Run the check before tagging.

1. Set the `github.com/lon9/minerva/proto/paas` requirement to `vX.Y.Z` in `go.mod`, `sdk/go/go.mod`
   and `apps/agent-orchestrator/go.mod` (keep the `replace` lines), and run `go mod tidy` in each.
2. `scripts/check-sdk-go-consumer.sh vX.Y.Z` installs the two modules from a throwaway copy of the
   working tree into an empty module. Only this sees what a user sees: inside the repository,
   `replace` and `go.work` hide a wrong requirement. Merge after it passes.
3. Tag both modules on the same commit of `main` and push the tags together:
   ```sh
   git fetch origin
   git tag proto/paas/vX.Y.Z origin/main && git tag sdk/go/vX.Y.Z origin/main
   git push origin proto/paas/vX.Y.Z sdk/go/vX.Y.Z
   ```
4. From an empty module, `go get github.com/lon9/minerva/sdk/go@vX.Y.Z`. Do not ask for a version
   before its tags are pushed: the public module proxy may cache the "not found".

#### TypeScript and Python

Both are `minerva-paas-sdk`, on npm and on PyPI. Their versions are independent of each other, of the
Go SDK's and of the CLI's: raise and publish only the one that changed. Set the version in
`sdk/typescript/package.json` or `sdk/python/pyproject.toml` (then `uv lock`), merge, and publish from
a clean checkout of `main` after the CI job for that SDK passes:

```sh
# TypeScript
(cd sdk/typescript && pnpm install --frozen-lockfile && pnpm test && pnpm publish --access public)
# Python
(cd sdk/python && uv sync --frozen && uv run pytest && out=$(mktemp -d) && uv build --out-dir "$out" && uv publish "$out"/*)
```

After upgrading `grpcio-tools` and regenerating, raise the `protobuf>=` floor in
`sdk/python/pyproject.toml` to the version the `_pb2.py` files validate: `uv.lock` hides a stale floor.

<!-- AUTO-GENERATED:env -->
## Environment variables

Generated from `.env.example`, `web/console/.env.example`, and `web/operator-console/.env.example`.
Copy each to `.env`/`.env.local` next to it; `.env` files are gitignored.

### Root `.env.example` (`cmd/iam-authz`, `cmd/iam-nodeagent`, `cmd/iam-admin`, `cmd/project-admin`) - loaded by `goreman` (`Procfile`)

| Variable | Required | Description | Example/Default |
|----------|----------|--------------|------------------|
| `IAM_AUTHZ_DATABASE_URL` | Yes | Postgres DSN for IAM Authz | `postgres://iam:iam@localhost:5432/iam?sslmode=disable` |
| `IAM_AUTHZ_VALKEY_ADDR` | Yes | Valkey address for the L1/L2 authz cache (ADR-0032) | `localhost:6379` |
| `IAM_AUTHZ_JWKS_URL` | Yes | Hydra's JWKS endpoint | `http://localhost:4444/.well-known/jwks.json` |
| `IAM_AUTHZ_JWT_ISSUER` | Yes | Expected JWT issuer | `http://localhost:4444/` |
| `IAM_AUTHZ_JWT_AUDIENCE` | Yes | Expected JWT audience - must equal `hydralogin.GatewayAudience` (`minerva-gateway`) or ForwardAuth rejects every login | `minerva-gateway` |
| `IAM_AUTHZ_DATABASE_MAX_CONNS` | No | Postgres pool ceiling (default 10, already tuned for local dev) | unset |
| `IAM_AUTHZ_VALKEY_PIPELINE_MULTIPLEX` | No | valkey-go connection multiplexing, 2^N TCP connections (default 0, ADR-0032) | unset |
| `IAM_NODEAGENT_BACKEND_ADDR` | Yes | gRPC address the Node Agent forwards L1 cache misses to (same as `iam-authz`'s gRPC listener) | `localhost:9095` |
| `IAM_ADMIN_DATABASE_URL` | Yes | Postgres DSN for IAM Admin | `postgres://iam:iam@localhost:5432/iam?sslmode=disable` |
| `IAM_ADMIN_VALKEY_ADDR` | Yes | Valkey address for IAM Admin (ADR-0032) | `localhost:6379` |
| `IAM_ADMIN_HYDRA_ADMIN_URL` | Yes | Hydra admin API base URL | `http://localhost:4445` |
| `IAM_ADMIN_DATABASE_MAX_CONNS` | No | Postgres pool ceiling (default 5) | unset |
| `IAM_ADMIN_VALKEY_PIPELINE_MULTIPLEX` | No | valkey-go connection multiplexing, 2^N TCP connections (default 0, ADR-0032) | unset |
| `IAM_ADMIN_AUTHZ_FALLBACK_ADDR` | No | Fallback gRPC address for IAM Admin's own `CheckPermission` calls if the Node Agent socket is unreachable | unset, falls back to `IAM_NODEAGENT_BACKEND_ADDR`'s default |
| `IAM_ADMIN_LOGIN_REDIRECT_URL` | Yes | IAM Admin's login callback URL, the redirect URI registered with every login provider | `http://localhost:8081/iam/login/callback` |
| `IAM_ADMIN_LOGIN_PROVIDERS` | No | JSON array seeded into `identity_providers` on boot (OIDC / GitHub). Secrets only as `client_secret_ref` (`env:NAME`, `file:/path`); a literal `client_secret` is rejected | see `.env.example` |
| `IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF` | Yes | `<key_id>=<secret ref>[,...]` master key(s) (base64, 32 bytes) for stored client secrets and the login-state cookie; first entry is active | `dev1=env:IAM_ADMIN_DEV_MASTER_KEY` |
| `IAM_ADMIN_LOGIN_ALLOW_INSECURE_IDP` | No | `true` allows http / private-address identity providers. Local mocks only; never in production | unset |
| `IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL` | No (but gates Operator bootstrap; needs the provider below) | First login whose provider-verified email matches this becomes the instance's first Platform Operator | unset (disabled until set) |
| `IAM_ADMIN_BOOTSTRAP_OPERATOR_PROVIDER` | Yes, when the email is set | Login provider id the Operator bootstrap match is pinned to. The match registers an Operator only while none exists | unset |
| `IAM_ADMIN_WEB_CONSOLE_CLIENT_ID` | Yes | Web Console's Hydra OAuth2 client id, registered on every boot | `web-console` |
| `IAM_ADMIN_WEB_CONSOLE_REDIRECT_URLS` | Yes | Web Console redirect URI(s) | `http://localhost:5173/auth/callback` |
| `IAM_ADMIN_WEB_CONSOLE_POST_LOGOUT_REDIRECT_URLS` | Yes | Web Console post-logout redirect URI(s) | `http://localhost:5173/login` |
| `IAM_ADMIN_OPERATOR_CONSOLE_CLIENT_ID` | Yes | Operator Console's own Hydra OAuth2 client id | `operator-console` |
| `IAM_ADMIN_OPERATOR_CONSOLE_REDIRECT_URLS` | Yes | Operator Console redirect URI(s) | `http://localhost:5174/auth/callback` |
| `IAM_ADMIN_OPERATOR_CONSOLE_POST_LOGOUT_REDIRECT_URLS` | Yes | Operator Console post-logout redirect URI(s) | `http://localhost:5174/login` |
| `IAM_ADMIN_CLI_CLIENT_ID` | Yes | The CLIs' public client id (device authorization grant, ADR-0166), registered on every boot | `minerva-cli` |
| `IAM_ADMIN_HYDRA_PUBLIC_URL` | Yes | Hydra's public-facing URL | `http://localhost:4444` |
| `PROJECT_ADMIN_DATABASE_URL` | Yes | Postgres DSN, separate database/role from IAM's | `postgres://project:project@localhost:5432/project?sslmode=disable` |
| `PROJECT_ADMIN_IAM_PLATFORM_ADMIN_ADDR` | Yes | Traefik's internal-only entrypoint (never `iam-admin` directly or the public `:8000` entrypoint - ADR-0022/ADR-0025) | `localhost:8001` |
| `PROJECT_ADMIN_HYDRA_TOKEN_URL` | Yes | Hydra token endpoint for Project Service's Client Credentials Grant | `http://localhost:4444/oauth2/token` |
| `PROJECT_ADMIN_HYDRA_CLIENT_ID` | Yes | Project Service's trusted ServiceAccount Hydra client id (from `make dev-bootstrap`) | `replace-with-project-service-hydra-client-id` |
| `PROJECT_ADMIN_HYDRA_CLIENT_SECRET` | Yes | Matching Hydra client secret (shown once at creation) | `replace-with-project-service-hydra-client-secret` |
| `PROJECT_ADMIN_AUTHZ_FALLBACK_ADDR` | No | Fallback gRPC address for Project Service's own `CheckPermission` calls | `localhost:9095` |
| `PROJECT_ADMIN_DATABASE_MAX_CONNS` | No | Postgres pool ceiling (default 5) | unset |

### `web/console/.env.example` (Vite dev server env, `.env.local`)

| Variable | Required | Description | Example/Default |
|----------|----------|--------------|------------------|
| `VITE_HYDRA_PUBLIC_URL` | Yes | Hydra's public-facing URL, browser perspective | `http://localhost:4444` |
| `VITE_HYDRA_CLIENT_ID` | Yes | Web Console's Hydra OAuth2 client id | `web-console` |
| `VITE_WEB_CONSOLE_REDIRECT_URI` | Yes | OAuth2 redirect URI | `http://localhost:5173/auth/callback` |
| `VITE_API_BASE_URL` | No | API Gateway base URL; leave empty locally - `vite.config.ts`'s dev-server proxy forwards Connect calls same-origin instead | empty |

### `web/operator-console/.env.example` (Vite dev server env, `.env.local`)

| Variable | Required | Description | Example/Default |
|----------|----------|--------------|------------------|
| `VITE_HYDRA_PUBLIC_URL` | Yes | Hydra's public-facing URL, browser perspective | `http://localhost:4444` |
| `VITE_HYDRA_CLIENT_ID` | Yes | Operator Console's Hydra OAuth2 client id | `operator-console` |
| `VITE_WEB_CONSOLE_REDIRECT_URI` | Yes | OAuth2 redirect URI | `http://localhost:5174/auth/callback` |
| `VITE_API_BASE_URL` | No | API Gateway base URL; leave empty locally | empty |
| `VITE_PLATFORM_API_BASE_URL` | No | `IamPlatformAdminService` base URL - a separate, internal-only origin from `VITE_API_BASE_URL` (ADR-0022); leave empty locally - the dev-server proxy forwards to Traefik's internal entrypoint instead | empty |
<!-- /AUTO-GENERATED:env -->

## Testing

minerva has three test tiers (see [AGENTS.md](../AGENTS.md) for the full explanation and the
Docker/WSL2 fallback procedure):

1. **Unit** - `go test ./pkg/...` (`make test-unit`), no external dependencies.
2. **Integration** - `go test ./db/...` (`make test-integration`), spins up real Postgres/Valkey
   via `testcontainers-go`; requires working Docker.
3. **E2E** - `go test ./e2e/...` (`make test-e2e`) and `web/e2e`'s Playwright suite
   (`make test-web-e2e`); both require Docker, and only genuinely external third parties (e.g.
   the OIDC/GitHub identity provider) are mocked.

Before opening a PR, at minimum run `make test` (the Docker-free tier); run `make test-all` when
Docker is available and your change touches `db/...`, `e2e/...`, or `web/e2e`.

AI Service is opt-in (`make dev FEATURES=ai`, not part of `make dev`; setup in the RUNBOOK's "AI Service (local
development)"). Its tests need no provider: `pkg/llm` and `services/ai` use a scripted LLM. The one test
against a real provider, `pkg/llm/integration_test.go`, skips unless `LLM_IT_API_KEY`, `LLM_IT_BASE_URL`
and `LLM_IT_MODELS` are set; pass the key through the environment only, never a flag or a file in the repo.
A proto that is Operator-only must be named `*platform*.proto` or `*_operator.proto` (or sit under
`serviceoperator/`), otherwise `make docs` puts its RPCs into the tenant API reference.

Writing new tests: follow the existing table-driven style in the package you're touching; there is
no repo-wide coverage gate enforced by tooling today, so use judgment based on the surrounding
tests rather than a fixed percentage.

## Code style

- `go vet ./...` (`make vet`) must be clean.
- `buf lint` / `buf breaking --against '.git#branch=main'` must pass for any `.proto` change, and
  generated code must be regenerated via `buf generate` rather than hand-edited (see AGENTS.md).
- Go is linted with golangci-lint (`.golangci.yml`): `make lint-changed` lints the packages you
  changed against `main`, `make lint PKG=./services/<svc>/...` lints specific ones. The module is
  clean, so CI fails on any finding, including gofmt/goimports formatting (`make fmt-check PKG=...`
  shows the diff). The separate `sdk/go` module is linted from its own directory
  (`cd sdk/go && golangci-lint run ./...`). Formatting comes from `.editorconfig` and gofmt; otherwise match the conventions of the file/package you're
  editing.
- TypeScript under `web/` is linted, formatted and import-sorted with Biome (`biome.json`;
  `make lint-web` checks, `make fmt-web` fixes); CI fails on any finding, formatting and import order
  included. Every rule is an error and
  `any`/type-import style rules are off. Suppress a finding at its site with
  `biome-ignore <rule>: <reason>`, never silently.
- Before working in a given service, read its own design doc under `docs/` and any ADRs in
  `docs/adr/` that apply - services intentionally differ in process split, scaling, and caching
  strategy for documented reasons (AGENTS.md).

## Developer Certificate of Origin (DCO)

minerva is licensed per directory (see [LICENSING.md](../LICENSING.md): AGPL-3.0 for the control
plane, Apache-2.0 for the CLI, the SDKs, the proto definitions and a few directories they need,
listed there). By
contributing you certify the [Developer Certificate of Origin](https://developercertificate.org/)
and agree that your contribution is licensed under the license of the directory you change. Sign
off every commit:

```sh
git commit -s -m "feat: ..."   # adds "Signed-off-by: Your Name <you@example.com>"
```

`make hooks` enables the repo's git hooks (`.githooks/`): `prepare-commit-msg` adds the
`Signed-off-by` trailer when a commit has none (an existing one is kept), and `pre-commit` rejects
staged Go files that are not gofmt-formatted. Skip once with `git commit --no-verify`.

CI (`.github/workflows/dco.yml`) rejects pull requests with unsigned commits. Do not add imports
of AGPL packages to the Apache-2.0 directories; `scripts/check-license-boundary.sh` and
`scripts/check-licenses.sh` (dependency licenses) run in CI and locally.

## Pull request checklist

- [ ] `go build` and `go vet` pass for the packages you changed (scoped; a whole-module run is
      for CI, see AGENTS.md)
- [ ] `make lint-changed` is clean (`make fmt-check PKG=...` shows gofmt/goimports diffs); for
      web changes also `make lint-web` and the packages' `typecheck`
- [ ] Relevant test tier(s) pass locally (`make test`, plus `make test-all` if Docker-dependent
      code changed)
- [ ] `.proto` changes were made via edits to `proto/paas/**/*.proto` + `buf generate`, not
      hand-edited `.pb.go`
- [ ] New/changed architecture decisions are recorded as an ADR under `docs/adr/` if they'd
      otherwise look arbitrary to a future reader
- [ ] Relevant `docs/*-implementation-todo.md` checklist updated if it tracks the work you did
- [ ] Every commit is signed off (`git commit -s`)

## Application execution platform (Kubernetes)

The Application/Build/Release/Orchestrator services and the Container Registry need a Kubernetes
cluster rather than just `make dev-up`:

- `make test-orchestrator`, `make test-crds`, `make test-admission` run against a real kube-apiserver
  via envtest (no Docker; `setup-envtest` downloads the binaries on first use).
- `make dev-cluster-up` creates the kind dev cluster (Cilium, gVisor, admission policies, Flagger,
  Traefik, zot; ADR-0089), `make dev-cluster-down` removes it. It is not part of `make dev`.
- After editing CRD types in `apis/paas/v1beta1`, run `make generate-crds`.
- Design and progress: [application-execution-design.md](./design/application-execution-design.md),
  [application-execution-implementation-todo.md](./todo/application-execution-implementation-todo.md).
