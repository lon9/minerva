# Runbook: Routing, PubSub, KV, Database, Metering and AI services

Part of the [Runbook](../RUNBOOK.md); the index there maps section names to files.

## Routing Service (custom domains)

Design: [routing-service-design.md](../../design/routing-service-design.md); progress: [routing-service-implementation-todo.md](../../todo/routing-service-implementation-todo.md);
decisions: ADR-0103 (claims in Postgres, realized as `CustomDomain` CRDs), ADR-0104 (TXT ownership, routing-target DNS check), ADR-0105 (per-domain cert-manager HTTP-01).
`routing-admin` (Postgres, verification worker, `Syncer`) runs on the platform side; `routing-controller` runs in each workload
cluster and turns a `CustomDomain` into a `Certificate` and then an `IngressRoute`. Both are opt-in (`make dev FEATURES=routing`).

Local setup: the dev Postgres volume predates `deploy/dev/compose/postgres-init/005-create-routing-database.sql`, so on an existing volume create the
role once by hand: `docker compose exec postgres psql -U iam -c "CREATE ROLE routing WITH LOGIN PASSWORD 'routing'" -c "CREATE DATABASE routing OWNER routing"`.
Set `PLATFORM_APPS_BASE_DOMAIN` in `.env` (routing-admin refuses to start without it), start the two processes, then rerun
`make dev-bootstrap` to mint the ServiceAccount. HTTP-01 against a test CA needs `make dev-cluster-up FEATURES=routing` (Pebble); real DNS
verification asks `ROUTING_DNS_RESOLVERS`. To verify a `*.custom-e2e.test` domain from the host (the goreman path), also set
`ROUTING_DNS_RESOLVERS=tcp://127.0.0.1:5353,1.1.1.1:53`: `dev-dns-forward` (part of `make dev FEATURES=routing`) port-forwards dev-dns, which
`kubectl` can only do over TCP, and the `tcp://` prefix makes routing-admin query that server over TCP only. dev-dns refuses every
other name, so those fall through to 1.1.1.1. Then publish the ownership TXT with `deploy/dev/cluster/routing.sh dns-txt`.

Symptom → cause → action:

