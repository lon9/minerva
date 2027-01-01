# Runbook: Incidents, key rotation, offboarding and recovery

Part of the [Runbook](../RUNBOOK.md); the index there maps section names to files.

## Login IdP master-key rotation (ADR-0120)

Client secrets of Operator-registered (`source=api`) login IdPs are stored AES-256-GCM encrypted. Each row carries the id of the master key that sealed it, and `IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF` (`<key_id>=<ref>[,<key_id>=<ref>...]`) lists every key IAM Admin can open; the **first** entry is the one new secrets are sealed with. `source=config` providers keep only a `secret_ref` and are unaffected. Rotate on a schedule or after a suspected key leak:

1. Generate a new 32-byte key (`openssl rand -base64 32`) and store it where the ref points (`env:`/`file:`).
2. Prepend it to the key ring, **keeping the old key**: `IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF=k2=file:/run/secrets/k2,k1=file:/run/secrets/k1`. Roll this out to every IAM Admin replica. Until all replicas have it, a secret sealed with `k2` cannot be opened by a replica that only knows `k1` (login with that provider fails), so finish the rollout before step 3.
3. Run `iam-admin rotate-secret-key` with the same `IAM_ADMIN_DATABASE_URL` and `IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF`. It re-encrypts every `source=api` secret under `k2` and prints `active_key=k2 rewrapped=N already_current=M skipped=K` (never a secret). It is idempotent and safe while IAM Admin serves traffic.
4. If `skipped` is non-zero an Operator edited that provider while the command ran (its newer secret is kept); run the command again. A non-zero exit lists the providers it could not open (their key is missing from the ring); fix the ring and re-run.
5. Once a run reports `rewrapped=0 skipped=0` and no errors, remove `k1` from the key ring and roll it out. Check step 4 first: an enabled provider still sealed by a removed key makes IAM Admin refuse to start (`validate login providers ... decrypt client secret`), and on a running replica only that provider drops out of the login screen.

## Sealed values written before the AAD encoding change (ADR-0153)

The AAD of every `pkg/secretbox` value is now length-prefixed (`secretbox.AAD`), so values sealed by an older build no longer decrypt. Nothing is migrated (pre-release). On a dev or Kind environment that holds old rows, register them again:

| Stored value | Symptom | Action |
|---|---|---|
| Login IdP client secret (`source=api`) | iam-admin refuses to start with `validate login providers ... decrypt client secret`, or the provider drops off the login screen | Register the secret again; if iam-admin cannot start, delete the row in `identity_providers` first and register the provider again after boot |
| AI BYOK API key | `ai-admin` cannot open the credential | `minerva ai credentials update <id> --api-key-stdin` |
| Notification webhook URL | Deliveries to the destination fail to open the URL | Delete the destination and create it again |

Login-state cookies and pending device authorizations are short-lived; start the login again.

## Project deletion does not progress (ADR-0074)

Entry points: the `ProjectDeletionTaskFailed` / `ProjectDeletionTaskSlow` alerts, or a user saying
`project delete` "did nothing". After the 30-day grace period, project-admin runs one cleanup task per
service (`OnProjectDeleted`), stage by stage in reverse dependency order. A stage starts only when the
previous one is DONE or SKIPPED, so one stuck task holds back everything after it.

How a stall ends: an unreachable or failing service is retried with backoff up to 5 attempts; one that
keeps answering `IN_PROGRESS` is failed after 6 hours. Either way the task becomes `FAILED`, and a
`FAILED` task is **never called again** until an operator acts. `ProjectDeletionTaskSlow` fires at 4 hours
`IN_PROGRESS`, before that happens.

1. Find the Project: `minerva-operator projects deletions list` shows each DELETING Project with its
   task counts per state. A non-zero `FAILED` or a long-running `IN_PROGRESS` is the one.
2. Find the service: `minerva-operator projects deletions get --project <id>` prints each task with its
   stage, state, attempts and last error. The first non-DONE task in stage order is the blocker; later
   `PENDING` tasks are only waiting for it.
