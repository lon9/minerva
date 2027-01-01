---
name: workspace-dev
description: "Use when a Go check of this repository should run in a minerva workspace instead of on the host — scoped go vet/go test/buf lint for an agent working on an issue in parallel with others, or when asked to try the agent-platform parallel-development flow (Phase 5). Builds the dev image into a Project's Registry, creates a workspace, sends the working tree, runs the command in the background, and brings the changes back as a patch. Not for db/..., e2e/... or Kind checks (a workspace cannot run Docker)"
metadata:
  version: "1.0.0"
  source: local
---

# Run a scoped check in a minerva workspace

A workspace is an isolated, disposable container (gVisor, uid 65532, no network unless created with
`--internet`, no credentials). Use it so several agents can check their own work at once without
sharing the host's CPU, memory, or Go build cache. The design is
`docs/design/workspace-design.md`; the plan is `docs/todo/agent-platform-implementation-todo.md`
Phase 5.

Scripts: `scripts/workspace-dev/build-image.sh` and `scripts/workspace-dev/ws.sh`. Run the
`kind-stack-preflight` skill first when the target is the Kind stack (`--profile kind`).

## What runs there and what does not

| Runs in a workspace (offline) | Does not |
|---|---|
| `go vet`, `go build`, `go test` for `pkg/...` and for a service package (`./services/<svc>/...`) | `e2e/...` (testcontainers needs Docker; a workspace cannot run containers) |
| `sdk/python` with the Python image (`build-image.sh --python`): `ruff check .`, `PYTHONPATH=src pytest` from `sdk/python` | `mypy` on `sdk/python` (the project is not installed there, so generated code is checked too: 658 errors against 1 on the host); run it on the host or in CI |
| `db/...` Postgres tests, against a Postgres Application of the Environment (section below) | `db/...` tests that start Valkey or ClickHouse (`db/cache`, `db/auditch`, `db/auditchrepo`) |
| `buf lint`, `buf generate` | Anything that calls the Minerva API: a workspace cannot reach the Traefik entry points, Storage or the Registry |
| envtest tests, scoped with `-run` (etcd and kube-apiserver start under gVisor; each test that starts an apiserver costs ~7 s, so a whole package such as `apis/paas/v1beta1` outlasts the default 10-minute `go test` timeout on `medium`) | Kind or `make dev-*` |
| `web/console` etc. with the Node image (`build-image.sh --node`): `pnpm install --offline --frozen-lockfile` (~20 s), `vitest run --maxWorkers=1` (124 files in ~7 min on `medium`) | Browser tests (Playwright/Chromium): the official image is too large for the Kind registry; run `pnpm test:ui-mock` in the CI image on the host |

Whole-module `./...` is as forbidden here as on the host (the AGENTS.md rule); scope the command.

## Steps

1. **Image, once per dependency change.** The image holds Go, git, buf, the envtest binaries and
   every module zip of `go.work` as a `file://` proxy (extracted per workspace, on demand).

   ```sh
   scripts/workspace-dev/build-image.sh --profile kind --project <project> --environment <env>
   ```

   It prints the Build as JSON; take `imageRef` (`<registry>/<project>/wsdev@sha256:…`). The first
   build takes about 10 minutes (the layer with the modules is ~0.8 GB).

2. **Workspace and source.** Export the settings, then:

   ```sh
   export WS_PROFILE=kind WS_PROJECT=<project> WS_ENVIRONMENT=<env> WS_IMAGE=<imageRef>
   scripts/workspace-dev/ws.sh up <name>
   ```

   `up` sends the files git knows (tracked + untracked-not-ignored; `.env` never goes), in pieces
   under the 4 MiB file limit, checks the hash, unpacks to `/workspace/src` and commits a
   `baseline`. Default plan `medium` (1 CPU, 1 Gi, 4 Gi disk), TTL 2h.

