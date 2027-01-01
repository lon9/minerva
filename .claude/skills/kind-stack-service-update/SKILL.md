---
name: kind-stack-service-update
description: "Use when Go, chart or values changes need to reach a service already running in the Kind dev stack (minerva-dev) — 'pod runs old code', 'rebuild and redeploy iam-admin', after editing cmd/ or services/, deploy/helm/<chart> or deploy/dev/cluster/stack-values, or when a rebuilt image does not seem to take effect, a grantable role is 'not declared by', or a new service must be added to the stack"
metadata:
  version: "1.0.0"
  source: local-git-analysis
  analyzed_commits: "300"
---

# Updating a service on the Kind dev stack

The stack (`make dev-stack-up` → `deploy/dev/cluster/stack.sh`) installs every
service as a Helm release from `deploy/helm/<chart>` with
`deploy/dev/cluster/stack-values/<release>.yaml`. Images are tagged
`ghcr.io/minerva/<svc>:0.1.0` (`IMAGE_REGISTRY` / `IMAGE_TAG`) and reach the nodes
with `kind load`, never through a registry.

## Why a plain `stack.sh up` is not enough

- `load_images` builds an image **only when it is missing** locally. Edited Go
  source is ignored unless `FORCE_BUILD=1`.
- The tag never changes (`0.1.0`) and charts set no `imagePullPolicy`, so
  `helm upgrade` renders an identical Deployment and **does not restart the Pod**
  even after a new image was loaded. A restart is a separate step.
- Rebuilt services re-register their permission catalog only through bootstrap.

## Procedure

Run the Kind preflight first (`kind-stack-preflight` skill: kubeconfig, cluster,
forwards on 8000/8001/4444). Then:

### A. Go code changed (one or a few services)

```sh
export KUBECONFIG=$HOME/.local/state/minerva/dev-cluster/kubeconfig
cd "$(git rev-parse --show-toplevel)"
make dev-stack-redeploy SVC="iam-admin project-admin"     # = deploy/dev/cluster/redeploy.sh <release>...
deploy/dev/cluster/redeploy.sh --dry-run iam-admin         # print the plan, touch nothing
```

`SVC` takes **release** names (first column of
`deploy/dev/cluster/stack-values/releases.tsv`), not binary names. For each
release the script builds every `ghcr.io/minerva/*` image its values file names
(`flock tmp/air-build.lock make image-<svc>`; function: admin + dispatcher,
orchestrator: + function-invoker, zot: the credentials sidecar, web-console:
`image-web-console`), runs `kind load docker-image`, restarts every
Deployment/StatefulSet/DaemonSet Helm installed for the release, waits for the
rollout and lists the Pods' start times. It refuses releases that ship no minerva image
(postgres, hydra, ...): those are `stack.sh up` territory.

Do not wrap it in `flock tmp/air-build.lock` (it takes that lock itself).

It builds images, so it takes minutes (more than the default 120 s Bash timeout when several
releases are listed). Run it with the Bash tool's `run_in_background: true` directly (no
`nohup`/`setsid`/`&` inside, or the completion notice fires for the wrapper, not the job), and follow
the `background-command-wait-and-status` skill for waiting and reporting. For a workload cluster,
prefix `DEV_CLUSTER_NAME=minerva-dev-wl2`; a release that exists in both `releases.tsv` and
`releases-workload.tsv` (e.g. `build-controller`) must be redeployed once per cluster that runs it.

### B. Chart or values changed (no code change)

```sh
deploy/dev/cluster/stack.sh up        # or: make dev-stack-up
```

Idempotent `helm upgrade --install` in `releases.tsv` order. Changed templates
roll Pods on their own. To upgrade one release only:

```sh
helm upgrade --install <release> deploy/helm/<chart> -n <ns> \
  -f deploy/dev/cluster/stack-values/<release>.yaml --wait --timeout 5m
```