3. Read the cause in that service, using the last error as the lead (and `kubectl -n <ns> logs` of the
   service's admin Pod). Typical causes: the service's `OnProjectDeleted` endpoint is down or not
   routed; a Namespace stuck `Terminating` (a finalizer that never completes); a dependency such as
   the S3 gateway is unreachable. `application`, `database`, `kv` and `workspace` ask only the Project's
   own workload cluster: a failure there means that cluster is down, or is no longer in the service's
   cluster list (`unknown workload cluster`). Restore the cluster or its kubeconfig and retry; skip only
   when the cluster is gone for good.
4. Decide:
   - **Retry** when the cause was transient or you have fixed it:
     `minerva-operator projects deletions retry --project <id> --service <name>`. This puts the task
     back to PENDING with attempts reset; the next tick (every 30 seconds) calls the service again.
   - **Skip** only when the task can never succeed and the leftovers are acceptable (the service
     was removed, or its data is already gone):
     `minerva-operator projects deletions skip --project <id> --service <name> --reason "<why>"`.
     The service's cleanup never runs, so resources it owns may remain. The reason goes to the audit log.
     Afterwards check for leftovers with `minerva-operator orphaned-resources list` and
     `minerva-operator projects missing`.
5. Confirm: `deletions get` shows the task DONE/SKIPPED and the next stage moving; when every task is
   terminal the Project becomes DELETED. A Project that is already DELETED no longer appears in the list.

Do not skip a task just to make the alert stop: when in doubt, retry once after fixing the cause and
keep the Project in DELETING. It cannot be restored (`project undelete` works only during the grace period), so skipping is the irreversible choice; waiting only delays the cleanup.

Not yet verified end to end (docs/todo/review-followup-implementation-todo.md G-19): what a user sees after `retry` / `skip`.

## Offboarding a person or a compromised account (ADR-0139)

**The guarantee: from the moment you run the steps below, an issued access token keeps working for at
most 10 minutes (`ttl.access_token`).** Nothing shorter is promised: there is no revocation list and
services verify the JWT locally (ADR-0006). IAM Authz (every `CheckPermission`) denies the person at
once, within about 5 seconds (it caches the set of deactivated users for that long), so the 10 minutes
only applies to paths that do not ask IAM Authz. Trusted ServiceAccount and Operator tokens follow the
same 10 minutes.

1. **Deactivate the user** (Operator only; you cannot deactivate yourself). Find the id first:

   ```sh
   minerva-operator users list            # id, email, STATUS
   minerva-operator users deactivate --user <user-id>
   ```

   From then on the user gets no new token (login, device login and refresh are refused by IAM's token
   hook), IAM Authz denies every check, and the user's Hydra consent/login sessions and refresh tokens are
   revoked, so the 24 hour refresh token cannot bring them back. The command is idempotent. If it fails
   with `UNAVAILABLE` ("the user is deactivated but revoking their sessions failed"), the flag is already
   set: run it again once Hydra Admin is reachable.
2. **If the person was an Operator**, also run `minerva-operator operators revoke --user <user-id>`
   (refused when it would leave no Operator). The `is_operator` claim disappears at the next token, so
   this too takes up to 10 minutes on paths that read the claim.
3. **Remove them from each Organization** they belong to (an Organization owner:
   `minerva organizations members remove --organization <org> --principal <user-id>`). The exclusion also
   removes their RoleBindings and group memberships from every Project the Organization owns, through
   IAM (`RemovePrincipalFromOrganization`), so the permission is gone at once even though the token
   lives on. If that step fails, the command returns `UNAVAILABLE` ("member excluded but removing their
   project access failed; retry"): the member is already excluded, so run the same command again; it is
   idempotent and removes what is left. `organization-admin` only does this when
   `ORGANIZATION_ADMIN_IAM_PLATFORM_ADDR` is set (it warns at startup when it is not).
4. **For a compromised account, rotate what it could read**: Git credentials, Config values and any
   ServiceAccount keys it created (`minerva iam service-accounts rotate-key`).
5. To bring the person back, `minerva-operator users reactivate --user <user-id>`. Revoked sessions do not
   return: they log in again. RoleBindings removed with an Organization exclusion are not restored.

Check: `minerva-operator users list` shows STATUS `deactivated`; the audit log has `iam.users.deactivate`.

## Platform unreachable from the workload clusters (ADR-0142)

What tenants see. Measured on 2026-11-28 by stopping the Platform VM for about 13 minutes (one node
per cluster; the timeline and what was not measured are in
[ADR-0142](../../adr/0142-platform-outage-keeps-iam-endpoints-fail-closed-with-a-30-second-grace.md)).
A stop on Vultr (2026-12-12) agreed: `IAM` calls answered from the allow cache first, then `503` after
5 s from about 25 s in, and everything recovered without a manual step about 6.5 minutes after the start.

| What | While the Platform is unreachable |
|---|---|
| `PUBLIC` endpoints | Keep answering |
| `IAM`-mode endpoints | `503` within 30 s (about 6 s in the measurement). No new tokens can be issued |
| A restarted or scaled-from-zero workload whose image is on the node | Starts (a deleted Pod and `PUBLIC` Functions were measured) |
| A Pod whose image is not on the node (new node, image garbage-collected) | `ImagePullBackOff`: the registry is on the Platform |
| Function PubSub triggers | Wait and retry; the one message checked, published just after the restart, was delivered |
| Console, CLI, Platform APIs | Unavailable |

Recovery needed no manual step in the workload clusters, but it is not immediate. In the
measurement, from the request to start the VM: tokens could be issued after about 4 min, and Pods in
`ImagePullBackOff` returned after about 7 min (the kubelet retries at most every 5 min). Before
intervening, wait 10 minutes, then check the Platform Pods (`kubectl get pods -A`). Deleting a Pod
that is in `ImagePullBackOff` makes the kubelet pull again at once; this was not needed or tried.

On OCI (NSG rules) and on Vultr (firewall group rules), removing a rule does not stop connections that
are already established. To stop traffic during an incident, do not rely on the rule alone. On Vultr
the firewall group also does not filter traffic inside the VPC.

## IAM Admin ↔ Hydra dependency (startup order and outage blast radius)

IAM Admin and Hydra depend on each other, but the loop does not deadlock at startup:

- **IAM Admin → Hydra Admin API**: OAuth2 client registration (Web/Operator Console, MCP, CLI device
  bridge) runs on every boot and is idempotent. If Hydra Admin is unreachable, `iam-admin` exits
  with an error (fail-fast) and relies on the process supervisor to restart it, so start Hydra first.
- **IAM Admin → Hydra token endpoint**: gRPC clients built with `pkg/svcauth` are lazy
  (`grpc.NewClient` plus a token source that fetches on the first RPC), so dialing does not need
  Hydra at boot.
- **Hydra → IAM Admin `/iam/token-hook`**: Hydra calls it before every token issuance, including
  IAM Admin's own Client Credentials grant (`deploy/dev/compose/hydra/hydra.yml`).

**Blast radius**: while no `iam-admin` replica is serving `/iam/token-hook`, Hydra cannot issue
*any* new access token, so every trusted service (Project, Audit senders, Notification, Application,
Registry, ...) fails once its current token expires. Access tokens live 10 minutes
(`ttl.access_token`), so expect cascading failures roughly 10 minutes into an IAM Admin outage.
Already-issued tokens keep working until then. Run more than one `iam-admin` replica in production
and treat IAM Admin as part of the token-issuance critical path.

**Cold start**: the first-ever IAM Admin ServiceAccount does not exist until `make dev-bootstrap`
runs (see above), so token requests with its client credentials fail until then.

### Platform Postgres: point-in-time restore (TST-04, drilled on Kind 2026-11-20)

The Platform Postgres (`deploy/helm/postgres`, CloudNativePG Cluster `postgres`) archives WAL continuously through the
Barman Cloud plugin and takes a daily base backup (`backup.schedule`, kept `retentionPolicy`). Backups go to the
ObjectStore `postgres-backups` (SeaweedFS in the Kind stack). Everything written after the target time is lost.

1. Scale `cloudnative-pg` (the operator) up if it is parked (`0/0` on Kind to save memory), and wait for its webhook.
2. **Name the recovery cluster `postgres`**, i.e. delete the broken Cluster and create the new one under the same
   name. A differently named cluster is not allowed to reach SeaweedFS by `seaweedfs-internal`
   (it opens 8333 only to Pods labelled `cnpg.io/cluster=postgres`), and the restore then hangs silently at
   "Downloading backup catalog" with no error in the log.
3. Install the chart with the restore values added to those the release already uses:
   `recovery.enabled=true`, `recovery.serverName` (the broken Cluster's `backup.serverName`; `postgres` if it had
   none), `recovery.targetTime` (RFC 3339, with zone; omit it to recover to the end of the WAL), and a **new**
   `backup.serverName` such as `postgres-r1`. The restored Cluster archives there: writing into the folder it
   restores from would mix the two histories, and the chart refuses it. Keep the new `backup.serverName` in the
   release's values from then on (the next restore reads it); `recovery.*` is read only at creation, so set
   `recovery.enabled=false` again at the next upgrade.
4. Wait for the Cluster to be `Cluster in healthy state`. The drill restored a 6-hour-old target in about 2 minutes
   (base backup fetch plus WAL replay); allow longer for a large database.
   `Cluster.status.firstRecoverabilityPoint` stays empty with the plugin, so it cannot tell you the oldest restorable
   time; check the oldest base backup in the bucket instead.
5. **Take a base backup now.** The new `backup.serverName` folder holds only WAL until one completes, the
   `ScheduledBackup` does not run again for the restored Cluster before its next scheduled time, and
   `PlatformPostgresBackupMissing` fires after an hour. Create a `Backup` (`method: plugin`, `pluginConfiguration.name:
   barman-cloud.cloudnative-pg.io`, `cluster.name` the Cluster's) and wait for `completed`.
6. Point the services at the restored cluster (same name and Service, so no config change), then run the
   reconciliation below.

Drill result: with a marker table (row 1 before the target time, row 2 after), the restored cluster held row 1 only.
The row counts of the iam, project, organization, routing, pubsub and audit tables matched the source
(`project_quotas` 28, `projects` 37). Only tables that keep being written after the target (metering
`usage_samples`, notification, hydra access tokens) were lower, as expected.

**Recovery order** (ADR-0137): the keys, the Platform cluster's etcd (it holds the definitions of the Postgres Clusters;
on k3s, "Restoring etcd on k3s" in [application-execution.md](application-execution.md)), Platform Postgres, the filer
metadata Postgres, SeaweedFS, then the etcd of separate workload clusters. Then run the reconciliation.
The commands for a cluster that is gone entirely are in "The whole cluster lost" below.

**Reconciliation after a restore** (the stores can now disagree about what exists):

- Quotas: `project_quotas` against the Projects that exist (a Project created after the target time is gone from
  Postgres but its CRDs and buckets may still exist; one deleted after it comes back).
- Orphans: open the Operator Console **Orphaned Resources** page (or watch `paas_orphan_resources`); it lists CRDs
  whose Project is gone and never deletes anything.
- Custom domains: Routing's rows against the live Ingress/DNS state; re-run the Routing sync and fix the mismatches.
- Logins: confirm Hydra and IAM Admin can issue and verify a token (`minerva auth login`), because the Hydra tokens
  issued after the target time no longer exist and clients must sign in again.

Record every manual fix you make during a drill; that list is part of the TST-04 result.

### The whole cluster lost: everything from the off-cluster backups and the saved keys (R-05 and R-07, drilled on real machines 2026-12-26)

All three servers and their disks are gone. What is left is the bucket outside the cluster and the saved keys
([production-install.md](../production-install.md), chapter 3: `server-token`, `bootstrap/` and the backup credentials).
Follow the steps in this order; each one needs the one before it. The drill took 16 minutes until the console, the
login and the registry answered, and 23 until the applications ran again, with little data (see "Drill result").

**1. The state directory.** Make a new one from the saved keys: `server-token`, `bootstrap/` and the backup credentials.
With `deploy/infra/vultr-ha` also `tls/`: Tofu cannot plan or destroy without the certificate files its variables name.
Write the server list again (`deploy/infra/vultr-ha/README.md`). Leave the old directory alone if there is one.

**2. The cluster.** Do "Restoring etcd on k3s", case 3B, in [application-execution.md](application-execution.md), then `wire.sh pre-helm`
and `wire.sh pull-credentials platform`. The second also renders the values again, with what the bootstrap had saved
as the last layer: check that `work/platform/bootstrap/` in the state directory is not empty before any `helmfile sync`.
Without it every service is given the client `bootstrap-placeholder` and cannot sign in to the others.

Every Pod that has a volume now waits for a directory that no longer exists. That is expected.

**3. Both Platform databases** (`postgres`, then `seaweedfs-meta`; they can run at the same time). Stop SeaweedFS first:

```sh
kubectl -n paas-storage scale deploy/seaweedfs-s3-gateway statefulset/seaweedfs-filer --replicas=0

restore() {   # NAMESPACE RELEASE
  helm -n "$1" get values "$2" -o yaml >"$2-values.yaml"
  printf 'recovery:\n  enabled: true\n  serverName: %s\nbackup:\n  serverName: %s-r1\n' "$2" "$2" >"$2-recovery.yaml"
  kubectl -n "$1" delete clusters.postgresql.cnpg.io "$2" --wait --timeout=60s
  kubectl -n "$1" delete pvc -l cnpg.io/cluster="$2" --wait=false
  helm -n "$1" upgrade "$2" deploy/helm/postgres -f "$2-values.yaml" -f "$2-recovery.yaml" --timeout 15m
}
restore postgres postgres
restore paas-storage seaweedfs-meta
kubectl get clusters.postgresql.cnpg.io -A      # both: Cluster in healthy state
```

If a database had been restored before, `recovery.serverName` is its current `backup.serverName` (`postgres-r1`) and the
new name the next one (`postgres-r2`). Then take a base backup of each (step 5 of the point-in-time restore above), and
**keep the new name of `postgres`**, or the next `helmfile sync` goes back to the old folder:

```sh
mkdir -p "$MINERVA_MC_STATE/bootstrap/stack-secrets/overlays/postgres"
printf 'backup:\n  serverName: postgres-r1\n' >"$MINERVA_MC_STATE/bootstrap/stack-secrets/overlays/postgres/restored.yaml"
deploy/infra/vultr/wire/wire.sh values
```

The file is part of the saved keys from now on. `seaweedfs-meta` is not in the helmfile; keep its values file.

**4. Empty volumes for the stores that have no backup or are filled later** (NATS, ClickHouse, SeaweedFS):

```sh
empty() {   # NAMESPACE POD-PATTERN: delete the volumes, then the Pods waiting for them
  # By the volumes' names: a Pod evicted while its node was away is not there, but its old volume is.
  kubectl -n "$1" get pvc -o name | sed 's#.*/##' | grep -E "^data-($2)$" | xargs -r kubectl -n "$1" delete pvc --wait=false
  kubectl -n "$1" get pods -o name | sed 's#.*/##' | grep -E "^($2)$" | xargs -r kubectl -n "$1" delete pod --force --grace-period=0
}
empty nats 'nats-[0-9]'; empty nats-tenant 'nats-tenant-[0-9]'
empty clickhouse '(clickhouse|keeper)-[0-9]'
empty paas-storage 'seaweedfs-(master|volume)-[0-9]'
kubectl -n paas-storage delete pvc data-seaweedfs-filer-0 data-seaweedfs-filer-1 --wait=false   # no Pod: scaled to 0
kubectl -n paas-storage scale statefulset/seaweedfs-filer --replicas=2
```

**5. SeaweedFS.** The index came back in step 3, the data did not: every object is listed and none can be read. Keep the
buckets and remove what is in them, so that nothing lists an object that fails. Only do this when **all** volume servers lost
their disks; otherwise use "losing a volume server".

```sh
W() { kubectl -n paas-storage exec seaweedfs-filer-0 -- sh -c "echo '$1' | weed shell -master=seaweedfs-master-0.seaweedfs-master:9333 -filer=localhost:8888"; }
W "fs.verify /buckets" | tail -1          # every file is an error. If some verify, stop: a disk survived
for b in $(W "s3.bucket.list" | awk '{print $1}' | grep -E '^(bkt-|sys-|postgres-)'); do
  for e in $(W "fs.ls -a /buckets/$b" | awk '{print $NF}' | grep -vE '^(total|[0-9]+)?$'); do W "fs.rm -rf /buckets/$b/$e"; done
done
W "fs.verify /buckets" | tail -1          # 0 files
W "fs.configure" | grep fsync             # the sync rule came back with the index
kubectl -n paas-storage scale deploy/seaweedfs-s3-gateway --replicas=2
kubectl -n database rollout restart deploy/database-backup-credentials
```

**6. Longhorn.** Every disk is refused as a different one. Do the Longhorn part of 6.1 in
[production-install.md](../production-install.md) for each of the three nodes. The condition there (a good replica on
another node) cannot hold: the volumes are lost. The Platform's only hold monitoring data. Delete their PVCs **and the
Pods that wait for them** (a PVC stays `Terminating` as long as a Pod uses it), and sync the two releases again:

```sh
kubectl -n monitoring delete pvc prometheus-data victorialogs-data --wait=false
kubectl -n monitoring get pods -o name | grep -E '/(prometheus|victorialogs)-' | xargs -r kubectl -n monitoring delete --force --grace-period=0
kubectl -n monitoring wait pvc/prometheus-data pvc/victorialogs-data --for=delete --timeout=2m
eval "$(deploy/infra/vultr/wire/wire.sh env platform)"
helmfile -f deploy/helmfile/helmfile.yaml.gotmpl -l name=prometheus -l name=victorialogs sync --skip-needs
```

**7. The audit log.** ClickHouse is empty, but Postgres remembers that its tables were made. Forget that, and install again:

```sh
P=$(kubectl -n postgres get clusters.postgresql.cnpg.io postgres -o jsonpath='{.status.currentPrimary}')
kubectl -n postgres exec "$P" -c postgres -- psql -d audit -c 'DELETE FROM audit_clickhouse_schema_migrations'
eval "$(deploy/infra/vultr/wire/wire.sh env platform)"
helmfile -f deploy/helmfile/helmfile.yaml.gotmpl -l name=audit-admin sync --skip-needs
kubectl -n audit rollout restart deploy/audit-writer deploy/audit-admin
```

The events that were not archived yet are lost (up to a day).

**8. The replica.** Copy back `sys-database-backups` and the audit archives as in "Tenant databases: restoring from the
off-cluster replica" below. The values file is not among the saved keys; take it from the release:
`helm -n paas-storage get values backup-replicator -o yaml >backup-replicator.yaml`. An archive goes back to its physical bucket:
`restore.paths={audit-archive/<project id>/<bucket name>=<physical bucket>}` (`W "s3.bucket.list"` lists them).

**9. Apply everything once** (`helmfile sync`), so that nothing keeps a value from the restore. Then restart CoreDNS and
spread the Pods: the first server was up alone, and most Pods are on it.

```sh
kubectl -n kube-system rollout restart deploy/coredns
kubectl get pods -A -o wide --no-headers | awk '{print $(NF-2)}' | sort | uniq -c     # restart what sits on one node
```

**10. The tenants.** Their data comes back in this way, and they must be told:

- Databases: `minerva databases restore` into a new Database, then the applications need its new ID. The lost ones stay
  in an error state until they are deleted.
- Images: every application and Function must be built and released again. Until then it does not run.
- Objects in buckets and Pub/Sub messages: lost (ADR-0137).
- Usage: the hours that were not summed up yet stay a gap for Applications and Functions (Prometheus is not backed up).
  `MeteringCollectionFailing`, then `MeteringCollectionGap`, are expected for them.
- Secrets, configs, domains, quotas and logins: nothing to do. In the drill the old logins still worked.

**11. Check.** The reconciliation above, `kubectl -n kube-system create job --from=cronjob/etcd-snapshot after-restore` (and
the same for `paas-storage/backup-replicator` and `audit/audit-admin-archive`), and no Pod that is not ready. Delete the
decrypted snapshot.

Drill result (three servers of 8 CPUs, about 20 MB per tenant database, 1,394 objects). From the loss:

| | |
|---|---|
| Machines reinstalled | 1 min |
| Three nodes `Ready` with the snapshot | 6 min |
| Both Platform databases healthy | 10 min |
| SeaweedFS answers | 13 min |
| Console, login and registry answer | 16 min |
| Two tenant databases restored | 18 min |
| Applications built again and serving, custom domain included | 23 min |

`postgres` lost no row, not even those written after the last base backup: the last WAL had been archived before the loss.
A second drill the same day also brought everything back (console and login after 43 minutes, all applications after 52), but
steps 4, 6 and 8 were wrong and were corrected on the way. The corrected list has not been run from start to end yet.
Up to 5 minutes can be missing (`archive_timeout`). The etcd snapshot and the replica were taken 3 minutes before the loss, so this does not measure their RPO (1 hour and 1 day).

### SeaweedFS: losing the filer metadata Postgres (R-01, drilled on Kind 2026-12-24)

Applies to `deploy/examples/platform/seaweedfs-meta.yaml` + `seaweedfs.yaml`. The Cluster `seaweedfs-meta` (namespace
`paas-storage`) is the only index of every bucket and object; the volume servers keep the data but nothing can find it.

1. Stop the writers: scale the Deployment `seaweedfs-s3-gateway` and the StatefulSet `seaweedfs-filer` to 0.
2. Restore as in the section above, with the release `seaweedfs-meta` and its values file: delete the Cluster and its
   PVCs, then `helm upgrade` with `recovery.enabled=true`, `recovery.serverName=seaweedfs-meta` and a new
   `backup.serverName` such as `seaweedfs-meta-r1`. Leave `recovery.targetTime` empty to lose as little as possible.
3. Scale the filer and the gateway back up, read a sample of objects, and take the base backup (step 5 above).

What does not match afterwards: an object written after the last archived WAL is gone from the index and its data is
left on the volume servers; one deleted or overwritten after it is listed again but may fail to read. Find those with
`fs.verify` (next section, step 3).

Drill result: 40 objects of 200 KB, the Cluster (3 instances) and its PVCs deleted, restored to the end of the WAL from a
bucket outside the cluster in 107 s. All 40 read back with the same content through the S3 gateway, and new writes
worked. The WAL was switched by hand before the loss, so the drill does not measure the 5-minute RPO; the database was
tiny, so it does not measure the restore time of a real one either.

### Tenant databases: restoring from the off-cluster replica (R-06, drilled on Kind 2026-12-25)

For when SeaweedFS lost `sys-database-backups`. First tell the two cases apart:

- **The databases still run** (only SeaweedFS was lost). Nothing needs restoring. Archiving goes on by itself, but the
  WAL in the bucket is useless without a base backup, so **start a new one** of every Database now
  (`minerva databases backups create`). Do not count on a backup that was already running when the data was lost: the WAL
  it needs may be among what was lost, yet it can be listed as complete and move the earliest recovery point. Until the
  new one completes there is nothing to restore from. The recovery points from before the loss are gone unless you also
  copy the replica back.
- **The databases are lost too.** Continue below. What was written after the last replication (daily, 02:30) is gone.

Needed from outside the cluster: a key that may read and list the replica bucket, and the replica's `ENCRYPTION_KEY`. The
replicator's own destination key will do if you still have it.

1. SeaweedFS works again, and the bucket exists. `database-backup-credentials` makes it at start:
   `kubectl -n database rollout restart deploy/database-backup-credentials`.
2. Make two Secrets in `paas-storage`: `replica-reader` (`ACCESS_KEY_ID`, `ACCESS_SECRET_KEY`, `ENCRYPTION_KEY`) and
   `backup-restore-target` (`ACCESS_KEY_ID`, `ACCESS_SECRET_KEY`) with SeaweedFS's admin key, `S3_ACCESS_KEY` and
   `S3_SECRET_KEY` in `$MINERVA_MC_STATE/bootstrap/seaweedfs.env`. The replicator's source key cannot write.
3. Copy the replica back. It overwrites what is there, because an object whose data is lost can still have its entry.
   `restore.paths` takes a bucket or `<bucket>/<project_id>`:

   ```sh
   helm template backup-replicator deploy/helm/backup-replicator -n paas-storage -f <backup-replicator.yaml> \
     --set restore.enabled=true --set restore.writeCredentialsSecret=backup-restore-target \
     --set restore.readCredentialsSecret=replica-reader --set 'restore.paths={sys-database-backups}' \
     --show-only templates/restore-job.yaml | kubectl apply -f -
   kubectl -n paas-storage wait job/backup-replicator-restore --for=condition=complete --timeout=2h
   ```

   `clusterName` in the values must be the one the replica was written with. Then delete the Job and both Secrets.
4. Restore each lost Database as a new one: `minerva databases restore <old> --name <new> --plan ... --storage-gb ...`.
   One that was deleted (within 7 days) is given by its id (`db-...`), not its name.
   The old one shows `ClusterUnrecoverable`; it is not recreated empty and writes nothing into its backups. Point the
   Applications at the new Database, then delete the old one.
5. If a restore does not finish, the newest base backup may have been replicated without the WAL that ends it. Restore to
   a `--target-time` before that base backup.

Drill result: a Database with a row written before the base backup, one after it, and one after the replication. The
backups under its Project's prefix, its Pod and its volume were deleted. After the copy the new Database was up in about
50 seconds with the first two rows, and without the third. After emptying the backups of a
running Database, a new base backup and new WAL appeared in the bucket; restoring from them was not tried. Found and fixed: the replicator failed with a key limited to its bucket (rclone asked to
create the bucket), and a Database whose volumes were gone stayed `Updating` for ever.

In this drill the Database resource with the same `restoreFrom` was created directly, because the CLI's login had
expired. `minerva databases restore` was checked separately on Kind the same day, from backups that were still in
SeaweedFS: from a running Database, from a deleted one, to the latest point and to a `--target-time`. The version (18)
and `vector` came along without being asked for.

Not drilled: `minerva databases restore` after the copy, a restore after only SeaweedFS was lost, the whole bucket
missing (step 1), a deleted Database's restore after the loss, a real amount of data, and step 5.

### SeaweedFS: after a server lost its power (found on real machines 2026-12-26)

**Do this after every unclean stop of a server, and before any other server is wiped or replaced.** The volume server of
the stopped machine can come back with a damaged copy of a volume. It then serves that copy read-only.
`SeaweedFSVolumeCopyDamaged` fires after 15 minutes when SeaweedFS noticed the damage itself, that is, when the data file
is shorter than its index says. A copy that lacks objects in any other way raises nothing, so run the check below even if
no alert fired. `SeaweedFSVolumesUnderReplicated` counts copies and says nothing about what is in them.
If the server with the good copy is lost next, `volume.fix.replication` copies the damaged one and reports two
replicas. That is how 7 acknowledged objects were lost for good in the window.

```sh
W() { kubectl -n paas-storage exec seaweedfs-filer-0 -- sh -c "echo '$1' | weed shell -master=seaweedfs-master-0.seaweedfs-master:9333 -filer=localhost:8888"; }
W "volume.list" | grep -E 'DataNode|ReadOnly:true'   # nothing read-only
W "fs.verify -v /buckets" | grep 'failed verify'      # nothing; it reads every object, from every copy
```

`failed verify` names the file, the `fileId` (the number before the comma is the volume) and the server that lacks it.

- **Missing on one server only**: that server's copy is the damaged one. Drop it and copy the good one. First make sure that
  no line names the *other* server for the same volume.

  ```sh
  W "lock; volume.delete -node=<damaged server>:8080 -volumeId=<id>; unlock"
  W "lock; volume.fix.replication -apply; unlock"
  ```

  The server names are those of `volume.list`. `volume.check.disk` does not help: it skips read-only volumes.
- **Missing on both**: the object is lost. Tell its owner, or restore it from the off-cluster replica if it was in a
  replicated bucket. Such a volume stays read-only, and new writes go to others. `SeaweedFSVolumeCopyDamaged` then never
  clears by itself: do not delete the volume (its other objects are still readable), record its id, and silence the alert
  for that server for a limited time. The silence also hides a new damaged copy there, so compare `volume.list` with the
  recorded ids after every unclean stop.

  ```sh
  kubectl -n monitoring exec deploy/alertmanager -- amtool silence add --alertmanager.url=http://localhost:9093 \
    --author="$USER" --duration=720h --comment="volume <id>: both copies damaged, losses recorded" \
    alertname=SeaweedFSVolumeCopyDamaged pod=<seaweedfs-volume-N>
  ```
- **Read-only in `volume.list`, but `fs.verify` names nothing for it**: look at its `Collection`. `fs.verify /buckets` does
  not read `_meta`, the filer's own change log, which holds no user data and is not covered by `syncWrites`. The same
  repair applies when the other server's copy is not read-only: drop the read-only copy and run `volume.fix.replication`.

Listing a bucket proves nothing: the names are in the filer's Postgres and are there whether or not the data is.

The chart now makes SeaweedFS sync every copy of a write under `/buckets/` before it answers (`syncWrites`). Check the rule
with `W "fs.configure"`: `"locationPrefix": "/buckets/"` with `"fsync": true`. Measured by
powering a server off during writes: without it 3,613 of 8,789 acknowledged objects lost one of their two copies (those of
the last 22 s), with it none of 8,205; the median write took 13 ms instead of 11.

### SeaweedFS: losing a volume server (TST-04, drilled on Kind 2026-11-20)

Applies to the replicated layout (`deploy/examples/platform/seaweedfs.yaml`: `defaultReplication: "001"`, 3 volume
servers). With the chart default (`000`, one volume server) a lost volume server is lost data; restore from the
off-cluster replica (`backup-replicator`) instead.

**First decide whether the disks are gone.** If a volume server is only down (node outage, Pod pending) and its PVC still
holds the data, do not delete the PVC: bring the server back. Delete a PVC only once its disk is known to be lost.

**One volume server:**

0. If any server had lost its power earlier, do "after a server lost its power" above first. Step 3 copies whatever the
   survivor has, a damaged copy included.
1. Reads keep working while one volume server is gone: the filer reads the other replica. Drill result: after deleting
   `seaweedfs-volume-0` and its PVC, all 40 objects read back with the same md5. New writes go to volume servers that are up.
2. Let the StatefulSet recreate the Pod with an empty disk. **SeaweedFS does not re-replicate by itself**: the server
   rejoins with 0 volumes and every volume it held stays under-replicated.
3. Repair from a Pod that has `weed` (any filer Pod). The command is a dry run unless `-apply` is given, and it needs the lock:

   ```sh
   kubectl -n paas-storage exec seaweedfs-filer-0 -- sh -c \
     'echo "lock; volume.fix.replication -apply; unlock" | weed shell -master=seaweedfs-master-0.seaweedfs-master:9333'
   ```

4. Check that every volume has two replicas with equal `FileCount` and `Size`
   (`curl http://<master>:9333/vol/status`) and re-read a sample of objects. Drill: 6 volumes of ~1 MB were copied in
   under a minute; the heartbeat takes another ~20 s to show them.

**Two volume servers at once** (drilled on Kind 2026-12-24). `001` keeps two copies, so every volume whose two copies
were on the lost pair is gone for good. SeaweedFS cannot bring it back; only the off-cluster replica can, and only for
what was replicated.

While they are down (one of three left):

- Reads of objects with a copy on the survivor work. The others return HTTP 500 (drill: 33 of 60 read, 27 failed).
- Writes do not get an answer (drill: none within 30 s). A write that timed out can still appear later (2 of 3 did), so
  check before writing it again.
- If the PVCs are intact, bringing the servers back restores everything (drill: 60 of 60, same md5). Stop here.

If the disks are lost:

1. Identify which two servers lost their disks, and delete **only their** PVCs and Pods. Check the numbers twice: deleting
   the survivor's PVC destroys the only remaining data.

   ```sh
   # example: servers 0 and 1 are lost, 2 survives
   kubectl -n paas-storage delete pvc data-seaweedfs-volume-0 data-seaweedfs-volume-1 --wait=false
   kubectl -n paas-storage delete pod seaweedfs-volume-0 seaweedfs-volume-1
   ```

   The StatefulSet recreates them with empty disks, and writes work again once they have joined. The drill lost the two
   highest ordinals and scaled to 1 and back to 3; scaling down is safe only in that case. The two commands above were not
   drilled in this form; if a recreated Pod stays Pending on its missing PVC, delete that Pod again.
2. Repair replication with `volume.fix.replication -apply` (step 3 of "One volume server"). In the drill all 82 volumes
   then had two identical copies; the lost ones stay lost.
3. List the lost files. **Run this only after all volume servers have joined and step 2 is done**: a server that is
   merely stopped also makes files fail (drill: 29 errors), and step 5 would then delete entries that could have been
   recovered. Keep this output: it is the input for steps 4 and 5.

   ```sh
   kubectl -n paas-storage exec seaweedfs-filer-0 -- sh -c \
     'echo "fs.verify -v -concurrency 1 /buckets" | weed shell -master=seaweedfs-master-0.seaweedfs-master:9333 -filer=localhost:8888' \
     > fs-verify.txt 2>&1
   sed -n 's/^file:\(.*\) failed verify fileId .*/\1/p' fs-verify.txt | sort -u > lost-files.txt
   tail -1 fs-verify.txt   # "verified N files, error M files"
   ```

   The drill's list was exactly the 27 objects whose copies were on the lost pair. `volume.fsck
   -findMissingChunksInFiler -v` printed no paths in the same state, and `fs.verify -pruneEntries` removed nothing
   (`pruned 0`) when the whole volume was gone, so neither replaces this.
4. Restore what has a replica: the buckets in `backup-replicator`'s `source.buckets` (`sys-database-backups` in the
   example values) and, with `auditArchives.enabled`, the audit archives. See "Tenant databases: restoring
   from the off-cluster replica" above. **Everything else in SeaweedFS (tenant buckets,
   registry blobs, Build logs) has no replica unless you listed its bucket: it is lost.** Tell the owners which objects,
   from `lost-files.txt`. Writing an object again at the same path repairs its entry. Verify database backups after
   the copy (take a new base backup): a gap in the WAL breaks point-in-time restore past it.
5. Remove the entries that cannot be restored, so that listings stop showing objects that fail to read:
   `DELETE http://localhost:8888/buckets/<bucket>/<key>` on the filer (URL-encode the key). Then rerun step 3 and expect
   `error 0 files`.

To be safe, restart the filer before checking reads by hand, so that nothing is served from its chunk cache.

Not drilled: copying back from the off-cluster replica after this very loss (it was after deleting the backups), versioned buckets (`.versions` entries), the
external filer metadata store (the drill used leveldb), NetworkPolicy enforcement (off in the drill; the chart allows all
traffic within the SeaweedFS namespace), and losing the filer (in the production layout its metadata is
in the external Postgres, so restore that Postgres first).

### Dedicated Storage cluster (SeaweedFS apart from the Platform)

Layout and files: `deploy/cluster/storage-cluster/` ([design](../../design/storage-cluster-separation-design.md)). Only SeaweedFS, Traefik, a Prometheus + Alertmanager and cert-manager run there.

**What stops when it is down.** Everything that uses S3: Storage buckets, database WAL archive and backups, Build logs, registry blobs. The control plane (IAM, Project, Organization, Application CRUD) keeps working. Buckets show `Ready=False` with a reason and return to `Ready=True` on their own once S3 answers again. *Not yet drilled on Kind with the full stack; the behaviour follows the design (4.6).*

**Filer metadata backup (D3: VolumeSnapshot).** The filer's PVC `data-seaweedfs-filer-0` is the only copy of bucket and object metadata. Set `filer.snapshot.enabled=true` (with an image that has `sh`, `kubectl`, `awk`) on the Storage cluster's `seaweedfs` release; it needs the snapshot CRDs, the snapshot controller and a CSI driver with a `VolumeSnapshotClass`. Check that the snapshots are `READYTOUSE`: `kubectl -n storage get volumesnapshot`. A CronJob that fails shows as `kubectl -n storage get cronjob seaweedfs-filer-snapshot`. The CronJob, its RBAC, the retention (`keep`), a real snapshot (CSI hostpath driver) and the restore below were checked on Kind (2026-12-05): after the restore the buckets, both versions of a versioned object, the versioning setting and the contents were back as of the snapshot, and what was written afterwards was gone. Drill it once more on the production CSI driver before relying on it:

1. `kubectl -n storage scale statefulset seaweedfs-filer --replicas=0`
2. `kubectl -n storage delete pvc data-seaweedfs-filer-0`
3. Create a PVC of the same name, size and class with `dataSource: {apiGroup: snapshot.storage.k8s.io, kind: VolumeSnapshot, name: <snapshot>}`.
4. `kubectl -n storage scale statefulset seaweedfs-filer --replicas=1`, then list buckets and read an object, and check the versioning setting of a versioned bucket.

The snapshot is crash-consistent (leveldb replays its log). Objects written after the snapshot exist on the volume servers but are not in the restored metadata.

**Monitoring (D4: federation).** The Storage cluster's Prometheus (`prometheus-values.yaml`, `clusterID: storage`) evaluates `seaweedfs-disk-alerts.yml` and sends alerts through its own Alertmanager to the same webhook as the Platform (create the same webhook Secret in `storage`), labelled `minerva_cluster=storage`. The Platform adds a `federations` entry (job, target, match) to see the series; its `/federate` must be reachable from the Platform only. A silent Storage cluster is caught by the Watchdog heartbeat no longer arriving (see Alerting). *Checked on Kind with a webhook sink standing in for the channel: the Watchdog heartbeat and an injected `SeaweedFSVolumeDiskCritical` (labelled `minerva_cluster=storage`) both arrived. Delivery to a real Discord/Slack channel, and an alert fired by a really full disk, were not drilled.* The chart's ClusterRole is named `prometheus`, so it cannot share a cluster with another Prometheus release.

**TLS certificate.** The S3 host's `Certificate` (`storage-s3` in `traefik`) is renewed by cert-manager. If it is not `Ready`, clients fail the TLS handshake and every S3 caller errors: `kubectl -n traefik describe certificate storage-s3`.

**Disk full / grow.** Same as "SeaweedFS: losing a volume server" for the alerts (`SeaweedFSVolumeDiskNearFull`, `SeaweedFSVolumesReadOnly`; `SeaweedFSVolumeCopyDamaged` is not a full disk). Grow `volume.storage.size` (and `filer.storage.size`) and expand the PVCs; the class must allow expansion.

**WAL archive backlog while the Storage cluster is down.** CNPG keeps unarchived WAL on the database PVC, so the tolerable outage is the PVC's free space divided by the WAL rate.

Measured on Kind (2026-12-05, the Platform Postgres with SeaweedFS scaled to 0, which fails the archive the same way a stopped Storage cluster does):

- Segments are 16 MB, and each unarchived one stays on the PVC (`pg_stat_archiver.failed_count` rises, `archive_status/*.ready` files count the backlog). A write load that generated 279 MB of WAL left 17 more `.ready` segments (about 272 MB), so the backlog is the WAL volume written during the outage.
- With no traffic the database still switches a segment on `archive_timeout` (5 min) when anything was written, so an idle one grew by about 1 segment per 5-10 minutes (roughly 100-200 MB an hour).
- Tolerable outage ≈ the PVC's free space ÷ (WAL rate + idle floor). A 5 Gi volume with 1 Gi of data and a light load lasts about a day; a busy database much less. Check the real rate with `pg_wal_lsn_diff` over an hour before relying on this.
- After SeaweedFS came back, the backlog drained on its own in about a minute (`.ready` count 19 → 0) with no operator action.
- Not measured: a full PVC. Kind's local-path volumes do not enforce the 5 Gi size, so where Postgres stops writing was not observed; treat the estimate as the budget, not the cliff.

### When a workload cluster fails

Stop new placement first: `minerva-operator clusters set-state <id> DRAINING` (see "Cluster states"). Existing
Projects on it keep their records; then restore its etcd (above) or rebuild the cluster and let the Orchestrator
re-reconcile from the restored CRDs.
