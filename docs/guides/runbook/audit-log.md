# Runbook: Audit Log Service

Part of the [Runbook](../RUNBOOK.md); the index there maps section names to files.

## Audit Log Service

Design: [audit-log-design.md](../../design/audit-log-design.md); progress: [audit-log-implementation-todo.md](../../todo/audit-log-implementation-todo.md).
`audit-admin` (query API) and `audit-writer` (ingest) serve their RPCs (Phases 3-4; see the todo for
what is still pending) and shut down gracefully. Both are in the Procfile, but opt-in: `make dev`
does not start them (ClickHouse is off by default, see "Local stack" below) - use `make dev FEATURES=audit`
instead once `make dev-up FEATURES=audit` has brought up and migrated ClickHouse.

`audit-admin` has **two listeners**: `AUDIT_ADMIN_HTTP_ADDR` (`:8086`, the tenant `AuditService` and
`/metrics`) and `AUDIT_ADMIN_PLATFORM_HTTP_ADDR` (`:8088`, `AuditPlatformAdminService` only). The second is
Operator-only (the `is_operator` claim, ADR-0049, no IAM call) and must never be reached through the
public `:8000` entrypoint: it is routed by `deploy/helm/traefik/dynamic/audit-platform-routers.yml` on the internal
`:8001` entrypoint, behind ForwardAuth. Call it through `:8001`, not directly, or the guard sees no
`X-Minerva-Principal-*` headers and every call fails `Unauthenticated`. If either listener stops, the
process stops the other one too.

The internal `:8088` listener also serves `ServiceOperatorService` (ADR-0029), so IAM can pull Audit
Log Service's permission catalog (`audit.events.read` reader-tier, `audit.retentionpolicies.read`/`update` writer-tier; no
predefined roles). It is guarded by platform status claims (`is_operator` or
`trusted_system_service`) and is never on the public listener.

#### PubSub Service on the kind stack

`make dev-stack-up` also installs `nats-tenant` (`nats-tenant`, one server, 1Gi) and `pubsub-admin` (`pubsub`)
(`docs/todo/kind-stack-pubsub-implementation-todo.md`). `nats-tenant` is the Tenant NATS (operator mode), a different cluster
from the core `nats`. Do not run `make dev-up FEATURES=pubsub` / `make dev FEATURES=pubsub` on the same cluster (that is the host-run path).

- **Secrets**: `stack.sh` runs `scripts/pubsub-dev-nats -production` before `nats-tenant` installs. It creates
  `nats-tenant/nats-tenant-auth` and `pubsub/nats-system-creds`, and leaves a finished setup alone: the system account's
  keys exist nowhere else. To start over, delete both Secrets, the signing-key Secrets in `pubsub` and the `nats-tenant`
  PVC together.
- **Bootstrap**: `make dev-stack-bootstrap` registers the `pubsub` trusted ServiceAccount, replaces the placeholder
  `pubsub/pubsub-admin-hydra-client` and imports the `pubsub` permission catalog. Rerun
  `minerva-operator trusted-system-services init-catalog --service-name=pubsub` after rebuilding the image.
- **Use**: `minerva --profile kind project services enable pubsub --wait`, then `minerva pubsub topics create`,
  `subscriptions create`, `messages publish` / `peek`, `credentials issue`. `credentials issue` returns the in-cluster
  URL; from the host use `kubectl -n nats-tenant port-forward svc/nats-tenant 14222:4222`.