**Never run a bare `helm upgrade -f stack-values/<release>.yaml` by hand**: it silently
drops what `stack.sh` layers on top. For example, on a stack with tracing (`DEV_TRACING=1`), without
`--set-string otlpEndpoint=...` the rendered Deployment loses
`OTEL_EXPORTER_OTLP_ENDPOINT` and Pods roll (a spurious rollout is the symptom).
Compare with `diff <(helm get manifest R -n NS --revision A) <(helm get manifest R -n NS --revision B)`.
Prefer `stack.sh up`; if you must go per release, copy the flags below.

Caveats: the loop adds `--set-string otlpEndpoint=http://otel-collector.monitoring.svc.cluster.local:4317`
for charts with an `otlpEndpoint` value (only with `DEV_TRACING=1`; without it Traefik gets
`--set traefik.tracing.otlp.enabled=false`) and layers `$STATE_DIR/stack-secrets/overlays/<release>/*.yaml`
(login providers, GitHub App) last — pass those yourself or use `stack.sh up` for
releases that depend on them (`iam-admin`, `application-admin`). Do not use
`--reuse-values` with a new values key (chart defaults render as empty strings);
use `--set`.

### C. Everything stale, or several services changed

```sh
FORCE_BUILD=1 make dev-stack-up       # rebuilds all images, reloads changed ones
```

Then run `make dev-stack-redeploy SVC=...` for the releases whose code changed,
because the Pod spec did not change.

### D. After the rollout

- **Permission catalog / grantable roles changed** (new RPC permission key, new
  role): `make dev-stack-bootstrap` (idempotent; needs a logged-in Operator on the
  `kind` CLI profile). Skipping it gives `not declared by "<service>"`
  PermissionDenied. For pubsub-admin also rerun `init-catalog`.
- **A trusted ServiceAccount's Hydra client** is a `bootstrap-placeholder` Secret
  until bootstrap ran; `invalid_client` from a service means bootstrap has not run.
- **`stack.sh up` recreates `svc/zot`, and restarts Traefik/Hydra**: kubelet pulls
  answer 401 until bootstrap is rerun, and the 8000/8001/4444 port-forwards die
  (`lost connection to pod`; the CLI then says "not authenticated"). Re-check with
  the preflight and restart the forwards yourself.
- Verify: `kubectl -n <ns> get pods`, `kubectl -n <ns> logs deploy/<svc> --tail=50`,
  and confirm the Pod picked up the new image:
  `kubectl -n <ns> get pod -l app.kubernetes.io/name=<svc> -o jsonpath='{.items[*].status.containerStatuses[*].imageID}'`
  against `docker image inspect ghcr.io/minerva/<svc>:0.1.0 --format '{{.Id}}'`
  (Docker's containerd store may report a different digest form; the Pod's
  `startTime` after your rebuild is the reliable signal).

## Adding a new service to the stack

Data, not code: add `stack-values/<release>.yaml`, a line in
`stack-values/releases.tsv` (order matters, `TestInstallOrder` checks it), then
`stack.sh` provisioning (Secrets, `ensure_secret_if_absent … bootstrap-placeholder`
for its Hydra client) and `bootstrap.sh` (trusted SA + catalog). Write the values
invariant test first (`stack-values/*_test.go`, RED), then `stack.sh up`.
Add the binary name to `IMAGE_SERVICES` in the Makefile.

## Rules and traps

- **Never wrap `stack.sh` in `flock tmp/air-build.lock`**: it takes that lock for
  its builds and deadlocks on its own parent. Wrap only direct `make image-*`.
- `stack-values/redeploy_test.go` guards the script's plan (`--dry-run`); extend it
  when a release needs special handling.
- Never `go build|vet|test ./...` (AGENTS.md hook); scope to the packages changed.
- Do not mix this Helm path with the goreman path (`make dev FEATURES=application`); both create
  the same zot objects.
- `pkill -f` kills your own shell; stop forwards by PID.
- Do not tell the user to run these steps; run them, then report which Pods
  restarted and whether bootstrap was needed.
