# Runbook

Production deployment units and the first-release switch-over list: [`production-deployment-units.md`](production-deployment-units.md).

> **Scope note:** minerva is not released and has no production environment. The deployment path is
> `deploy/helm/` and the helmfiles in `deploy/helmfile/` (see the deployment units document above, which
> also lists what is installed by hand). Management processes expose TCP probes, not `/healthz`-style HTTP
> endpoints; Prometheus rules are in `deploy/helm/prometheus/rules` and Alertmanager delivery is set in
> that chart. Most day-to-day procedures in this runbook were exercised on the Kind dev stack and have not
> been rehearsed in production.


## Index: where each section lives

The detailed procedures are split by area under [`runbook/`](runbook/). Other documents cite sections by name (for example "Workload cluster capacity alerts"); look the name up here.

- **[Audit Log Service](runbook/audit-log.md)**
  - Audit Log Service
      - PubSub Service on the kind stack
      - Database Service on the kind stack
      - Function (Knative) on the kind stack
      - Metering Service on the kind stack
    - Routing Service on the Kind stack (custom domains)
    - Registering the permission catalog in IAM
    - Adding an ingest sender (the `minerva-audit-ingest` audience)
    - Local stack
    - Small-scale layout has no redundancy
    - Settings that must match the topology
- **[Container Registry (zot + registry-admin)](runbook/container-registry.md)**
  - Container Registry (zot + registry-admin)
    - zot's S3 credentials (registry-s3-credentials sidecar)
    - Local dev (`make dev FEATURES=application`)
    - Rotating the token signing key
    - Handing the kubelet its pull credential
    - Pull-through cache on a workload cluster (ADR-0151)
- **[Storage Service](runbook/storage.md)**
  - Storage Service (storage-admin / storage-controller / SeaweedFS)
    - Browsing objects from the Web Console (ADR-0101)
- **[Application execution platform: orchestrator, build, release, etcd, noisy-neighbor limits](runbook/application-execution.md)**
  - Application execution platform (orchestrator / build / release)
    - Orchestrator (`cmd/orchestrator`)
    - Application webhook (`cmd/application-webhook`)
    - Private repositories: Git credentials and the GitHub App (ADR-0121)
    - Build (`cmd/build-admin`, `cmd/build-controller`)
    - etcd capacity (CRDs are the database, ADR-0082)
    - etcd snapshot, backup and restore (ADR-0082)
    - Off-cluster replication of in-cluster backups (OPS-03, ADR-0137)
    - Rollout (Flagger + Traefik)
  - Noisy-neighbor limits (multi-tenant isolation)
- **[Workload clusters: reaching the Platform, capacity, quota, cluster states](runbook/workload-clusters.md)**
    - Workload clusters reaching the Platform (ADR-0097)
      - Tenant hostnames per workload cluster (ADR-0080 decision 6)
    - Workload cluster capacity and quota (ADR-0097)
      - Cluster states (ADR-0146)
      - Workload cluster capacity alerts (ADR-0146)
      - Tenants calling their own cluster's public URLs (SEC-018)
      - Trusted proxies on the web entryPoint
      - Adding a node to a workload cluster (ADR-0146)
- **[FaaS (Function / Knative Serving)](runbook/function.md)**
  - FaaS (Function / Knative Serving)
    - Triaging a Function that does not respond
    - Leaked Revisions (Revision GC)
    - Activator and the Knative control plane
    - Upgrading Knative
- **[Routing, PubSub, KV, Database, Metering and AI services](runbook/managed-services.md)**
  - Routing Service (custom domains)
  - PubSub Service (local development)
    - PubSub Service (operations)
  - KV Service (Valkey)
  - Workspace Service
  - Database Service (CloudNativePG)
  - Metering Service (local development)
  - AI Service (local development)
  - Manifest Service (local development)
  - Secret Service (local development)
  - Secret Service (operations)
  - AI Service (operations)
  - Metering Service (operations)
- **[Incidents, key rotation, offboarding and recovery](runbook/incidents-and-recovery.md)**
  - Login IdP master-key rotation (ADR-0120)
  - Sealed values written before the AAD encoding change (ADR-0153)
  - Project deletion does not progress (ADR-0074)
  - Offboarding a person or a compromised account (ADR-0139)
  - Platform unreachable from the workload clusters (ADR-0142)
  - IAM Admin ↔ Hydra dependency (startup order and outage blast radius)
    - Platform Postgres: point-in-time restore (TST-04, drilled on Kind 2026-11-20)
    - SeaweedFS: losing a volume server (TST-04, drilled on Kind 2026-11-20)
    - Dedicated Storage cluster (SeaweedFS apart from the Platform)
    - When a workload cluster fails