- **E2E**: `go test ./e2e/devcluster/ -run TestPubSubOnKindStack -count=1` (needs `stack.sh forward` and `minerva auth login --profile kind`; it port-forwards `nats-tenant` itself and skips when unreachable).
- **Separate NATS cluster (`DEV_NATS_CLUSTER`)**: put the Tenant NATS in another kind cluster ([design](../../design/tenant-nats-cluster-separation-design.md)). Order: (1) `DEV_NATS_CLUSTER=minerva-dev-wl2 stack.sh up` on the Platform: it skips the `nats-tenant` release, writes the `pubsub-admin` overlay (`nats://minerva-dev-wl2-control-plane:30422`) and runs `pubsub-dev-nats` with both contexts (`nats-tenant-auth` into the NATS cluster, keys and `nats-system-creds` stay in the Platform); (2) `DEV_CLUSTER_NAME=minerva-dev-wl2 stack.sh nats` installs `nats-tenant` and `nats-cluster-expose.yaml` there (it refuses to run before step 1). Unset the variable and rerun `up` to go back to the co-located one (the overlay is removed; the old PVCs and Secrets are not migrated). `stack.sh forward` also forwards the NATS cluster's `svc/nats-tenant` to `127.0.0.1:14222`; run the e2e with `MINERVA_DEV_TENANT_NATS_URL=nats://127.0.0.1:14222`. The NodePort path needs Cilium's `world` identity (`nats-cluster-expose.yaml`); production uses a LoadBalancer. wl2 is heavy: start it only while checking.
- **Topic stays `PENDING`, pubsub-admin logs `JetStream system temporarily unavailable`**: the `nats-tenant` chart
  renders no `cluster` block for one replica; with a stale chart a lone server waits for routing forever.
- **Topic stays `PENDING`, logs `replicas > 1 not supported in non-clustered mode`**: pubsub-admin needs
  `config.natsReplicas` equal to nats-tenant's replicas (Streams default to R3). If the value is set and it still
  happens, the local image is old: `stack.sh` builds only a missing image, so run `FORCE_BUILD=1 make dev-stack-up`
  (or `make image-pubsub-admin` + `kind load docker-image`) and rerun `init-catalog`.
- **`messages publish` is `permission denied` though `topics create` works**: the `pubsub` catalog in IAM predates the
  `pubsub.message.*` keys (an old image was imported); rebuild the image and rerun `init-catalog`.
- **Lost Stream (drift)**: wiping `/data/js` in `nats-tenant-0` and restarting it is repaired by the next Resync
  (5 minutes; measured about 3.5 minutes) for Streams and Consumers; stored messages are gone.
- **Project deletion**: the cascade waits for the grace period. For a throwaway Project set
  `delete_requested_at` back in the `project` database (`UPDATE projects SET delete_requested_at = now() - interval '31 days' WHERE id = '<id>' AND state = 'DELETE_REQUESTED'`);
  the Account then disappears from `nats-tenant` within about 30 seconds.

#### Database Service on the kind stack

`make dev-stack-up` also installs `cloudnative-pg` and `plugin-barman-cloud` (`cnpg-system`), `database-admin` and
`database-backup-credentials` (`database`); `workload-rbac` and the orchestrator have `database` enabled
(`docs/todo/kind-stack-database-implementation-todo.md`). Do not run `make dev-cluster-up FEATURES=database` / `make dev FEATURES=database`
on the same cluster (that is the host-run path).

- **Bootstrap**: `make dev-stack-bootstrap` registers the `database` trusted ServiceAccount, replaces the
  placeholder Hydra Secret `database/database-admin-hydra-client` (shared with `database-backup-credentials`) and imports
  the `database` permission catalog. It restarts Traefik through `stack.sh up`, so the forward drops: keep
  `make dev-stack-forward` running in a separate shell, and if the catalog import ends in `connection refused`, rerun
  only `init-catalog --service-name=database`.
- **Use**: `minerva --profile kind project services enable database --wait`, then `minerva databases create --name <name> ...` (READY in about
  70 s on `nano`), `connection`, `credentials read`, `backups list`, `restore-points`, `usage`.
- **`databases usage` shows `-`**: Prometheus has not loaded the `cnpg-postgres` job. The chart now rolls the Pod on a
  config change; on an older install run `kubectl -n monitoring rollout restart deploy/prometheus`.
- **Every RPC returns `Internal`**: check `kubectl -n database logs deploy/database-admin`; a Forbidden from the API
  server means the `workload-rbac` ClusterRole (Environment get/create, CNPG, Secrets) is not the current chart.
- **Verification**: `go test ./e2e/devcluster -run TestDatabase` (about 5 minutes: Ready, credential rotation,
  stop/resume, PITR restore).

