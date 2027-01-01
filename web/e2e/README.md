# Web Console E2E (Playwright)

Browser-driven end-to-end test for the Tenant Console
(`docs/todo/web-console-implementation-todo.md` Phase 6): login → create a
ServiceAccount → bind it to a role → log out. It runs against the real
production `web/console` build, real Postgres/Valkey/Hydra containers, and
IAM Admin's actual production HTTP handlers - only Google is mocked (real
credentials aren't available in this environment), the same convention the
rest of the repo's `e2e/` package follows.

## Requirements

- Docker, reachable by `testcontainers-go` (see the root [AGENTS.md](../../AGENTS.md)
  "Test tiers and the Docker/WSL2 caveat" section - this suite needs the
  same Docker access as `go test ./e2e/...`)
- Go 1.24+ and `pnpm` (for `web/e2e/scripts/run-harness.sh`'s `web/console` build)
- `pnpm`, with this directory as **its own workspace root** (`pnpm-workspace.yaml`
  here, `pnpm-lock.yaml` here). It is deliberately *not* a member of the root
  `pnpm-workspace.yaml`: an earlier attempt to include it added `@types/node`
  to the shared workspace dependency graph, which caused pnpm to re-resolve
  `vite` into a peer-qualified variant across every workspace member
  (including `web/console`) whose bin didn't link correctly in a fresh
  `--frozen-lockfile --filter` install - breaking
  `deploy/images/web-console`'s production Docker build. `web/e2e` has no
  `@minerva/*` dependencies, so standing alone costs nothing. Because pnpm
  resolves the workspace from the nearest `pnpm-workspace.yaml`, anything
  here that needs the root workspace (`--filter @minerva/web-console ...`)
  must use `pnpm -C ../.. --filter ...`.

## Running

```sh
pnpm install
pnpm exec playwright install chromium  # once
pnpm test
```

`playwright.config.ts`'s `webServer` runs [`web/e2e/scripts/run-harness.sh`](./scripts/run-harness.sh),
which builds `web/console`'s production bundle (via `pnpm`, from the repo
root) and starts
[`e2e/web_console_test.go`](../../e2e/web_console_test.go)'s
`TestServeWebConsoleForPlaywright` - a real Postgres/Valkey/Hydra +
IAM Admin stack serving that build same-origin (mirroring
`deploy/helm/traefik/dynamic/routers.yml`'s same-origin routing decision), on
`http://127.0.0.1:4180` by default. Playwright waits for that harness to
come up, runs the suite, then terminates it.

To run the harness by hand (e.g. to poke around manually against a real
login flow with the identity provider itself mocked):

```sh
pnpm --filter @minerva/web-console build
MINERVA_E2E_SERVE=1 MINERVA_E2E_WEB_CONSOLE_DIST="$(pwd)/web/console/dist" \
  go test ./e2e/... -run '^TestServeWebConsoleForPlaywright$' -v -timeout 30m
```

then open `http://127.0.0.1:4180` in a browser. The harness's mock OIDC
identity provider listens on a local port and signs the user in immediately,
so no special browser flags are needed.

## Visual regression

Visual regression moved to the mock suite (`tests-mock/visual.spec.ts`); see "Updating the visual baselines" below.

## Operator Console

`operator-console-flow.spec.ts` drives `web/operator-console` (Phase 12:
Project deletion status, retry and skip of a FAILED cascade task). The
harness serves its production build on a second origin,
`http://127.0.0.1:4181` (`MINERVA_E2E_OPERATOR_PORT`; only when
`MINERVA_E2E_OPERATOR_CONSOLE_DIST` is set, which `run-harness.sh` does),
with its own Hydra client and the same API handlers, and registers the
logged-in browser user as a platform Operator. It also seeds two Projects
left in `DELETING` with `storage` FAILED (the real `DeletionCascade` driven on
a fake clock; the dependency graph is `cascadeRegistry` from
`e2e/project_deletion_cascade_test.go`, not IAM's `ListRegisteredServices`).
Nothing drives the cascade afterwards, so a retried task stays `PENDING`.
Not covered: the `/services/graph` screen.

## Why only the identity provider is mocked

Real IdP credentials (a Google or GitHub OAuth client) aren't available in CI,
so `e2e/mock_google_test.go` runs a small in-process OIDC issuer: discovery,
an authorization endpoint that redirects straight back with a code (like a
browser that is already signed in), a token endpoint and JWKS. IAM Admin's
generic OIDC provider (`hydralogin.OIDCProvider`, ADR-0120) talks to it exactly as it
would to a real issuer, including PKCE and the ID token `nonce`. Every other
hop - Hydra's Authorization Code + PKCE flow, IAM Admin's login/consent/logout
handlers, the Connect RPCs the UI makes - runs unmocked.

## Backend-less UI debugging (mock mode)

The Vite dev servers can run without any backend (`web/packages/mocks`: MSW
handlers generated from the proto schemas + a dev-middleware mock IdP).

- `pnpm debug:ui` (repo root) starts web-console on :5173 and operator-console
  on :5174 in `--mode mock`. Open them via `http://localhost:...` (not
  127.0.0.1: the mock IdP derives `iss` from the Host header).
- `pnpm test:ui-mock` runs `playwright.mock.config.ts` (`tests-mock/`): login
  plus page-renders-without-console-errors smoke tests. It starts the dev
  servers itself (reuses them if already running).
- In the browser, `window.__minervaMock` overrides responses / sets
  empty|error|loading states.
- Do not use `networkidle` here; the notification bell keeps a stream open.

### Which suite for what

| Suite | Runs against | Covers | CI job |
| --- | --- | --- | --- |
| `tests-mock/` (`pnpm test:ui-mock`) | Vite dev servers + MSW, no backend | Rendering, axe (WCAG 2.2 AA), keyboard, visual regression (`visual.spec.ts`, 192 baselines, nothing masked), journeys whose outcome is "the screen shows what I created" (Application, ServiceAccount, RoleBinding) | `web-ui-mock` |
| `tests/` (`pnpm test`) | Real stack (Postgres, Redis, Hydra, IAM Admin) | Server-side rules the mocks deliberately do not reproduce: Owner auto-grant, deletion grace period and restore, NotFound for unknown IDs, shared-URL ghost 404 | `web-e2e` |

The mock store only echoes Create/Get/List/Delete; it never validates or
authorizes. A test that depends on such a rule belongs in `tests/`.

### Updating the visual baselines

Baselines are `chromium-linux` renders made in the Playwright Docker image
(host fonts differ, so never update them on the host). The tag must equal
`@playwright/test` in `package.json` and the `container.image` of the
`web-ui-mock` CI job. The dev servers run inside the container too, because the
host's `localhost` is not reachable from it. From the repo root:

```sh
docker run --rm --ipc=host --user "$(id -u):$(id -g)" \
  -e CI=true -e HOME=/tmp -e COREPACK_HOME=/tmp/corepack -v "$PWD":/repo -w /repo/web/e2e \
  mcr.microsoft.com/playwright:v1.63.0-noble sh -c \
  'mkdir -p /tmp/bin && corepack enable --install-directory /tmp/bin && export PATH=/tmp/bin:$PATH \
   && npx playwright test -c playwright.mock.config.ts visual.spec.ts --update-snapshots --workers=2 --output=/tmp/pw-out'
```

Run it without `--update-snapshots` afterwards: it must pass twice in a row.
`--user` and `--output=/tmp/...` keep root-owned files out of the working tree.