Kept in this file: starting and stopping the local stack, health checks, common issues, rollback, alerting.

## Starting / stopping the local stack

```sh
make dev-up        # Postgres, Valkey, Hydra (docker-compose.yml) + migrations
make dev           # iam-authz, iam-nodeagent, iam-admin, traefik, both web consoles (goreman, foreground)
make dev-down      # stop infra containers, keep data volumes
make dev-down-v    # stop infra containers, wipe data volumes (Postgres/Hydra state)
```

To see traces (not started by `make dev-up`, so it never affects that default flow's speed/resource
usage): `docker compose --profile observability up -d` starts an OTel Collector plus Jaeger
(`deploy/dev/compose/otel-collector/local-config.yaml`), then set `OTEL_EXPORTER_OTLP_ENDPOINT=127.0.0.1:4317`
in `.env` before `make dev`/`goreman start` - Jaeger UI is at http://localhost:16686.

One-time bootstrap after the first `make dev` (see README's "Local development (full stack)" for
the full explanation of why these must run after, not before, `goreman start`):

```sh
make seed           # registers IAM's permission_keys, prints owner_role_id
make dev-bootstrap  # provisions IAM Admin's and Project Service's ServiceAccounts + Hydra credentials
```

### The whole stack inside kind (Helm only)

Instead of host processes, every core service can run in the `minerva-dev` kind cluster from the production
charts (design: `docs/design/kind-stack-design.md`; progress: `docs/todo/kind-stack-implementation-todo.md`):

```sh
make dev-cluster-up       # the cluster itself (once)
make dev-stack-up         # helm upgrade --install in dependency order; idempotent, ~3 min
make dev-stack-forward    # foreground: Traefik web :8000, Operator :8001, Hydra public :4444 on localhost
make dev-stack-bootstrap  # after an Operator login on the `kind` CLI profile: ServiceAccounts, trust, catalogs
make dev-stack-down       # remove the releases and generated Secrets (the cluster stays)
```

Multi-cluster (ADR-0097; the Platform cluster plus workload-only kind clusters, about 9GB for two; design:
`docs/architecture/cluster-topology-design.md`, progress: `docs/todo/multi-cluster-helm-implementation-todo.md`):

```sh
make dev-multicluster-up         # Platform cluster + each WORKLOAD_CLUSTERS (default minerva-dev-wl2), then the stack wired to them
make dev-stack-forward           # keep running, as above
make dev-multicluster-bootstrap  # like dev-stack-bootstrap, also registering the workload clusters' ServiceAccounts
make dev-multicluster-down       # delete the workload clusters only; the Platform cluster and its NATS state stay
```

- `WORKLOAD_FEATURES` (default `database`, the only feature) is what the workload clusters run. Knative is not a
  feature: the orchestrator's pre-install hook always installs it.
- After the first `dev-multicluster-up`, a plain `stack.sh up` without `DEV_WORKLOAD_CLUSTERS` refuses to run while
  `platform-expose*` Services exist (set `DEV_REMOVE_PLATFORM_EXPOSE=1` to remove them on purpose).