#### Function (Knative) on the kind stack

`make dev-stack-up` applies Knative Serving core (`deploy/cluster/knative/apply.sh`, called from `stack.sh`
`pre_install_orchestrator` because the orchestrator watches its CRDs) and installs the `function` chart
(`function-admin` and `function-trigger-dispatcher`, namespace `function`); `workload-rbac` and the orchestrator have
`function` enabled (`docs/todo/kind-stack-function-implementation-todo.md`). Do not run `make dev-cluster-up FEATURES=function` / `make dev FEATURES="function pubsub"`
on the same cluster. Memory: available stayed at about 7-8 GB before and after installing Knative core and the two Function Pods (measured with `free -g`; the stack has no metrics-server).

- **Bootstrap**: `make dev-stack-bootstrap` registers the Hydra clients and trusted ServiceAccounts for `function-admin` and the
  dispatcher (`service_group=function`) and imports the `function` catalog.
- **More than one cluster**: the `function` release is on both kinds. The Platform installs `function-admin`
  (`dispatcher.enabled: false`) and every workload cluster installs the dispatcher alone (`admin.enabled: false`,
  `stack-values/clusters/<id>/function.yaml`, ADR-0110). Each cluster's dispatcher is its own ServiceAccount
  `function-trigger-dispatcher-<id>` in the service group `function`. From outside the Platform it needs PubSub's
  `ListTopics`, `ListSubscriptions` and `IssueCredentials` (routed on the `workload` entryPoint), Hydra's token endpoint,
  `platformCA` where that entryPoint is TLS, and `dispatcher.config.natsTLSFirst` where the tenant NATS is behind
  Traefik's SNI router.
- **Use**: `minerva --profile kind project services enable <service> --wait` for `registry`, `build` and `function` (`pubsub` first; `function` requires it, while
  `build` and `registry` are only optional for it but a source deploy needs both), then `functions create` and
  `functions deploy <id> --source-dir <dir> --runtime nodejs --entry-point <name>` (or `--git-credential` for a private repository, which
  also supplies the URL; Go needs a Git source, an inline source cannot carry `go.sum`).
- **Calling it**: there is no 443 forward for `https://<name>.apps.localtest.me`. From a Pod, send `Host: <function-id>.env-<environment-id>.svc`
  to `traefik-fn-internal.traefik.svc.cluster.local:80`. A scaled-to-zero Function cold starts in about 1.5 s; its Pods run with
  `runtimeClassName=gvisor`. The user container is named `app` (`kubectl logs <pod> -c app`).
- **Workload Identity**: `minerva iam workload-identity-bindings create --function <id> --service-account <sa>`; the Function then exchanges its
  projected token as an Application does (`MINERVA_API_URL`). Checked with `functions/database` of `minerva-samples`.
- **A deploy answers `Internal`**: `kubectl -n function logs deploy/function-admin`; `cannot get resource "gitcredentials"` means the
  `workload-rbac` ClusterRole is not the current chart.
- **A Build fails at once with `PushNotGranted`**: `registry` is not enabled on the Project.
- **`stack.sh up` recreates `svc/zot`**: kubelet pulls answer 401 until `make dev-stack-bootstrap` is rerun, and a Revision created meanwhile ends
  `ProgressDeadlineExceeded`; redeploy it.
- **Verification**: `go test ./e2e/devcluster -run 'TestFunctionOnKindStack|TestFunctionIsolation'` (about 1 minute plus the isolation probes).

#### Metering Service on the kind stack

`make dev-stack-up` also installs `metering-admin` (`metering`, database `metering` on the shared Postgres), plus
Traefik `usageSources` Services (`<x>-usage.traefik.svc.cluster.local:8001`, the internal entryPoint) that the
collector reads each service's `ListSupportedMeters` / usage from (`docs/todo/kind-stack-metering-implementation-todo.md`).

- **Bootstrap**: `make dev-stack-bootstrap` registers the `metering` trusted ServiceAccount, replaces the placeholder
  Hydra Secret and imports the `metering` catalog. Before it runs, `metering-admin` logs `invalid_client`; that is
  expected. If it keeps happening afterwards, restart `deploy/metering-admin`.