| Symptom | Check | Action |
|---------|-------|--------|
| Domain stays `PENDING_DNS` | `minerva domains get` prints the TXT and CNAME/A records it expects and the last check result. Query them from a public resolver (`dig TXT _minerva-challenge.<host>`) | DNS propagation or a wrong record on the customer's side: nothing to fix on the platform. After 7 days the row becomes `EXPIRED` |
| `DNS_MISCONFIGURED` on a previously `ACTIVE` domain | The verification worker saw the TXT/CNAME disappear and notified the owning Project once. The claim keeps holding the hostname | Customer restores the records; the next successful check returns it directly to `ACTIVE`. Alert `RoutingDNSResolutionFailing` means the platform's resolvers are failing, not the customer's DNS |
| `PROVISIONING` for long, or `FAILED` (alerts `RoutingDomainsStuckProvisioning`, `RoutingDomainsFailed`). After 1 hour in `PROVISIONING` the domain becomes `FAILED` (reason = the Certificate's message), the owning Project gets `custom_domain.failed`, and cert-manager keeps retrying: when it succeeds the domain returns to `ACTIVE` by itself | In the workload cluster: `kubectl -n env-<id> get customdomain,certificate,order,challenge`. Read the `Challenge` `status.reason` | Typical causes: the solver Pod rejected by admission (cert-manager must run with `--acme-http01-solver-runtime-class-name=gvisor`), port 80 not reaching Traefik (the `appshttp` redirect must be router-level, ADR-0080), the `acme-solver` IngressClass missing, or `services` ResourceQuota exhausted in the Environment Namespace. `routing-controller` logs show reconcile errors |
| Every order `errored` (Pebble only) | `kid ... missing expected URL prefix` | Pebble forgot its accounts after a restart: `kubectl delete clusterissuer custom-domains-acme-http01 && kubectl -n cert-manager delete secret custom-domains-acme-account-key`, rerun `make dev-cluster-up FEATURES=routing` |
| ACME 4xx/5xx or rate limiting (`RoutingACMEErrors`) | `certmanager_http_acme_client_request_count`; Let's Encrypt's first ceiling is 300 new orders per 3 hours per account | Wait, or request a limit increase before launch. Nothing to change per domain |
| Certificate near expiry (`RoutingCertificateExpiringSoon`) | `kubectl -n env-<id> describe certificate cd-<id>` | cert-manager renews at 2/3 of lifetime; if renewal fails the cause is the same as for `PROVISIONING`. The owning Project gets `custom_domain.certificate_expiring` once per certificate when it is within 14 days of expiry (renewal normally starts about 30 days out, so this means renewals have been failing); diagnose it like a `PROVISIONING` failure |
| Claim dispute: a customer says someone else holds their hostname | `minerva-operator domains list --hostname <host>` shows the holder Project and state | A claimant takes over only if the holder's TXT is gone (ADR-0104); otherwise it is rejected. For abuse or a legal request: `minerva-operator domains force-release --domain <id> --reason "..."` (reason is mandatory, audited, deletes the CRD, the holder is notified without the reason). Then `minerva-operator domains blocklist add --hostname <host> --reason "..."` to stop a re-claim (exact match only) |
| Deleted Project but its hostnames still serve | `OnProjectDeleted` releases every live domain of the Project and polls until done | Check routing-admin's internal listener (:8112) is reachable from Project Service; `force-release` the leftovers. routing-admin deletes the `CustomDomain` with foreground propagation: one stuck `Terminating` is waiting for the garbage collector to remove its `Certificate`/`IngressRoute` (check `kubectl get ... -o yaml` for `foregroundDeletion` and the children). The TLS Secret goes with the Certificate only if cert-manager runs with `--enable-certificate-owner-ref` (`deploy/cluster/cert-manager/values.yaml`) |

## PubSub Service (local development)

Design: [pubsub-service-design.md](../../design/pubsub-service-design.md); progress: [pubsub-service-implementation-todo.md](../../todo/pubsub-service-implementation-todo.md);
decision: ADR-0106. `pubsub-admin` keeps its state in Postgres and converges it into Streams/Consumers of a separate **Tenant NATS**
(operator mode, one NATS Account per Project). It is opt-in and needs the dev cluster, because the NATS signing seeds live in
Kubernetes Secrets (`PUBSUB_ADMIN_KEY_NAMESPACE`, default `pubsub`).

Local setup:

1. `make dev-cluster-up`, and point `KUBECONFIG` at its kubeconfig.
2. The dev Postgres volume predates `deploy/dev/compose/postgres-init/006-create-pubsub-database.sql`, so on an existing volume create the role once by hand:
   `docker compose exec postgres psql -U iam -c "CREATE ROLE pubsub WITH LOGIN PASSWORD 'pubsub'" -c "CREATE DATABASE pubsub OWNER pubsub"`.
3. `make dev-up FEATURES=pubsub`: `scripts/pubsub-dev-nats` creates the operator key (Secret `operator`) and writes `tmp/nats-tenant/` (operator-mode
   `nats.conf` with a full resolver that allows Account deletes, `operator.jwt`, `sys.creds`); compose then starts `nats-tenant` on `:4223`.
4. Copy the `PUBSUB_ADMIN_*` block of `.env.example` into `.env`, run `make dev FEATURES=pubsub`, then `make dev-bootstrap` to mint the ServiceAccount.

To start over, remove `tmp/nats-tenant/`, the `minerva-nats-tenant-data` volume and the `operator` Secret together: the system Account's
keys exist only in `tmp/nats-tenant/`, so deleting one of them alone leaves the resolver and the operator key disagreeing.
`make dev-cluster-down` does this for you (the Secrets go with the cluster). If pubsub-admin fails with `natsaccount: key not found`,
the cluster's Secrets are gone but `tmp/nats-tenant/` is left, and `make dev-up FEATURES=pubsub` treats it as a complete setup and leaves it as is:
`docker compose --profile pubsub rm -sf nats-tenant`, `docker volume rm minerva_minerva-nats-tenant-data`, `rm -rf tmp/nats-tenant`, then
`make dev-up FEATURES=pubsub` again.

### PubSub Service (operations)

Postgres is the source of truth; the Tenant NATS cluster holds only what `pubsub-admin`'s `Converger` pushes. Every converged row
(Account JWT, Topic Stream, Subscription Consumer) is re-applied after `Resync` (5 minutes), so most Tenant-side damage heals by itself.

| Symptom | Check | Action |
|---|---|---|
| Tenant NATS lost its data (PVC loss, all replicas replaced) | `minerva.pubsub.drift` rising, `minerva.pubsub.rows` unchanged | Nothing to rebuild by hand: within one `Resync` the Account JWTs and Streams/Consumers are pushed again. Stored messages are gone (they only lived in the Streams). The system Account and operator JWT must still match the operator key, so restore the `auth.conf`/`operator.jwt` Secrets first |
| One Project's Account misbehaves or is abusive | `PubSubPlatformAdminService` `ListAllAccounts` | `SuspendAccount` (internal entryPoint only): the Converger pushes an Account JWT with connections capped at 0, dropping all clients; Streams and messages stay. `ResumeAccount` reverses it. The owning Project is notified, and the reason is only in the audit log |
| Rows stuck non-`ACTIVE` | `minerva.pubsub.convergences` with a failing `result`, pubsub-admin logs | Usually Tenant NATS unreachable or `PUBSUB_ADMIN_NATS_SYSTEM_CREDS` invalid. Account deletion also needs `allow_delete` in the resolver config (set by `deploy/helm/nats-tenant`) |
| New Topics fail with `no suitable peers for placement, insufficient storage` | `minerva.pubsub.nats.storage.reserved_ratio` near 1.0 on every server; the row's failure reason | Tenant NATS reserves the sum of every Stream's `MaxBytes` (used or not) against each server's file-storage budget; an R3 Stream is reserved on all three servers, so adding servers does not help. Project Accounts carry no disk limit, so nothing but Streams is reserved; `accountMaxDiskBytes` is pubsub-admin's per-Project quota only. `TenantNATSStorageReserved*` alerts fire above 0.7 and 0.85. Grow the `nats-tenant` PVC (and `max_file_store` if set), lower Topic `MaxBytes`, or split Projects across clusters. Existing Topics are unaffected |
| Project deleted but its Account still exists | `OnProjectDeleted` runs `PurgeProject` | Check Project Service reaches pubsub-admin's internal listener (:8114); the purge resumes on the next Converger pass |

Production bootstrap (once per Tenant NATS cluster, before installing `deploy/helm/nats-tenant`): with `KUBECONFIG` pointing at the target cluster run
`go run ./scripts/pubsub-dev-nats -production -namespace <pubsub-admin ns> -tenant-namespace <nats-tenant ns>`. It reuses or creates the operator identity key Secret (`-identity-key-ref`, default `operator-identity`; use `-identity-namespace` to keep it in a namespace pubsub-admin's Role cannot read, ADR-0107) and the operator signing key Secret
(`-operator-key-ref`, default `operator`, what pubsub-admin signs with), writes the auth Secret (`-auth-secret`, set as the chart's `authSecretName`) and the system creds Secret (`-creds-secret`, key `sys.creds`,
set as pubsub-admin's `config.systemCredsSecretRef`). Both namespaces must exist. It is a no-op when the auth Secret exists, because the system account's keys are
kept nowhere else: to start over delete that Secret and the nats-tenant PVCs.

Dedicated NATS cluster (two clusters; [design](../../design/tenant-nats-cluster-separation-design.md), ADR-0150): run the same command with `-kube-context <Platform>` and `-tenant-kube-context <NATS cluster>`
(`-tenant-kube-context` needs `-production`; both unset keeps today's single-cluster behaviour). The auth Secret (`auth.conf`, `operator.jwt`) is written to the NATS cluster's `-tenant-namespace`;
the keys and the system creds Secret stay in the Platform. Once both exist the run is a no-op. If only one exists it fails and changes nothing, because the other half belongs to a cluster this run cannot see:
- NATS cluster lost or rebuilt (creds in the Platform, auth Secret gone): delete the creds Secret in the Platform and run again. The operator and signing keys are reused, so the new system account is written fresh; pubsub-admin's Converger re-creates the Accounts on the new cluster on the next `Resync`. Restart pubsub-admin so it reads the new creds.
- Platform side lost (auth Secret present, creds gone): the system account's key exists nowhere else. Delete the auth Secret and the nats-tenant PVCs, then run again; every Account is re-created by the Converger. If the operator identity key Secret is gone too, the trust root changes: rebuild as in the last paragraph below.
- A run interrupted between the two writes (creds written first) looks like the first case; handle it the same way.

Failure symptoms with a dedicated NATS cluster (design 4.8). On real VMs (2026-12-12, [Vultr checklist](../../todo/vultr-multicluster-test-env-implementation-todo.md)) the first row was exercised by halting the NATS instance and the second by stopping `pubsub-admin` only, not the whole Platform. In the halt, `publish` answered `unavailable` only for the first 2.5 minutes or so, then the CLI's deadline expired first; the fix for that was checked in Kind only:

| Symptom | Check | Action |
|---|---|---|
| NATS cluster down or its LB unreachable | `PublishMessage` / `PeekMessages` / `GetUsage` fail (`unavailable`, which is retryable, when the NATS does not answer); `minerva.pubsub.convergences` failing; Topic/Subscription CRUD still succeeds | Restore the NATS cluster. Rows converge within one `Resync` afterwards; nothing to replay. IAM, Project and Application CRUD are unaffected |
| Platform down | Existing clients keep publishing and consuming | Nothing on the NATS side. New credentials and convergence resume when the Platform returns |
| Clients cannot connect but the NATS pods are healthy | `nats.<domain>` resolves to the LB; the LB's `loadBalancerSourceRanges` and the chart's `networkPolicy.clientFrom` ipBlock cover the client | A Pod in an environment Namespace also needs the address outside `egressDenyCIDRs` or inside the Orchestrator's `tenantNATSCIDRs` (4222 only); the Orchestrator refuses to start when `tenantNATSAddrs` is denied and not covered |
| Servers restart after a certificate change | `tls.secretName` set but `reloader.image` empty | Set `reloader.image` (required with TLS); the reloader applies the new certificate without a restart |
| pubsub-admin cannot read `$SYS` after rebuilding one side | `PUBSUB_ADMIN_NATS_SYSTEM_CREDS` does not match the NATS cluster's auth Secret | The two halves disagree: follow the "NATS cluster lost or rebuilt" and "Platform side lost" cases above |

Switching an existing deployment from the co-located Tenant NATS to a dedicated cluster (design 5). Messages are not moved (they are outside every backup); Accounts, Streams and Consumers are rebuilt by the Converger.
1. Install the NATS cluster's LB, `nats-tenant` values (`deploy/cluster/nats-cluster/`) and certificate, but keep `nats.<domain>` pointing at the old servers.
2. Delete the system creds Secret in the Platform and run the bootstrap with `-kube-context` and `-tenant-kube-context` (the operator and signing keys are reused, so issued user credentials stay valid; the new system account is written fresh). Install `nats-tenant` on the NATS cluster.
3. Point pubsub-admin's `natsURL` and `publicNATSURL` at the new entrance, set the Orchestrator's `tenantNATSCIDRs` / `tenantNATSAddrs` if the address is inside `egressDenyCIDRs`, and restart pubsub-admin. Wait one `Resync`; `minerva.pubsub.drift` must return to 0 and `minerva.pubsub.rows` is unchanged.
4. Move `nats.<domain>` to the LB (DNS; the hostname does not change, so clients and issued credentials need no change). Clients reconnect on their own when the old servers go away; messages published to the old servers before the switch are lost.
5. Check that nothing still writes to the old servers (connections on the old `/connz` drop to 0, no pubsub-admin log lines naming the old address), then scale the old `nats-tenant` down and delete its PVCs and the old auth Secret.

Certificate renewal: with `tls.secretName` set, the chart runs `nats-server-config-reloader` beside nats-server
(`reloader.image` is required then; mirror it with the NATS image). When the kubelet updates the mounted Secret, the
reloader signals the server, which serves the new certificate without a restart; connections stay open.

Trusted ServiceAccount registration (once per environment, by a human Platform Operator; ADR-0025 has no self-registration path): create the ServiceAccount
(`minerva-operator service-accounts create --name=pubsub-admin`), then
`minerva-operator trusted-system-services register --service-account=<id> --service-name=pubsub --operator-endpoint=<pubsub-admin internal listener, :8114> --service-group=pubsub`.
Put the Hydra `client_id`/`client_secret` into the `hydra.*` values of `deploy/helm/pubsub-admin` (only read when audit/notification is enabled). Re-run
`minerva-operator trusted-system-services init-catalog --service-name=pubsub` whenever the permission catalog changes. `scripts/dev-bootstrap.sh` does all of this for local dev.

Operator signing-key rotation (ADR-0107; no downtime, issued user JWTs keep working). `<ns>` is pubsub-admin's namespace; add the same `-production`, `-namespace`, `-tenant-namespace` and `-identity-namespace` flags as for the bootstrap:
1. `go run ./scripts/pubsub-dev-nats -production ... -rotate-signing-key operator-2` creates the Secret `operator-2` and lists its key beside the old one in the auth Secret's operator JWT. Restart nats-tenant (`kubectl rollout restart statefulset`) so the servers read it.
2. Set pubsub-admin's `PUBSUB_ADMIN_OPERATOR_KEY_REF` to `operator-2` and restart it. Within one `Resync` every ACTIVE Account JWT is pushed again, now signed by the new key.
3. Confirm none is left on the old key: `SELECT count(*) FROM pubsub_accounts WHERE state = 'ACTIVE' AND signed_by <> '<new key public key>';` must return 0. Retiring earlier makes the servers reject the Accounts still signed by the old key after their next restart.
4. `go run ./scripts/pubsub-dev-nats -production ... -retire-signing-key <old key public key>` removes the old key from the operator JWT; restart nats-tenant, then delete the old key's Secret.

The identity key (`operator-identity`) is the trust root and is never rotated; if it leaks, rebuild the Tenant NATS (new operator, system Account and every Account JWT). Do not delete the identity or the active signing-key Secrets, nor the Accounts' own signing-key Secrets: Accounts signed by a lost key cannot be re-issued.

## KV Service (Valkey)

Design: [kv-service-design.md](../../design/kv-service-design.md); decision: ADR-0154 (one Valkey Deployment per `KVStore`, no persistence in v1, TLS only).

Deployment shape: `kv-admin` (`deploy/helm/kv-admin`) runs once in the Platform cluster and reaches every workload cluster through
`kubeClusters`. No operator is needed. In each workload cluster install `deploy/helm/paas-crds` (the `kvstores` CRD),
`deploy/helm/workload-rbac` with `components.kv=true` (kv-admin's ClusterRole and the `env-secret-reader-kv-admin` role) and the
Orchestrator with `kv.enabled=true` (`PLATFORM_KV_ENABLED`; `kv.image` is `PLATFORM_KV_IMAGE`, pin it by digest in production).
The Orchestrator's `config.secretReaders` must name `kv-admin` as well (it is required, like `database-admin`). Install order:
`workload-rbac` and `project-admin` before `kv-admin`. Register the trusted ServiceAccount `kv` (`bootstrap.sh` does it on Kind).

The Orchestrator never touches the connection and server Secrets: kv-admin writes them (`pkg/kvsecret`) before the `KVStore`, and the Pod
waits in `ContainerCreating` until they exist.

Symptom → cause → action:

| Symptom | Check | Action |
|---|---|---|
| `CreateKVStore` answers `Internal` | `kubectl -n kv logs deploy/kv-admin`; a `Forbidden` names the missing right | `workload-rbac` has `components.kv=true` and was upgraded in that cluster; the cluster's apiserver trusts kv-admin's token (`kubeClusters`) |
| KVStore stays `Provisioning`, Pod in `ContainerCreating` | `kubectl -n env-<id> describe pod`; `get secret <kv-id>-conn <kv-id>-server` | The Secrets are missing: kv-admin could not write them (confine-controller-writes admits only `env-*`), or they were deleted. Recreate the KVStore |
| Orchestrator does not reconcile KVStores | `kubectl -n paas-system logs deploy/orchestrator \| grep -i kv` | `kv.enabled` is false, or the `kvstores` CRD is missing in that cluster |
| Password rotation: the app still uses the old password | the referencing ConfigRevisions in the response of `RotateKVCredentials` | Rotation restarts the Pod (contents are lost) and changes the Secret; Pods of the Application read it at start, so restart them |
| Pod stuck in `Terminating` / a replacement is not scheduled | `kubectl -n env-<id> get pods`; node pressure | Deployments use `Recreate`, so the old Pod must be gone first. Check the node, then delete the Pod with `--force` only when the node is gone |
| Valkey update | change `kv.image` (digest) on the Orchestrator | Every KVStore Pod is recreated by its next reconcile and **loses its contents**. Re-check the denied commands (`CONFIG`, `DEBUG`, `SHUTDOWN`, `REPLICAOF`, `ACL`, `FLUSHALL`, `KEYS`, `MODULE`) against the new version with `e2e/devcluster/kv_test.go` before rolling it out |

## Workspace Service

Design: [workspace-design.md](../../design/workspace-design.md); decision: ADR-0161 (one gVisor Pod per `Workspace`, run over Kubernetes exec,
no network unless asked for, files are not kept).

Deployment shape: `workspace-admin` (`deploy/helm/workspace-admin`, no database) runs once in the Platform cluster and reaches every
workload cluster through `kubeClusters`. Each workload cluster needs gVisor, Cilium, `deploy/helm/paas-crds` (the `workspaces` CRD),
`deploy/helm/workload-rbac` with `components.workspace=true` (the exec right and the `confine-workspace-exec` admission policy) and the
Orchestrator with `workspacesEnabled=true` (`PLATFORM_WORKSPACES_ENABLED`). Register the trusted ServiceAccount `workspace`
(`bootstrap.sh` does it on Kind). The chart allows no image by default: set the fixed list (`WORKSPACE_ADMIN_IMAGES`, pinned by digest)
or the platform registry host. Each image needs `sh`, `sleep`, `timeout`, `cat`, `head`, `wc`, `sha256sum` and `mkdir`.

| Symptom | Check | Action |
|---|---|---|
| `CreateWorkspace` says the image is not allowed | `ListWorkspaceImages` | Add it to the fixed list, or push it to the Project's own registry |
| Workspace is `Failed` with `StartError` or a missing command | `status.message` of the `Workspace` | The image lacks a required command; use another image |
| `ExecCommand` is forbidden by `confine-workspace-exec` | the Pod's name and Namespace | Only `ws-` Pods in `env-*` Namespaces can be run in; check `workload-rbac` in that cluster |
| Workspace stays `Provisioning` | `kubectl -n env-<id> describe pod <ws-id>`; `kubectl -n paas-system logs deploy/orchestrator` | Missing RuntimeClass `gvisor`, the Environment's quota, or `workspacesEnabled` is false |

## Database Service (CloudNativePG)

Design: [database-service-design.md](../../design/database-service-design.md); progress: [database-service-implementation-todo.md](../../todo/database-service-implementation-todo.md);
decisions: ADR-0116 (CloudNativePG, one Postgres per `Database`), ADR-0117 (in-cluster connection, credentials by Secret reference),
ADR-0118 (Barman Cloud plugin to `sys-database-backups`, restore always creates a new Database), ADR-0119 (external access, proposed).
Spike measurements: [database-service-spike-results.md](../../spikes/database-service-spike-results.md); sizing: [database-service-capacity-plan.md](../../spikes/database-service-capacity-plan.md).

Deployment shape: `database-admin` (`deploy/helm/database-admin`) runs once in the Platform cluster and reaches every workload cluster
through `kubeClusters`. In **each workload cluster** install, in this order: cert-manager, `deploy/helm/cloudnative-pg`,
`deploy/helm/plugin-barman-cloud` (both into `cnpg-system`, the Orchestrator's default `PLATFORM_DATABASE_OPERATOR_NAMESPACE`), then the
Orchestrator with `database.enabled=true` (`deploy/helm/orchestrator`) and `deploy/helm/workload-rbac` with `components.database=true` for database-admin's token.
Both wrapper charts keep the upstream chart out of git: run `helm dependency build` first. The versions are pinned in
`deploy/dev/cluster/versions.env` (`CNPG_CHART_VERSION`, `BARMAN_PLUGIN_CHART_VERSION`); the charts' tests fail if the two drift.
Backups also need the `database-backup-s3` credentials Secret in every Environment Namespace that holds a Database (written by
`deploy/helm/database-backup-credentials`, one release per workload cluster, which also creates the bucket and renews the STS
credentials 20 minutes before they expire) and `database.backup.*` set on the Orchestrator. Without `database.backup.objectStore` the
Orchestrator declares no Barman plugin on the Clusters, and `TriggerBackup` answers `FAILED_PRECONDITION` (`ErrBackupNotConfigured`)
instead of creating a Backup CNPG would fail with `cluster has no plugin configured`. Locally, `make dev FEATURES=database` starts
`database-backup-credentials` and `scripts/dev-bootstrap.sh` writes the `PLATFORM_DATABASE_BACKUP_*` and
`DATABASE_BACKUP_CREDENTIALS_*` settings to `.env` once database-admin is up; restart `make dev FEATURES=database` afterwards so the Orchestrator reads them.
`GetUsage` is opt-in: set `usage.enabled=true` on database-admin, `cloudnativePG.enabled=true` on `deploy/helm/prometheus`, and
`config.prometheusNamespace` on the Orchestrator chart (each Database's NetworkPolicy then admits Prometheus on the exporter port 9187).
Without all three it answers `UNAVAILABLE` or an empty sample.

Symptom → cause → action:

| Symptom | Check | Action |
|---------|-------|--------|
| A Database stays `PROVISIONING` | `kubectl -n env-<id> get cluster.postgresql.cnpg.io,pods,pvc`; `kubectl -n cnpg-system logs deploy/cloudnative-pg-cloudnative-pg` | No PVC: the Environment ResourceQuota still has `persistentvolumeclaims: 0` (known gap, todo Phase 2) or the StorageClass has no capacity. Pods `Pending`: node memory (requests = limits, see the capacity plan). No Pod at all: the operator is down or its webhook rejected the `Cluster` (the operator log names the field) |
| Operator cannot report instance status, `Cluster` flaps | Is `cnpg-system` allowed to reach port 8000 of the instance Pods, and can the instance manager reach the kube-apiserver? | The Orchestrator opens the operator's port 8000 (`PLATFORM_DATABASE_OPERATOR_NAMESPACE`). The kube-apiserver egress is a Cilium policy it does not manage: install `deploy/helm/workload-rbac` (`templates/cilium-database-apiserver-egress.yaml`) in every workload cluster. Without it the initdb Job logs `dial tcp <apiserver>: i/o timeout` and `cilium-dbg monitor --type drop` shows `Policy denied` to identity `kube-apiserver` (a standard `ipBlock` cannot fix this) |
| `BackupHealthy=False` with reason `BackupStale` (no successful base backup for over 26 hours) | `kubectl -n env-<id> get backup.postgresql.cnpg.io,scheduledbackup`; `kubectl -n env-<id> describe backup <name>`; Barman plugin logs in `cnpg-system` | Usual causes: the `database-backup-s3` Secret missing or expired in the Namespace (check the `database-backup-credentials` Deployment in `paas-system` and its logs), the Storage endpoint unreachable (the Namespace needs the `paas.dev/project-id` label to reach the S3 NetworkPolicy, spike D5), the bucket `sys-database-backups` missing, or the plugin not registered (cert-manager certificates not issued, see below). Fix the cause, then `minerva databases backups create` for an immediate base backup. The condition clears on the next success. There is no notification yet (todo Phase 4) |
| `GetUsage` answers `UNAVAILABLE`, or storage and connections are absent for a running Database | database-admin log for `usage metrics are on`; `kubectl -n monitoring get pods`; in Prometheus, `cnpg_backends_total{namespace="env-<id>"}` and the `cnpg-postgres` target on the Targets page | `UNAVAILABLE`: `DATABASE_ADMIN_USAGE_ENABLED` is not true, or database-admin lacks `get` on `services/proxy` `prometheus:9090` in `monitoring` (`deploy/helm/workload-rbac/templates/database.yaml`, Role `database-admin-usage`). Absent figures with a running Database: the target is down. The usual cause is the default-deny NetworkPolicy, so set the Orchestrator's `PLATFORM_PROMETHEUS_NAMESPACE`; the Database's `<id>-cnpg` policy is rewritten on the next reconcile. Or the Prometheus chart has `cloudnativePG.enabled=false`. The size excludes WAL, so it reads below the PVC fill |
| The Barman plugin never registers; a `Cluster` naming it cannot archive WAL | `kubectl -n cnpg-system get certificate,issuer`; the operator log says it cannot reach the plugin service | cert-manager must be installed first: the operator and the plugin authenticate each other with its certificates. Reinstall `plugin-barman-cloud` after cert-manager is ready |
| Storage is filling up (the volume is near full, Postgres stops writing) | `kubectl -n env-<id> get pvc`; `kubectl -n env-<id> exec <pod> -c postgres -- df -h /var/lib/postgresql/data` | Grow it with `UpdateDatabase` (`storage_gb`; shrinking is refused by CNPG's webhook, so size up deliberately). It works only on a StorageClass with `allowVolumeExpansion: true`; `UpdateDatabase` refuses otherwise. On a class that does not allow it the operator only logs `error while changing PVC storage requirement` and the `Cluster` still reads healthy (spike D9): trust the PVC, not the Database status. While the PVC has not caught up the Database shows `Updating` (reason `Resizing`). A stuck WAL archive also fills the volume: fix the backup path first (previous row) |
| A major version upgrade failed or must be undone | `kubectl -n env-<id> describe cluster <id>`; the upgrade Job's logs | `UpdateDatabase` refuses a major upgrade unless a successful base backup exists (`status.lastSuccessfulBackup`), because CNPG's webhook refuses any downgrade (`can't downgrade from major 18 to 17`) and rollback is a restore. To roll back: `minerva databases restore <source-id>` creates a **new** Database at the old major from the backup (physical restore, the version cannot differ from the source), then repoint the Applications (`database_ref`) and delete the broken one. In-place upgrade downtime is about 87 seconds for a small database and grows with size; whether the old PVC survives a failed `pg_upgrade` is untested |
| Restore refuses a `target_time` or the restored Database goes `FAILED` | `ListRestorePoints` for the earliest point; the recovery Job's logs | The upper bound is the last archived WAL commit, which the API cannot report, so a time past it passes validation and fails during recovery (`recovery ended before configured recovery target was reached`, spike D5). Pick an earlier time, or wait for the next WAL switch. A deleted Database can be restored for 7 days after deletion (a tombstone ConfigMap in the Environment Namespace carries the restorable range; Project deletion leaves none) |
| Upgrading the CNPG operator | Release notes of the target chart; `helm diff` of `deploy/helm/cloudnative-pg` | Bump `CNPG_CHART_VERSION` in `deploy/dev/cluster/versions.env` and the chart dependency together (the chart test enforces it), try it on the dev cluster first (`make dev FEATURES=application`), then upgrade workload clusters one at a time. Running `Cluster`s keep serving while the operator restarts; a new operator version may roll the instance Pods (single-instance Databases get a short outage), so do it in the platform maintenance window. CRDs are installed by the upstream chart: `helm upgrade` does not update CRDs from `crds/`, so apply them explicitly when the release notes change them |
| A Database cannot be deleted | `DeleteDatabase` returns `FAILED_PRECONDITION` | `deletion_protection` is on: turn it off with `UpdateDatabase` first. Project deletion ignores the flag (`OnProjectDeleted`) and reports `IN_PROGRESS` until every `Cluster` and PVC is gone |
| A rotated password does not reach the Pods | `RotateDatabaseCredentials` listed `referencing_config_revisions` | Pods read the Secret at start: restart the Applications. A Function needs a new FunctionVersion because its ConfigRevision is pinned. The role password itself is changed in Postgres by CNPG from `managed.roles`; check the operator log for the `ALTER ROLE` if the new password is refused |

## Metering Service (local development)

Design: [metering-service-design.md](../../design/metering-service-design.md); progress: [metering-service-implementation-todo.md](../../todo/metering-service-implementation-todo.md);
decision: ADR-0123. `metering-admin` reads usage from the five sources' `UsageSourceService` and keeps hourly and daily rows in its own Postgres.

1. `make dev-cluster-up` (the sources need a cluster) and point `KUBECONFIG` at its kubeconfig.
2. The dev Postgres volume predates `deploy/dev/compose/postgres-init/007-create-metering-database.sql`, so on an existing volume create the role once by hand:
   `docker compose exec postgres psql -U iam -c "CREATE ROLE metering WITH LOGIN PASSWORD 'metering'" -c "CREATE DATABASE metering OWNER metering"`.
3. Copy the `METERING_ADMIN_*` block of `.env.example` into `.env`, run `make dev FEATURES=metering`, then `make dev-bootstrap` to mint the ServiceAccount (registered as the trusted system service `metering`, the only caller the sources accept) and fill the source addresses.
4. A source whose `METERING_ADMIN_<SOURCE>_USAGE_ADDR` is unset is skipped with a warning at startup; its meters are simply not collected.

## AI Service (local development)

Design: [ai-service-design.md](../../design/ai-service-design.md); progress: [ai-service-implementation-todo.md](../../todo/ai-service-implementation-todo.md);
decision: ADR-0128. `ai-admin` stores each scope's BYOK LLM API key sealed with secretbox in its own Postgres.

1. The dev Postgres volume predates `deploy/dev/compose/postgres-init/008-create-ai-database.sql`, so on an existing volume create the role once by hand:
   `docker compose exec postgres psql -U iam -c "CREATE ROLE ai WITH LOGIN PASSWORD 'ai'" -c "CREATE DATABASE ai OWNER ai"`.
2. Copy the `AI_ADMIN_*` block of `.env.example` into `.env` and replace `AI_ADMIN_DEV_MASTER_KEY` with `openssl rand -base64 32`. Losing that key makes every stored API key unreadable.
3. `make dev FEATURES=ai`, then `make dev-bootstrap` to mint the ServiceAccount (registered as the trusted system service `ai`; the name must match `AI_ADMIN_AUDIT_SOURCE_SERVICE`) and import the `ai` permission catalog. Restart `make dev FEATURES=ai` afterwards so it picks up the Hydra credential.
4. Creating or editing a credential probes the provider once per model (fast and smart) and stores nothing if the probe fails, so the dev machine needs outbound HTTPS to the provider. `base_url` must be `https` and resolve to a public address; to point at a local Ollama set `AI_ADMIN_ALLOW_INSECURE_ENDPOINTS=true` (never in production).
5. `AnalyzeFailure`, `Chat` and `DesignArchitecture` are off (`Unimplemented`) until `AI_ADMIN_GATEWAY_URL` (the public gateway `host:port`, e.g. `localhost:8000`) is set. Their tools run inside `ai-admin` and call the gateway with the caller's own bearer token, so they never see more than the caller could read; `mcp-adapter` is not needed.
   `AnalyzeFailure` and `DesignArchitecture` also need Valkey for their results (ADR-0159): with `AI_ADMIN_GATEWAY_URL` set, `ai-admin` does not start without `AI_ADMIN_VALKEY_ADDR`. On a shared Valkey give it its own ACL user limited to `ai:*` (`AI_ADMIN_VALKEY_USERNAME`/`PASSWORD`, chart values `valkey.*`).
6. `DesignArchitecture` validates its final manifest through the same gateway (read-only; nothing is applied). With the Helm chart set `config.gatewayURL`; the gateway's Traefik must accept connections from the `ai` namespace.
6. Optional: `LLM_IT_API_KEY`/`LLM_IT_BASE_URL`/`LLM_IT_MODELS` enable `pkg/llm/integration_test.go` against a real provider (the key stays in the environment only).

## Manifest Service (local development)

Design: [manifest-service-design.md](../../design/manifest-service-design.md); decision: ADR-0179. `manifest-admin` needs Postgres (registered templates only), IAM and the public gateway.

1. On a dev Postgres volume that predates `deploy/dev/compose/postgres-init/010-create-manifest-database.sql`, create the role once by hand and re-run `make dev-up`:
   `docker compose exec postgres psql -U iam -c "CREATE ROLE manifest WITH LOGIN PASSWORD 'manifest'" -c "CREATE DATABASE manifest OWNER manifest"`.
2. Copy `MANIFEST_ADMIN_DATABASE_URL` from `.env.example` into `.env`. `manifest-admin migrate` creates the tables (`make dev-up` runs it).

## Secret Service (local development)

Design: [secret-service-design.md](../../design/secret-service-design.md); decision: ADR-0153. `secret-admin` needs Postgres and IAM only, no cluster.

1. On a dev Postgres volume that predates `deploy/dev/compose/postgres-init/009-create-secret-database.sql`, create the role once by hand and re-run `make dev-up`:
   `docker compose exec postgres psql -U iam -c "CREATE ROLE secret WITH LOGIN PASSWORD 'secret'" -c "CREATE DATABASE secret OWNER secret"`.
2. Copy the `SECRET_ADMIN_*` block of `.env.example` into `.env` and replace `SECRET_ADMIN_DEV_MASTER_KEY` with `openssl rand -base64 32`. Losing that key makes every stored value unreadable.
3. `make dev FEATURES=secret`, then `make dev-bootstrap` to mint the ServiceAccount (registered as the trusted system service `secret`) and import the `secret` permission catalog. Restart afterwards so it picks up the Hydra credential.
4. Audit events are sent only when `SECRET_ADMIN_AUDIT_WRITER_ADDR` is set (with `make dev FEATURES="secret audit"`).

## Secret Service (operations)

Deployment shape: `secret-admin` (`deploy/helm/secret-admin`) serves `SecretService` on `:8130` behind Traefik and `ServiceOperatorService` on the
internal `:8131`. Its database is its own (`db/secret`, migrated by the pre-upgrade Job). It never calls the Kubernetes API. `secret` is an
`OPT_IN` service. Set `audit.writerAddr` in production: without it, value reads leave no record (ADR-0153). `config-admin` reads `secretRefs`
through the public gateway with the caller's token, so set its `config.secretServiceURL`.

**Master key**: generate with `openssl rand -base64 32`, put it in a Secret that only `secret-admin` mounts, reference it with
`secretEncryptionKeyRef: k1=env:NAME` and share it with no other service. Keep a copy outside the cluster (ADR-0137). **If every key in the ring
is lost, every stored value is lost**: there is no recovery, and each owner has to store their values again.

**Rotating the master key**: prepend the new key as the first ring entry keeping the old one (`k2=env:NEW,k1=env:OLD`), roll out to every
replica, run `secret-admin rotate-secret-key` with `SECRET_ADMIN_DATABASE_URL` and the same ring until it reports `rewrapped=0` and no
failure, then drop the old key. It is safe while the server runs. Keep the old key as long as any database backup that needs it is retained.

With the chart: list **both** keys in `secretEnv` while both are in the ring, and set the ring from a values file. `helm --set` /
`--set-string` splits a value at an unescaped comma, which silently leaves one key in the ring (write `\,` if you must use it). Wait until the
old Pods are gone, then run the command inside a new one (the image's binary is `/service`, which also takes the ring from its environment):

```sh
kubectl -n secret exec deploy/secret-admin -- /service rotate-secret-key
```

With only the new key in the ring before every row is rewrapped, reads of the remaining rows answer `Internal`; put the old key back.

**Key usage limit**: the alert `SecretMasterKeyEncryptionsHigh` fires at 40,000,000 encryptions under one key (random 96-bit nonces stay safe
below 2^32). Rotate when it fires.

**Restoring the database**: restore Postgres, then start `secret-admin` with a ring that holds every key the restored rows name. Values added
after the restore point are gone; versions destroyed or secrets purged after it come back and must be destroyed or deleted again.

**A secret value leaked**:

1. Revoke or change the credential at its issuer. Nothing below takes back a value that was already read.
2. Add the new value as a version, then disable and destroy the leaked version.
3. `ConfigRevision`s that referenced it still hold the copy in a K8s Secret: create a revision referencing the new version, redeploy, and delete
   the old revisions. SDK caches keep a value for up to 60 seconds.
4. Read who accessed it from the audit log (`secret.versions.access`, with name and version, denials included).

| Symptom | Cause / action |
|---------|----------------|
| `AccessSecretVersion` answers `Internal`, log says a value cannot be opened | The ring lacks the key that sealed the row, or the row was moved (the AAD binds project, secret and version). Restore the key |
| `ResourceExhausted` on reads | Per-principal limit (20/s, burst 100 per replica). Use the SDK cache, or raise `config.accessRatePerSecond`/`accessBurst` |
| Creating a `ConfigRevision` with `secretRefs` answers `Unavailable` | `config.secretServiceURL` is unset, the gateway is unreachable from `config-admin`, or `secret-admin` is down |
| Creating it answers `PermissionDenied` | The caller needs `secret.versions.access` on the Project (role `secret.accessor`), not only Config permissions |
| No `secret.*` audit events | `SECRET_ADMIN_AUDIT_SOURCE_SERVICE` must equal the trusted system service name (`secret`) exactly |

## AI Service (operations)

Deployment shape: `ai-admin` (Helm chart not written yet, todo Phase 8) serves `AiService` and `AiOperatorService` on `:8125` and `ServiceOperatorService` on the internal `:8126`. Its database is its own (`db/ai`). `AiOperatorService` shares `:8125` with the tenant service; only the Traefik router (`ai-operator-api`, `internal` entryPoint) keeps it off the public side, so keep `ai-operator-routers.yml` out of the public entryPoints.

**Enabling it**: `ai` is an `OPT_IN` service (it depends on `iam`). Enable it per Project with `EnableService`; without a usable credential `AnalyzeFailure` answers `FAILED_PRECONDITION`. A Project resolves its key as PROJECT scope, then the owning Organization's key (an Organization owner registers it); the Operator key is never used for tenants.

**Rotating the master key**: same procedure as the login IdP key (see "Login IdP master-key rotation"), with `AI_ADMIN_SECRET_ENCRYPTION_KEY_REF` and `AI_ADMIN_DATABASE_URL`: prepend the new key keeping the old one, roll out to every replica, run `ai-admin rotate-secret-key`, repeat until `rewrapped=0`, then drop the old key. Each API key is bound to its row (scope, scope id, credential id) by the AAD, so a ciphertext copied to another row will not open. Losing every key in the ring makes all stored API keys unreadable; they must be registered again.

**Rotating a provider API key**: `minerva ai credentials update <id> --api-key-stdin` (or the Console). The new key is probed first; on failure the old one stays.

Symptom → cause → action:

| Symptom | Check | Cause / action |
|---------|-------|----------------|
| Creating or updating a credential answers `InvalidArgument: credential verification failed` | The message (the key is `[redacted]`) | Wrong key, wrong `base_url`, or a model name the provider does not serve. Slow reasoning models can take up to 120s to answer the probe |
| `base_url` rejected | `ai-admin` log | Not `https`, or the name resolves to a loopback/private/link-local/metadata address. Every resolved address is checked, so one internal record rejects the host |
| `AnalyzeFailure`, `Chat` or `DesignArchitecture` answers `Unimplemented` | `AI_ADMIN_GATEWAY_URL` | Not set. Set it and restart |
| `AnalyzeFailure` answers `Unavailable` | `ai-admin` log for the tool connection | The gateway at `AI_ADMIN_GATEWAY_URL` is unreachable, or a required read-only tool is missing (the connection fails closed rather than run with fewer tools) |
| `DesignArchitecture` returns `valid=false` with a gateway error | `ai-admin` log, NetworkPolicy/Traefik from the `ai` namespace | The gateway is unreachable from `ai-admin`, or the caller lacks read permission on a referenced resource |
| `DesignArchitecture` answers `ResourceExhausted` | `ai_runs.error_code` | Run budget (400,000 tokens) or daily cap. Very large requirements may need to be split |
| `AnalyzeFailure` answers `FailedPrecondition` | `GetEffectiveAiCredential`; credential `last_error` | No enabled credential for the Project/Organization, or the provider rejected the key (`VerifyAiCredential` re-probes and records it) |
| `AnalyzeFailure` answers `ResourceExhausted` | `ai_runs.error_code` (`run_budget` or `daily_limit`) | The run hit its step/token budget, or the credential's daily token cap. The daily total is per credential (UTC day) across all Projects using it |
| `GetAiRun` answers `FAILED` with `Canceled` or `Interrupted` | `ai-admin` restarts | The replica running it stopped. Runs are not resumed: start it again |
| `GetAiRun` answers `AVAILABLE` with `ResultExpired` | — | Results are kept for one hour. Start the run again |
| `GetAiRun` answers `Unavailable` | `ai-admin` log `read result failed` | Valkey is unreachable or the ACL user lacks access to `ai:*` |
| `AnalyzeFailure` or `DesignArchitecture` answers `ResourceExhausted: too many runs` | — | Three runs per principal (32 per replica) at once. Wait for one to finish |
| A model answers but evidence is empty | Compare with the build/release logs | Evidence is kept only if the excerpt appears in a tool result; a quote the model invented is dropped by design |
| Gemini 3 family answers 400 on the second step | `pkg/llm` tests | The tool call's `extra_content` (`thought_signature`) must be sent back unchanged; do not rewrite `ToolCall` in the loop |
| No `ai.*` audit events | `audit-writer` log for `source_service` | `AI_ADMIN_AUDIT_SOURCE_SERVICE` must equal the trusted system service name (`ai`) exactly |

Metrics: `minerva.ai.llm.request.duration` (labels `provider`, `operation`, `outcome`) and `minerva.ai.llm.tokens` (`type`). Model names are not labels. Each run is a row in `ai_runs` (status, steps, tokens, `error_code`, never the raw error text) and an `ai.runs.complete` audit event carrying `on_behalf_of`.

## Metering Service (operations)

Deployment shape: `metering-admin` (`deploy/helm/metering-admin`) runs once in the Platform cluster with two replicas: one holds the Postgres
advisory leader lock and collects, the other serves the API and takes over when the leader goes. Its database is its own (`db/metering`); the
role needs DDL rights because the process creates the monthly partitions of `usage_hourly`. A `pre-install,pre-upgrade` Job
(`metering-admin migrate`, database URL only) applies the migrations first, so a bad migration fails the release before any replica rolls; the
serving process never migrates (ADR-0143). Set `sources.<workloadobs|build|registry|storage|database>` to each
source's `UsageSourceService` address (Traefik's internal entryPoint, `deploy/helm/traefik/dynamic/usage-source-routers.yml`); a source left out is skipped
with a warning and its meters are not collected. `deploy/helm/prometheus` scrapes `metering-admin` (job `metering-admin`, tenant port) and
loads `rules/metering-alerts.yml`.

**Prometheus retention requirement: at least 3 days** (`--storage.tsdb.retention.time=3d` or more). Metering reads `workloadobs-admin`'s
usage from Prometheus and can only recover an hour from there while the samples exist; the late-data window (3h) plus a backfill after an
outage needs the margin. Metering warns at startup and hourly when a cluster reports less (`retention` log lines; `ClusterRetention` in the
usage response). Raise the retention rather than lowering the alert.

Metrics (per `source`: `<source>/cluster:<id>` for a per-cluster collector, `build`, `registry`, `storage`, `database`, `rollup:daily`),
computed from the last 7 days of `collector_runs` on each scrape:

| Metric | Meaning |
|--------|---------|
| `minerva_metering_collection_lag_seconds` | Seconds since the end of the newest collected period. Absent for a source with no ok period in the window. |
| `minerva_metering_collection_failed_periods` | Periods currently failed (retried every tick; capped at 100). |
| `minerva_metering_collection_gap_periods` | Periods closed as a gap: data that was never collected. |

Symptom → cause → action:

| Alert / symptom | Check | Action |
|-----------------|-------|--------|
| `MeteringCollectionLagging` (one source) | Operator Console › Platform › Usage › collection status, or `GetCollectorStatus` (`last_error`, `failed_period_start_times`). | `last_error` names the cause: the source is down or refusing the call (its `UsageSourceService`, the Traefik internal router for its Host, the `metering` trusted system service registration), or the Prometheus it reads is unreachable. Fix the cause; the next tick (10 minutes) collects the missing hours without any further action. |
| `MeteringCollectionLagging` (all sources) / `MeteringCollectionMetricsMissing` | Is any replica the leader? `SELECT count(*) FROM pg_locks WHERE locktype='advisory'` in the metering database. Pod logs for `collection tick failed`. | No leader means no collection: check that the pods are Ready and can reach Postgres. Metrics missing altogether: `metering-admin` is down, the scrape job `metering-admin` is failing, or the database is unreadable (the gauges report nothing then, never zeros). |
| `MeteringRollupLagging` | `rollup:daily` in the collection status. | A day is rolled up after it ends plus the 3h late window. A lagging rollup is a failing database write or a source that never settled: look at `last_error`. `usage_daily`, and so every day/month view and the Operator aggregates, is stale until it catches up; hourly views are unaffected. |
| `MeteringCollectionFailing` | `failed_period_start_times` and `last_error`. | Same as lagging. A period stays `failed` and is retried every tick until it is collected or passes the late window. |
| `MeteringCollectionGap` | The period and source in the collection status (`gap_periods`). | See below: a gap is final. Find why the source could not answer for more than 3 hours and fix it so it does not repeat. |

**Backfill.** There is no backfill command. Every tick looks back `METERING_ADMIN_BACKFILL_HORIZON` (default 72h, the minimum Prometheus
retention) and collects each hour that is neither `ok` nor `gap`. After a first start, a long leader outage or a source outage, restoring the
service is the backfill: hours inside the horizon are collected from the source's own history, as long as that history still exists. For an
outage longer than 72h, raise `config.backfillHorizon` only if the Prometheus retention is longer too; hours beyond the retention can only
be closed as gaps.

**Gaps are permanent.** An hour that still cannot be collected after the late window (3h) is closed as a gap: its rows carry no quantity and
`complete=false`, so every view shows "missing", never 0. The collector leaves a `gap` run alone, and `usage_hourly` rows with `closed_at`
set are never rewritten (and the daily rollup may already include them), so re-collecting later does not repair them. Do not edit
`collector_runs` or `usage_hourly` by hand to force it; a repair would have to reopen the hour and redo the rollup together, which no
tooling does in v1. Restore service inside the 3h window to avoid the gap in the first place.

**Migrations.** A migration killed half-way leaves `schema_migrations` dirty and the Job fails every retry. Inspect the migration
(`SELECT * FROM schema_migrations`), repair the schema by hand, then `migrate force <version>` with the golang-migrate CLI against the
database, and rerun the release.