- Always use the dedicated kubeconfig (`export KUBECONFIG=~/.local/state/minerva/dev-cluster/kubeconfig`).
- Login needs `~/.local/state/minerva/dev-cluster/login.env` (mode 0600; `BOOTSTRAP_OPERATOR_EMAIL` plus at least one
  provider: `LOGIN_GOOGLE_CLIENT_ID` / `LOGIN_GOOGLE_CLIENT_SECRET` and/or `LOGIN_GITHUB_CLIENT_ID` /
  `LOGIN_GITHUB_CLIENT_SECRET`) and the redirect URL `http://localhost:8000/iam/login/callback` registered at each
  provider (for GitHub: the OAuth App's "Authorization callback URL"). Without it the stack installs with no login.
  Without `login.env`, the repo `.env` is used instead (the `google`/`github` client ids in `IAM_ADMIN_LOGIN_PROVIDERS`,
  `LOGIN_*_CLIENT_SECRET`, `IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL`); `login.env` wins when both exist.
  GitHub only offers a verified primary email, which must match `BOOTSTRAP_OPERATOR_EMAIL` for the first Operator login.
- Images are built into the node only for releases whose values name `ghcr.io/minerva/`; `FORCE_BUILD=1` rebuilds.
- The stack needs about 7 GB free. If the API server stops answering, wait: memory pressure pauses it briefly.
- Troubleshooting: `invalid ownership metadata` on install means a hand-made resource is in the way; delete it and
  re-run. A pod that cannot reach another service is usually a `clientFrom` / `internalFrom` entry missing in
  `deploy/dev/cluster/stack-values/`. A client service that never uses iam-nodeagent's socket falls back to
  iam-authz silently; to prove the socket works, point its `*_AUTHZ_FALLBACK_ADDR` at `127.0.0.1:1` and call a
  permission-guarded RPC.

#### Tracing on the kind stack

Tracing is off by default, because Jaeger alone holds about 500MB. `DEV_TRACING=1 make dev-stack-up` installs `jaeger`
(Badger on a 1Gi PVC) and a single `otel-collector` in `monitoring`
(`docs/todo/kind-stack-observability-implementation-todo.md`) and restarts every service so that it exports spans.
Set it on every run that should keep tracing (`make dev-stack-bootstrap` runs `stack.sh up` too): a run without it
stops the exports and removes both releases with the stored traces. With `DEV_TRACING=1`, `stack.sh` passes `otlpEndpoint`
(`http://otel-collector.monitoring.svc.cluster.local:4317`, `OTLP_ENDPOINT` in `stack.sh`) to every chart that has one,
so a values file never sets it.

- **Jaeger UI**: `make dev-stack-forward` forwards it (`kubectl -n monitoring port-forward svc/jaeger 16686:16686`), then http://localhost:16686. Query API:
  `/api/v3/services`, `/api/v3/traces?query.service_name=...` (Jaeger v2 has no `/api/services`).
- **What shows up**: one trace per request across the Go services (e.g. `project create` spans project-admin,
  iam-admin, iam-authz, organization-admin and notification-worker). Traefik exports spans too (`traefik.tracing.otlp`
  in `stack-values/traefik.yaml`; service name `traefik`). A Traefik upgrade replaces its Pod and kills the 8000/8001
  port-forwards, so restart them (`stack.sh forward`).
- **Best effort**: with the Collector scaled to 0, `minerva projects create` still succeeds; spans are dropped.
- Never wrap `stack.sh` in `flock tmp/air-build.lock`: it takes that lock itself and would wait on its own parent.

#### Execution platform on the kind stack

The same `dev-stack-*` targets also install the execution platform (`docs/todo/kind-stack-exec-platform-implementation-todo.md`):
`paas-crds`, Traefik with the `apps` entryPoint, Prometheus, Flagger, zot + registry-admin, config / application /
release / build / orchestrator, workload-auth, workloadobs-admin, VictoriaLogs + Fluent Bit and kube-state-metrics.
`dev-cluster-up` is cluster infrastructure only (kind, Cilium, gVisor, admission policies, cert-manager, SeaweedFS).
It cannot share a cluster with the goreman path (`make dev FEATURES=application`): both create the same zot objects.

- **Start / stop**: `make dev-stack-up`, then `make dev-stack-forward` (keep it running), then
  `make dev-stack-bootstrap` once per cluster (registers the execution services' ServiceAccounts, replaces the
  placeholder Hydra Secrets, imports the permission catalogs, writes the kubelet pull credential into each node's
  containerd config). `dev-stack-down` removes the releases and waits for the namespaces to disappear.
- **Reach an Application**: `kubectl -n traefik port-forward svc/traefik 8443:443`, then
  `curl -k --resolve <host>:8443:127.0.0.1 https://<host>:8443/` (default hostnames end in `apps.localtest.me`).
- **Source changed but the pod runs old code**: `stack.sh` builds an image only when it is missing. Use
  `FORCE_BUILD=1 make dev-stack-up`, then re-run `dev-stack-bootstrap` (grantable roles are registered when the
  catalog is imported; skipping it gives `not declared by "<service>"` PermissionDenied).
- **Release stays `RollingOut` / pod Running but not Ready**: a Build artifact does not get `PORT` injected; pass
  `--env PORT=<port>`. The previous Release keeps serving meanwhile.
- **`ImagePullBackOff` from zot**: check that the node runs the credential provider (`deploy/dev/cluster/credential-provider.sh`; `/etc/kubernetes/credential-provider.yaml` exists and kubelet has `--image-credential-provider-config`),
  that iam-admin's `workloadIdentity.pullAudience` equals the plugin's audience, and that registry-admin has `iam.platformAdminAddr` set
  (without it `/token` answers 401 to every Pod token). Delete the pod by name afterwards; back-off is long.
- **Build stuck *In progress* (reason `Pending` / `Running`)**: `kubectl logs <build-pod> -c push` and the build-controller log. Failures
  back off exponentially, so `rollout restart deploy/build-controller` after a fix. A failed Build cannot be re-run;
  trigger a new one. `LogsArchived=False` with `ArchiveFailed` points at the SeaweedFS NetworkPolicy.
- **Canary never fails**: without `--analysis-profile default` the Canary only shifts weights. Rollback of a failing
  Release takes about 5 minutes (threshold 10 x 30 s).
- **`stack.sh forward` dies with `lost connection to pod`** after bootstrap recreates Traefik/Hydra pods; the CLI then
  says "not authenticated". Restart the forward (wrap it in a restart loop) instead of logging in again.
- **`helm upgrade --reuse-values` with a new values key** renders empty strings for chart defaults; pass it with `--set`.

## Health checks / "is it up" (no automated endpoints - manual checks only)

There are no `/healthz`-style HTTP endpoints. The Helm charts give the management processes TCP readiness/liveness probes (`kubectl get pods` shows them); for the local dev stack, to check a
given process is actually serving:

| Process | How to check |
|---------|--------------|
| `iam-authz` | goreman pane shows no crash loop; `IAM_NODEAGENT_BACKEND_ADDR`/`localhost:9095` accepts gRPC connections |
| `iam-nodeagent` | Socket file exists at `IAM_NODEAGENT_SOCKET_PATH` (default `/tmp/minerva-iam-authz.sock`) |
| `iam-admin` | `curl -i http://localhost:8081/` (or any registered route) returns a response rather than connection-refused |
| `project-admin` | goreman pane shows no crash loop; a `CreateProject` call via the CLI/Operator Console succeeds rather than failing on credentials |
| `traefik` | `:8000` (public) and `:8001` (internal) accept connections; `deploy/dev/traefik/local/*.yml` defines the routers |
| `web/console`, `web/operator-console` | `http://localhost:5173` / `:5174` load in a browser |

All `air`-supervised Go processes (`iam-authz`, `iam-nodeagent`, `iam-admin`) write build output to
`tmp/` (gitignored) - if a service is stuck after a build error, check that directory's
`build-errors.log` or the goreman pane's own output first.

## Common issues and fixes

| Symptom | Likely cause | Fix |
|---------|--------------|-----|
| Docker-dependent tests (`db/...`, `e2e/...`) fail or hang, but `docker info` reports success | WSL2 + Docker Desktop integration can silently drop between sessions (AGENTS.md) | Run one integration test (e.g. `go test ./db/cache/...`) to confirm Docker actually works before assuming it's available; if it's down, fall back to `miniredis` (RESP-protocol fake, works with the valkey-go client) for Valkey-only work and `go build`/`go vet` for Postgres-dependent code, noting the gap in any TDD evidence |
| Every Connect/gRPC call to `iam-admin` or `IamPlatformAdminService` fails `Unauthenticated` | Call reached the handler without going through Traefik's ForwardAuth chain first (direct dial, or through the wrong entrypoint) | Always call through Traefik - public surface via `:8000`, `IamPlatformAdminService`/Operator-only RPCs via the internal `:8001` entrypoint (ADR-0022) - never dial `iam-admin` directly |
| `project-admin` starts but every `CreateProject` fails with credentials that don't exist | `.env.example` ships `PROJECT_ADMIN_*` as non-empty placeholders (`replace-with-...`) so the process boots, but `goreman` snapshots `.env` once at its own startup and never re-reads it | After running `make seed` / `make dev-bootstrap` (which writes the real values into `.env` itself), run `goreman run restart project-admin` (not a full restart) to pick them up |
| Every write RPC on IAM Admin (including a legitimate Strategos's) is denied | `make seed` was never run, or ran before `admin.AllPermissionKeys` changed | Run `make seed`; `CheckPermission` fails closed on an unrecognized `permission_key` by design (ADR-0012) |
| Can't register a trusted ServiceAccount from the CLI/Operator Console | There is deliberately no self-registration path (ADR-0025) | Only a human Platform Operator can call `trusted-system-services register` / use the Operator Console's `/trusted-system-services` screen |
| `EnableService`/`CreateProject` fails with `FAILED_PRECONDITION: the calling service account belongs to no service` | The service's trusted ServiceAccount was registered without a service group (ADR-0098), so IAM has no group to grant its RoleBinding to | Register it again with the group: `minerva-operator trusted-system-services register --service-account=<id> --service-name=<name> --operator-endpoint=<addr> --service-group=<service>` (registering again keeps the original `granted_by`/`granted_at`) |
| `EnableService` fails with `PERMISSION_DENIED: the role is not among the calling service's declared grantable ...` or `FAILED_PRECONDITION: ... has no declared grantable roles yet` | IAM checks every self-granted role against the `grantable_roles` the service declared in `DescribeCatalog` (ADR-0098); the declaration is stale or was never pulled. A deploy that adds a role the service grants must re-register the catalog | Run `minerva-operator trusted-system-services init-catalog --service-name=<name>` (part of the deploy procedure whenever a service's catalog or `grantable_roles` changes), then retry |
| Login redirect to the identity provider fails locally, or `/iam/login` answers 503 `no login provider is enabled` | `IAM_ADMIN_LOGIN_PROVIDERS` is empty, or its `client_id` is a placeholder, or the redirect URI isn't registered with the provider | Register `http://localhost:8081/iam/login/callback` as the redirect/callback URL of a real Google OAuth client or GitHub OAuth App and fill in `IAM_ADMIN_LOGIN_PROVIDERS` and the env var its `client_secret_ref` points at (ADR-0120). `GET /iam/login/providers` lists what IAM Admin currently offers |
| iam-admin exits at boot with `validate login providers` or `load secret encryption keys` | A `client_secret_ref` (`env:`/`file:`) is unset or empty, an issuer isn't `https` / resolves to a private address, or `IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF` doesn't resolve to a base64 32-byte key | Fix the named provider or key; errors never print secret values. For a local mock IdP only, set `IAM_ADMIN_LOGIN_ALLOW_INSECURE_IDP=true` |
| Login fails with `invalid login state` (HTTP 400) | The `iam_login_state` cookie is missing, expired (10 min) or from another browser/key: third-party cookie blocking, a login left open too long, or `IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF` changed between the login start and the callback | Start the login again from the application; if it persists behind a proxy, make sure `/iam/login*` cookies pass through unchanged |
| You're not recognized as a Platform Operator after logging in | `IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL` wasn't set to the email you logged in with before your first login | Set it in `.env` and log in again with that exact email (design doc 10.4); there's no way to self-promote after the fact without an existing Operator granting it |
| A sender's `RecordEvents` fails on `audit-writer` | The `minerva.audit.ingest.auth.rejected` counter (`reason` label) says why: `missing_token` (no `authorization` header), `invalid_token` (signature/issuer/audience/expiry: check the sender requests the ingest audience, not the gateway's), `not_trusted_service` (the sender's ServiceAccount is not registered as a trusted system service), `source_mismatch` (an event's `source_service` differs from the token's `service_name`; the whole request is refused) | Fix the sender, not the writer. Register the sender through the Operator (ADR-0025) and request a new `client_credentials` token afterwards (ADR-0049 TTL applies) |
| A newly granted Platform Operator / trusted ServiceAccount is still refused, or a revoked one still works | Platform status is carried in the access token (ADR-0049), so a grant or revocation only takes effect when the next token is issued - up to the access token TTL of 10 minutes (a user's refresh also reissues it) | Wait for the next token issuance: log in again or let the client refresh, and for a ServiceAccount request a new `client_credentials` token. There is nothing to invalidate on the server side. To confirm what a token carries, decode its `ext` claim (`is_operator`, `trusted_system_service`, `service_name`) |
| A PROJECT-scope notification event raised for the internal Project (`00000000-0000-0000-0000-000000000000`, ADR-0025 Decision 1) never fans out, or notification-worker logs a permission error resolving RoleBindings for it | The internal Project never goes through `CreateProject`, so nothing ever ran `CoreServiceEnabler` for it - notification-worker's own trusted ServiceAccount never received the `iam.security.reviewer` RoleBinding that grant needs (ADR-0057) | Run `minerva-operator bootstrap enable-internal-project-core-services` once (idempotent, safe to re-run - also wired into `scripts/dev-bootstrap.sh` right after notification-worker comes up). Re-run it whenever a new `CoreServiceEnabler` is added to `services/project/project_service.go`, since existing internal-Project grants don't retroactively pick up a new one |
| An RPC of an OPT_IN service (storage, config, build, ...) fails `FAILED_PRECONDITION: service "storage" is not enabled on project ...; enable it with EnableService first` | ADR-0100: IAM drops the permissions of every OPT_IN service a Project has not enabled, so the caller holds the permission but the Project has not enabled the service (a caller without the permission gets a plain `PERMISSION_DENIED`, which never reveals which services the Project has enabled) | Enable it: `minerva projects services enable <service>` (or the Services page in the Web Console). The change reaches IAM over NATS (Project Service publishes `PROJECT_SERVICES`, IAM Admin applies it and invalidates the Project's L2 entries) and then L1's 5 second TTL, so retry after a few seconds |
| Every OPT_IN service is refused `FAILED_PRECONDITION` for every Project, including ones that did enable it | IAM never heard the Project's enabled services: `IAM_ADMIN_NATS_URL` and/or `PROJECT_ADMIN_NATS_URL` is unset (iam-admin logs "project services subscription is off"), NATS is down, or iam-admin/project-admin were not restarted after setting them | Set both to the NATS address (`make dev-bootstrap` writes `nats://localhost:4222` into `.env`, then restart `make dev`). project-admin reconciles once at startup and then hourly, so existing enablements reach IAM on restart without any new change; a lost message heals on the next reconcile |
| CLI calls wait about 30 s and fail `resolve credentials: auth: wait for access token: context deadline exceeded`, for every user, starting some minutes after an incident | No `iam-admin` replica is serving. Calls with a still valid access token keep working; Hydra cannot issue or refresh one because its token hook is in `iam-admin`, so each client stops when its token expires (10 min at most) | Bring `iam-admin` back; clients recover on their next call, without logging in again. The chart runs 2 replicas with a PodDisruptionBudget to prevent this; accepted as is (TST-12, 2026-12-24) |

## Rollback procedures

No production deployment exists, so there is no deployment rollback procedure to document yet.
For local development, the only "rollback" surfaces are:

- **Code**: standard git revert/reset of the commit that introduced the regression.
- **Local data**: `make dev-down-v` wipes Postgres/Hydra volumes entirely (there is no
  point-in-time restore - this is a destructive reset, not a rollback); a lost
  `PROJECT_ADMIN_HYDRA_CLIENT_SECRET` is recovered via `minerva-operator service-accounts
  rotate-secret <id>` (`make dev-bootstrap` only rotates it for you when the corresponding `.env`
  value is still an unfilled `replace-with-...` placeholder), not by rolling back.

## Alerting and escalation

The `prometheus` chart runs Alertmanager, which sends every alert to one Discord or Slack webhook
(`alertmanager.receiver`). `Watchdog` always fires and is sent there every
`alertmanager.heartbeat.interval`. There is no on-call rotation or paging integration.

**Monitor from outside the cluster.** A chat heartbeat only helps if someone notices that it
stopped. For production, point a dead man's switch outside the cluster (any service that alerts
when a periodic HTTP POST stops) at the Watchdog:

1. Create a Secret in the Prometheus namespace with the monitor's ping URL under `ping-url`
   (`wire.sh prereqs platform` makes `alertmanager-heartbeat` from `ALERTMANAGER_HEARTBEAT_URL` in `.env`).
2. Set `alertmanager.heartbeat.externalSecret.name` to it. The monitor is pinged every
   `externalSecret.interval` (5m), apart from the chat's own heartbeat (`heartbeat.interval`, 1h).
   In the monitor, set the period to that interval and the grace to two or three of them.
3. Allow Alertmanager's egress to the monitor if the cluster restricts it.
4. Check it: scale **Prometheus** to 0 and confirm the monitor alerts, then scale it back.
   Alertmanager keeps pinging for a few minutes more, until the last Watchdog it was given expires
   (measured locally: 2 minutes), so expect the alert after that plus the monitor's period and grace.

This covers a stopped Prometheus or Alertmanager, and a cluster that is down. It does not probe
the public endpoints from outside.