- **Use**: `minerva --profile kind usage meters`, `usage get`; Operator side `minerva-operator metering collector-status`
  (8001). A missing period comes back as `missing` with COMPLETE=false, never as 0.
- **Leader election**: only the pod holding advisory lock `objid=7800001` collects; replicas 2 is safe (no duplicate
  samples after the leader is deleted). Scaling to 0 leaves a gap, and no zeros are written for it.
- **Application compute usage is empty for a new Project**: the Prometheus `paas-project-usage` rules need enough
  scrape history in the hour ("usage rules did not run for enough of the period"); wait for the next full hour.
- **`usage-across-projects` is empty for today**: it reads the daily rollup, so the current day appears the next day.


### Routing Service on the Kind stack (custom domains)

`routing-controller` and `routing-admin` (namespace `routing`) are Helm releases of `stack.sh up`; the first runs `routing.sh`
(Pebble as the ACME CA, the `custom-domains-acme-http01` ClusterIssuer, the CoreDNS rewrite for `*.custom-e2e.test`) and
creates **dev-dns**, a CoreDNS at the pinned ClusterIP `10.96.0.53` that is routing-admin's only resolver. It serves
`custom-e2e.test` and `routing-probe.<APPS_DOMAIN>` (both at the tenant Traefik) and nothing else.

- **Bootstrap**: `make dev-stack-bootstrap` registers the `routing` trusted ServiceAccount and imports the `routing` and
  `project` permission catalogs (rerun `init-catalog` for both after rebuilding either image: the `project.projects.reader`
  role routing-admin self-grants is declared there, and a missing declaration fails `services enable` with PermissionDenied).
- **Use**: `minerva --profile kind project services enable routing --wait`, then `minerva domains add <name>.custom-e2e.test
  --project P --environment E --application A`. Pretend to be the domain's owner with
  `deploy/dev/cluster/routing.sh dns-txt <name>.custom-e2e.test <token from domains get ID>`; verification, the Pebble
  certificate and the IngressRoute follow within about two minutes. Reach it with
  `kubectl -n traefik port-forward svc/traefik 8443:443` and `curl -k --resolve <name>:8443:127.0.0.1 https://<name>:8443/`.
- **Differences from production**: the certificate comes from Pebble (HTTP-01), not Let's Encrypt; the owner's DNS is dev-dns
  (the TXT and an `A` to Traefik, not the CNAME shown by `domains add`); `verifyInterval`/`syncInterval` are 5s.
- **`services enable` works but `domains` still says "not enabled"**: check `project services list` until the service is `ACTIVE`.

### Registering the permission catalog in IAM

Until this is done, `audit.events.read` and `audit.retentionpolicies.*` are unknown to IAM and every `CheckPermission`
from the query API is denied. Register a trusted ServiceAccount for Audit Log Service (Operator Console,
as for Project Service) with `service_name="audit"`, then run
`InitializeServiceCatalog(service_name="audit")` (idempotent; re-run after the catalog changes).