3. **Run.** Anything over 45 s runs in the background and is followed to its end by the CLI:

   ```sh
   scripts/workspace-dev/ws.sh run <name> -- go test ./pkg/rbac/...
   scripts/workspace-dev/ws.sh run <name> -- go vet ./services/project/...
   ```

   Each `run` is a fresh process in `/workspace/src`; the Go build cache is kept between runs, so
   only the first is cold. `KUBEBUILDER_ASSETS` is set from `/opt/envtest.path`.

4. **Bring the result back.** Edit in the workspace with `minerva workspaces write` / `exec`, or
   locally and `up` again. To return what the workspace changed:

   ```sh
   scripts/workspace-dev/ws.sh pull <name>   # git diff against the baseline → git apply --index
   ```

   The patch is limited to 4 MiB (the file read limit). Pushing a branch and opening a PR from the
   workspace needs the short-lived Git token of Phase 5a, which is not built; commit from the host.

   For `web/`, build the Node image and send only the web files:

   ```sh
   scripts/workspace-dev/build-image.sh --profile kind --node --project <project> --environment <env>
   WS_EXCLUDE=web/e2e WS_INCLUDE="web sdk/typescript package.json pnpm-lock.yaml pnpm-workspace.yaml biome.json tsconfig.json" \
     scripts/workspace-dev/ws.sh up <name>
   scripts/workspace-dev/ws.sh run <name> -- pnpm install --offline --frozen-lockfile
   scripts/workspace-dev/ws.sh run <name> -- sh -c 'cd web/console && pnpm exec vitest run --maxWorkers=1'
   ```

5. **Clean up.** `scripts/workspace-dev/ws.sh down <name>`. Workspaces also expire at the TTL.

## Rules

- Never put a secret in a command line: it is written to the audit log. A workspace has none.
- A workspace is capped by the Environment's Quota; if `create` fails with `QuotaExceeded`, free
  one with `down` first. Do not raise the Quota to fit more workspaces on a small Kind.
- Several agents at once: one workspace each, with non-overlapping paths. Two agents editing the
  same file is a merge problem this flow does not solve (Phase 3 "unconfirmed").

## `db/...` against a Postgres Application

`db/internal/dbtestutil` starts no container when `MINERVA_TEST_POSTGRES_URL` is set: each test gets its
own database (`CREATE DATABASE`, dropped afterwards) on that server. A workspace reaches a Postgres
Application of its Environment with `--application` (ADR-0174, ADR-0177). Checked on Kind 2026-12-20
(`./db/`, `secretrepo`, `auditrepo`, `organizationrepo`).

1. A worker Application with an internal port. The official image starts as root, which the Environment
   refuses, so build one that does not (a Build context holding only this Dockerfile):

   ```dockerfile
   FROM postgres:18-alpine
   USER 70
   ```

   ```sh
   minerva builds trigger --builder buildkit --upload-dir <dir> --repository pgtest --wait
   minerva applications create --name pgtest --kind worker
   minerva releases create --application pgtest --build <build-id> --port 5432 --env POSTGRES_PASSWORD=<throwaway> --promote --wait
   ```

2. A workspace that may reach it, then the tests (serialise the packages: they share one server):

   ```sh
   WS_CREATE_ARGS="--application pgtest:5432" scripts/workspace-dev/ws.sh up <name>
   scripts/workspace-dev/ws.sh run <name> -- env MINERVA_TEST_POSTGRES_URL='postgres://postgres:<password>@pgtest:5432/postgres?sslmode=disable' go test -count=1 -p 1 ./db/ ./db/secretrepo/
   ```

The role must be allowed to `CREATE DATABASE`. Roles belong to the server, so a migration that creates one
has to be idempotent (`000010_create_iam_authz_readonly_role` is). On the Kind stack, if the Release shows
`ImagePullFailed` with `lookup registry-admin.registry.svc.cluster.local`, the node lost its `/etc/hosts`
entry: append the ClusterIP of `svc/registry-admin` (namespace `registry`) to `/etc/hosts` of each node.