Every service that grants itself a role on a Project (ADR-0098) also needs two things here: its trusted
ServiceAccount registered with `--service-group=<service>` (IAM puts it in the service's group in the
internal Project; the Projects' RoleBindings name that group), and the catalog pulled again whenever the
service's `grantable_roles` change, because IAM refuses any role the service has not declared there.
`register` replaces the whole registration (`service_name`, `operator_endpoint`, `service_group`), so re-register with all of the flags a service needs, not just the one you are changing.

`ServiceOperatorService` has the same procedure paths for every implementer, so Traefik tells Audit
Log Service and Project Service apart **only by the `Host` of the registered `operator_endpoint`**
(`deploy/helm/traefik/dynamic/service-operator-routers.yml`). Get it wrong and IAM silently registers the *other*
service's catalog under this name:

| Environment | `operator_endpoint` for `service_name="audit"` | Note |
| --- | --- | --- |
| Local | `http://audit-operator.localtest.me:8001` | Project and Notification each get their own `*-operator.localtest.me` host too - no service is special-cased as a fallback (`deploy/dev/traefik/local/service-operator-routers.yml`) |
| Production | `audit-operator.traefik.svc.cluster.local:8001` | A ClusterIP Service created by `deploy/helm/traefik` (`operatorServices` in its values; ADR-0096 2.) that points at Traefik's internal entrypoint, never at `audit-admin` (which would skip ForwardAuth). Every `<service>-operator` name follows the same pattern; the chart must be installed in the `traefik` Namespace |

IAM is registered the same way (ADR-0075) so that it takes part in the Project deletion cascade as the last stage:
register IAM Admin's own trusted ServiceAccount with `service_name="iam"` **and** `operator_endpoint` host
`iam-operator.localtest.me` (local) / `iam-operator.traefik.svc.cluster.local` (production, the Traefik chart's Service for the internal entrypoint), then run
`InitializeServiceCatalog(service_name="iam")`. Without the `operator_endpoint`, IAM has no lifecycle declaration in the
registry, so a deleted Project's RoleBindings, groups, custom roles and ServiceAccounts stay in IAM's database.

### Adding an ingest sender (the `minerva-audit-ingest` audience)

The writer accepts only tokens whose `aud` is `minerva-audit-ingest` (ADR-0050 Decision 5), and Hydra
issues that audience only to a client that was explicitly allowed it. A sender is therefore any
**trusted system service** whose Hydra client has the audience, and IAM Admin manages that for you:

- `RegisterTrustedSystemService` writes the registry row and then adds `minerva-audit-ingest` to the
  service account's Hydra client (its existing `minerva-gateway` audience is kept).
- `RevokeTrustedSystemService` deletes the registry row and then removes only `minerva-audit-ingest`.
  The claim is gone from the next token either way, so the writer refuses the service's new tokens
  even if the Hydra step fails. Tokens already issued stay valid until they expire (the access token
  TTL, 10 minutes), so a revoked service can keep ingesting for up to that long.
- Tenant service accounts never get the audience, whatever they are named.

**A call that fails after the registry write returns an error naming the Hydra step. Repeat the same
call: both directions are idempotent.**

**Existing trusted services (`iam-admin`, `project-admin`) registered before this audience existed**
have no ingest audience yet. Upgrade each one by calling `RegisterTrustedSystemService` again with its
existing `service_account_id`. **Pass its current `service_name` and `operator_endpoint` again
(`ListTrustedSystemServices` shows them): registering is an upsert that overwrites both, so omitting
them clears the stored values** (and breaks `InitializeServiceCatalog` and `EnableService` lookups for
that service). Until the upgrade, their ingest token requests are refused by Hydra (HTTP 400) and their
events queue in `pkg/auditlog`, shedding `success` events first.

Each sender then builds its ingest credentials with `auditlog.NewIngestCredentials(ctx, hydraTokenURL,
clientID, clientSecret)` and passes them to `auditlog.Dial` via `grpc.WithPerRPCCredentials`. This is a
second token source, separate from the one for `minerva-gateway`.

**Restrict the ingest port with the NetworkPolicy before enabling audit in production.** The ingest
token crosses plaintext gRPC, so anyone who can reach audit-writer's port and read a token in transit
can inject forged events, and a forged audit trail cannot later be told from a real one
(docs/design/audit-log-design.md 3.1節「残存リスク」). Apply the chart
[`deploy/helm/audit-network-policies`](../../../deploy/helm/audit-network-policies) in audit-writer's
namespace. deploy/helmfile and the Kind stack install it right after audit-writer; by hand it is
`helm upgrade --install audit-network-policies deploy/helm/audit-network-policies -n <ns>`.
It admits the ingest port (9096) only from the Pods listed in `ingestSenders` (each a `namespace` plus
`podLabels`; the default is every chart that can send audit events, in the namespaces deploy/helmfile
uses, plus the Platform's Traefik, which forwards a workload-only cluster's orchestrator's events from
the workload entryPoint) and the metrics port (8087) only from Prometheus (`prometheus.namespace` / `prometheus.podLabels`,
default `app: prometheus` in `monitoring`); every other port and source is refused. **Adding an ingest sender
means two changes: register it as a trusted system service (above) and add its namespace and Pod labels to
`ingestSenders`.** Missing the second means its events are dropped by the network and queue in
`pkg/auditlog` exactly like an unregistered account (see the source-mismatch note below). If your
namespaces or Pod labels differ, override `ingestSenders`, `auditWriterPodSelector` and `prometheus`; the
chart refuses to render an empty list, an entry without a namespace or labels, or an empty selector
(including `--set <key>=null`), because any of them would open the port to everyone. A peer is a
`namespaceSelector` and a `podSelector` ANDed together: a `podSelector` alone only matches the policy's own
namespace and blocks every sender in another one (confirmed on Cilium). The chart only takes effect on a cluster whose CNI enforces NetworkPolicy. **This is an
interim control: it does not stop an attacker who can already run in a sender's Pod or on its node.
The root fix is TLS across the platform (the mesh decision), which this does not replace.**

**Project Service (`project-admin`)** does this itself once `PROJECT_ADMIN_AUDIT_WRITER_ADDR` is set
(unset = audit off, nothing else changes). It reuses `PROJECT_ADMIN_HYDRA_CLIENT_ID`/`_SECRET`, so no new
credential is stored. **`PROJECT_ADMIN_AUDIT_SOURCE_SERVICE` (default `project`) must equal the
`service_name` the ServiceAccount was registered under**: the writer compares it exactly and refuses the
whole request otherwise (`source_mismatch`). Because the sender resends refused batches, a wrong name or
an unregistered account shows as a growing `minerva.audit.client.queue.length` and then dropped events,
not as an error at startup. On SIGTERM/SIGINT project-admin stops accepting requests, waits up to
`PROJECT_ADMIN_SHUTDOWN_TIMEOUT` (default `20s`) for in-flight ones, then flushes the audit queue for up
to 10 seconds and shuts telemetry down (5 seconds). The chart adds a 10-second `preStop` wait before it. **Set the pod's `terminationGracePeriodSeconds` above
the sum (about 45 seconds with the defaults; the charts set 60)**; a kill before that loses the queued events, which are at
most about a second's worth plus any backlog while the writer is down.

**IAM Admin (`iam-admin`)** works the same way once `IAM_ADMIN_AUDIT_WRITER_ADDR` is set (unset = audit
off). It reuses `IAM_ADMIN_HYDRA_CLIENT_ID`/`_SECRET`, and takes the token URL from
`IAM_ADMIN_HYDRA_PUBLIC_URL` (`<url>/oauth2/token`), so all three are required when audit is on (startup
fails otherwise). **`IAM_ADMIN_AUDIT_SOURCE_SERVICE` (default `iam`) must equal the `service_name` the
ServiceAccount was registered under**, with the same `source_mismatch` failure mode as above. It records
the tenant-scope changes of `IamAdminService`: ServiceAccount create/delete/rotate-key, Group
create/delete and member add/remove, CustomRole create/update/delete, RoleBinding create/delete, and
access request approve/reject, each as `success`, `denied` or `error`. Client secrets are never in an
event. A call made by a Platform Operator through a tenant RoleBinding is recorded with
`actor_type=operator`. The `IamPlatformAdminService` operations (access request create/withdraw,
`GrantRoleToServiceGroup`, `GrantProjectAdminRole`, and the platform-scope operations) are recorded
too. **Not yet recorded:** logins. Shutdown works as for project-admin, with
`IAM_ADMIN_SHUTDOWN_TIMEOUT` (default `20s`) and the same `terminationGracePeriodSeconds` advice.

### Local stack

ClickHouse is off by default (the heaviest local dependency). `make dev-up FEATURES=audit`
(`scripts/dev-up.sh --audit`) starts it via its compose profile, waits for it to be healthy, and then
runs the migration below - do this once before `make dev FEATURES=audit` (instead of `make dev`) to also bring
up `audit-writer`/`audit-admin` under goreman:

```sh
make dev-up FEATURES=audit    # docker compose --profile audit up -d --wait clickhouse, then migrate
make dev FEATURES=audit        # goreman start with audit-writer/audit-admin included
```

What `make dev-up FEATURES=audit` does, step by step (useful when a step fails and you need to run it by hand):

ClickHouse itself:

```sh
docker compose --profile audit up -d --wait clickhouse   # 1 container, built-in Keeper
```

The Postgres metadata database (`audit`) is created by `deploy/dev/compose/postgres-init/002-create-audit-database.sql`,
which only runs when the Postgres volume is first initialised. On an existing volume, create it once by hand:

```sh
docker compose exec postgres psql -U iam -d iam \
  -c "CREATE ROLE audit WITH LOGIN PASSWORD 'audit'" -c "CREATE DATABASE audit OWNER audit"
```

The schema must be migrated before `audit-admin` or `audit-writer` starts: their runtime DSN names the
`audit` ClickHouse database, which only exists after the first migration, so without it they exit at
startup with `Database audit does not exist`. Run the migration with the `audit-admin migrate`
subcommand, as the DDL-only migration user (`scripts/dev-up.sh --audit` runs this with the same
local-dev DSNs from `.env.example`):

```sh
AUDIT_ADMIN_DATABASE_URL=... AUDIT_CLICKHOUSE_MIGRATE_DSN=... go run ./cmd/audit-admin migrate
```

It applies the Postgres metadata schema first, then ClickHouse's (state and lock live in Postgres), and
is safe to re-run: a Job that failed part-way is recovered by simply running it again, with no manual
`force`. Serving processes never migrate, since the runtime user has no DDL privilege. It needs only
those two env vars (not `AUDIT_CLICKHOUSE_DSN`), and `AUDIT_CLICKHOUSE_MIGRATE_DSN` deliberately names no
database for the same reason as above. In production this becomes the Helm pre-install/upgrade Job
(implementation-todo Phase 8); the local compose stack has no one-shot service for it, because the Go
services run from the Procfile rather than as containers.

### Small-scale layout has no redundancy

The local and small-scale ClickHouse layout (1 container + the server's built-in Keeper) has **no
redundancy**: if that node is lost, the hot tier's audit events are lost with it. Only events already
archived to a tenant's own bucket (opt-in per Project, implementation-todo Phase 7) survive. Say so in
any small-scale install instructions. Production is 1 shard x 2 replicas + 3 Keepers (ADR-0044), which
survives the loss of one replica.

### Settings that must match the topology

| Setting | Rule |
|---------|------|
| `AUDIT_WRITER_INSERT_QUORUM` | `1` for a single replica (default); `2` in production Helm values (2 replicas). A quorum above the live replica count makes every insert fail with `TOO_FEW_LIVE_REPLICAS` (verified, `db/auditch/semantics_test.go`), so `2` on a single-replica deployment stops all ingest |
| `AUDIT_WRITER_JWKS_URL`, `AUDIT_WRITER_JWT_ISSUER` | Required; must be the same Hydra as the rest of the platform (locally `http://localhost:4444/.well-known/jwks.json` and `http://localhost:4444/`). The writer verifies senders' tokens locally (ADR-0050), so it never calls IAM per request. If the JWKS is unreachable at startup the writer still starts, but every call is refused `Unauthenticated` until the keys are fetched; senders retry, so nothing is lost |
| `AUDIT_WRITER_JWT_AUDIENCE` | Default `minerva-audit-ingest` (ADR-0050 Decision 5). Never set it to the gateway's `minerva-gateway`: that would let tenant-facing tokens reach the writer. A blank value is refused at startup, because an empty audience disables the check. Senders must request tokens with this audience (implementation-todo Phase 6, item 1) |
| `AUDIT_WRITER_GRPC_MAX_CONNECTION_AGE` | Keep positive (default `5m`). grpc-go's DNS resolver only re-resolves when a connection is lost, so without recycling, senders never learn about a new writer replica (ADR-0048). Senders should connect to a `dns:///` headless Service with `round_robin` |
