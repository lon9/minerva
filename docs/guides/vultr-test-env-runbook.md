# Vultr multi-cluster test environment: runbook

Single-node k3s VMs, all amd64 (Platform, Storage, NATS, `w1`, and `w2` or the bare node only for
their part of the window) that are created for one test and destroyed the same day. **They bill
while they exist, also while stopped.** The commands, their order and what each step needs are in
[`deploy/infra/vultr/README.md`](../../deploy/infra/vultr/README.md); the window's script, its
cost limits and the pass criteria are in the
[checklist](../todo/vultr-multicluster-test-env-implementation-todo.md). This page is the checklist
around them and the traps met on the first full run on OCI (2026-11-28, about 3.5 hours,
51 resources; the OCI account has since been suspended). On Vultr only the small check window
(Phase 1c, 2026-12-11) has run; the full layout has not.

## Stand up

1. Do everything that costs nothing first (README, "Credentials" and "Rehearsing the wiring without
   a cloud"): images on `ghcr.io` (amd64), `terraform.tfvars`, tokens, the login client
   and, if the GitHub checks are wanted, the GitHub App.
2. Decide when to destroy, and the window's maximum hours and cost, before applying; write the apply
   time down. Destroy each node as soon as the steps that need it are done.
   Start a new window from an empty `~/.local/state/minerva/vultr-mc/work`: it holds the last
   window's addresses, CAs and `clusters join` files.
3. `make cloud-test-plan`, then `make cloud-test-up` (billing starts).
4. Right after the apply, in the Vultr console, add the Platform's reserved address and `w1`'s address
   to the access list of the **sub-user** API key (the CCM and CAPVULTR call the API from those
   nodes; see [autoscaling](../../deploy/infra/vultr/autoscaling/README.md)). Both addresses exist
   only after the apply.
5. Follow the README's "Order of a full run".
6. Start ACME on staging; switch to production once the Platform is stable.

## Adding a cluster with `clusters join`

`$STATE/work` is the values directory `clusters join` takes (`valuesDir` in the cluster config
file): `base/`, `shared/` and each cluster's `generated/`, `values/` and `bootstrap/`.

- Name the Storage and NATS clusters `storage` and `nats` in `terraform.tfvars`, and give their
  addresses as `platform.storage` / `platform.nats` in every cluster config file
  ([runbook](runbook/workload-clusters.md), "Dedicated Storage and Tenant NATS clusters").
- `wire.sh` writes no `connection.yaml`: run `minerva-operator clusters record-connection` for
  each workload cluster it wired, before the first join.
- A join needs every connected cluster alive, and `clusters remove` refuses a cluster that took a
  Project. Join and remove the `bare` node **before** adding `w2`.
- **Do not destroy a registered cluster that has taken a Project** (`w2` after the playground run)
  before the final destroy. It cannot be removed from the registry, and `verify` of every other
  cluster then fails `identity.audience` for the rest of the window.
- While a join's cluster tofu does not know is connected, `wire.sh values` leaves the generated
  layers alone, so `wire.sh` cannot add a cluster to the Platform. Remove it, or run the join again
  to render them.

## Off-cluster replica and audit archive (OPS-03, optional)

With a destination outside the clusters (for example MinIO on the extra `bare` node, or a paid S3),
`wire.sh` turns the tenant audit archive on and installs `backup-replicator`
(`deploy/infra/vultr/wire/offcluster.sh`). Without it neither exists.

1. Make the bucket, with object lock and a lifecycle there, and a key that may read, list and write but not delete.
   Put it in `~/.config/minerva/backup-destination.env` (mode 0600) as `ACCESS_KEY_ID=` and
   `ACCESS_SECRET_KEY=` lines.
2. Export `MINERVA_BACKUP_ENDPOINT` and `MINERVA_BACKUP_BUCKET` **before** `wire.sh prereqs` of the cluster
   that runs SeaweedFS (the Storage cluster, or the Platform without one): it makes the read-only key
   the replicator reads with. On an installation that already ran it, run it again.
3. Run `wire.sh bootstrap` with the same variables. It registers the replicator's ServiceAccount, turns
   the archive on in `audit-admin` and installs the replicator in `paas-storage` on the Platform.
4. Copy `$STATE/bootstrap/backup-encryption.key` and `audit-archive-signing.pem` off this machine. The
   replica cannot be read without the former.
5. Check: `kubectl -n paas-storage create job --from=cronjob/backup-replicator replicate-1` and read its
   log. A Project is archived only after its retention policy turns the archive on.

The co-located layout (no Storage cluster) has not been checked: there `audit-admin`'s archive Job
reaches S3 through the cell's public endpoint.

## Check

1. First boot: the README's "Check at the first boot".
2. One tenant flow that touches every service: `applications/playground` and `functions/playground` in
   `minerva-samples`. `GET /status` and one order whose events include the worker and the Function.
3. Tenant isolation on both workload clusters (README, "Tenant isolation check").
4. Last: the Platform outage (README, "Platform isolation (TST-03)").

## When your public address changes

The workstation's address is admitted in three places. In this order, because `tofu apply` itself
calls the Vultr API from the new address:

1. In the Vultr console, add the address to the access list of **both** API keys (yours and the
   sub-user's).
2. Change `admin_cidrs` in `terraform.tfvars`, then `make cloud-test-up`. Read the plan: only
   firewall rules change; stop if an instance or the reserved address is replaced.
3. Set `MINERVA_MC_ADMIN_CIDRS` to the same ranges, then update the NATS cluster's NetworkPolicy
   (separated layout; `MINERVA_IMAGE_REGISTRY` set as for every `wire.sh` run):

   ```sh
   W=deploy/infra/vultr/wire/wire.sh
   $W values
   eval "$($W env nats)"
   helmfile -f deploy/helmfile/nats-cluster.yaml.gotmpl sync
   ```

## Measurements and e2e against the window

From the repository root. `S` is the state directory. A test that cannot reach what it needs
**skips and still reports `ok`**, so run with `-v` and read the result of each test.

```sh
S=~/.local/state/minerva/vultr-mc
```

**TST-05 (1), Application RPC latency by Kubernetes client QPS** (against `w1`). The service runs in
the test process on the workstation, so latency includes the round trip to the region: record where
it ran from. To measure from the Platform's side instead, build with `go test -c ./e2e/devcluster/`
and run the binary on the Platform node with `w1`'s kubeconfig (`-test.run`, `-test.v`).

```sh
MINERVA_DEV_CLUSTER_KUBECONFIG=$S/kubeconfig-w1 MINERVA_KUBE_LIMIT_BENCH=5:5,5:20,20:20,50:50 \
  flock tmp/air-build.lock go test ./e2e/devcluster/ -run TestKubeClientLimit -v -timeout 40m
```

**Pub/Sub against the real NATS** (needs `admin_cidrs` in `MINERVA_MC_ADMIN_CIDRS`, see above). The
tests use the `minerva` CLI (not `minerva-operator`), as a user who belongs to an Organization:

```sh
minerva config profiles create vultr --url https://console.<domain>
minerva auth login --profile vultr
export MINERVA_DEV_CLUSTER_KUBECONFIG=$S/kubeconfig-platform MINERVA_DEV_STACK_PROFILE=vultr \
  MINERVA_DEV_TENANT_NATS_URL=tls://nats.<domain>:4222
flock tmp/air-build.lock go test ./e2e/devcluster/ -run 'TestPubSubOnKindStack_(Publish|Credentials)' -v -timeout 30m
```

The SNI passthrough test skips: it is for the co-located layout.

At the destructive step only, the two outage tests (they scale `nats-tenant` and `pubsub-admin` to 0
and back to 1). Set all four variables again: without them the tests fall back to the Kind stack's
kubeconfig and profile, and mix the two environments.

```sh
S=~/.local/state/minerva/vultr-mc
MINERVA_DEV_CLUSTER_KUBECONFIG=$S/kubeconfig-platform MINERVA_DEV_STACK_PROFILE=vultr \
  MINERVA_DEV_TENANT_NATS_URL=tls://nats.<domain>:4222 \
  MINERVA_DEV_NATS_CLUSTER_KUBECONFIG=$S/kubeconfig-nats \
  flock tmp/air-build.lock go test ./e2e/devcluster/ -run 'TestPubSubOnKindStack_Stopping' -v -timeout 40m
```

**Storage** has no e2e that drives the installed stack: the `e2e/devcluster` tests that touch it use
in-cluster stand-ins on one cluster. Check it by hand against the checklist's criteria.

## When something breaks

| Symptom | Cause and action |
|---|---|
| Caddy still serves staging certificates after changing `acme_ca` | A reload keeps the loaded certificates. Restart Caddy |
| `nats.<domain>:4222` serves the old certificate after it was renewed | The tenant NATS did not re-read it. The `nats-tenant` chart now runs a reloader beside it (fixed on 2026-11-28; set `reloader.image`). Until it is redeployed, restart the NATS Pods |
| `wire.sh pre-helm` says `cloud-init failed` and the node's log shows `Could not get lock /var/lib/apt/lists/lock` | Another apt was running at first boot (presumably the image's own). cloud-init now retries `apt-get update` (fixed on 2026-11-28; the retry has not met the race on a real node yet). A running node does not pick up the change: replace it (`tofu apply -replace=...`) |
| After switching ACME from staging to production, a name still serves a staging certificate (CLI: `x509: certificate signed by unknown authority`) | An issued certificate is not reissued when its issuer's server changes. On 2026-11-28 this held for the tenant NATS certificate (Platform) and `traefik/apps-wildcard` (each workload cluster). Renew them: `cmctl renew`, or add an `Issuing` condition to the Certificate's status |
| `audit list` shows nothing `iam-admin` recorded before the first `bootstrap`, and `AuditEventsNotDraining` may fire and then resolve | Accepted behavior (user's decision, 2026-11-28). From the configuration, `iam-admin` has only a placeholder Hydra client until `bootstrap`, so it cannot get an ingest token, and its in-memory queue is likely lost when `bootstrap` replaces the Pod (inferred, not confirmed in logs). The alert may linger while the old Pod's series is in its window. This covers the first build only |
| `wire.sh prereqs`, run again, may switch DNS-01 back to staging | It follows `MINERVA_ACME_SERVER`. Set it to the issuer in use before running it |
| A PubSub client times out on `tls://nats.<domain>:4222` | The client must start with TLS (`nats.TLSHandshakeFirst()`, ADR-0046) |
| A second build in one Environment stays `Pending` | Expected: each Build Pod takes 10Gi of the tenant quota's 20Gi `requests.ephemeral-storage`, which the Environment's workloads share, so the second build starts when room is free. Before the 2026-11-28 fix it never resumed (`build-controller` could not update the git credential Secret) |
| A Release is refused with `NonRootRequired` | The image runs as root. Use a non-root image |
| A Function from an existing image is refused | The image must be in the platform registry. Push it with the CLI's access token as the password |
| A git build with an SSH key fails with `No user exists for uid 1000` | Fixed on 2026-11-28 (the clone container gets an `/etc/passwd` naming its uid): redeploy `build-controller` |
| The GitHub App cannot be linked to a second Project | One installation links to one Project (ADR-0121). Moving it needs uninstall and install again; the link URL expires after 10 minutes |
| `IamServerErrors` fires and `notification-worker` keeps retrying | A source names a permission no catalog has. Fixed on 2026-11-28 for a workload cluster's `build-controller` (`build-<cluster>.notifications.receive`): redeploy `notification-worker` and `iam-authz` |
| `domains add --function <name>` says `function_id is malformed` | Fixed on 2026-11-28: rebuild the CLI, or pass the Function ID |
| Load tests get `429` | The apps entrypoint limits each source IP (100/s, burst 200) |
| Calls turn to `401` during a long measurement | The access token lives 10 minutes (ADR-0139) |
| `isolate_platform` is applied but traffic continues | Established connections survive a rule removal, and the firewall group does not filter VPC traffic (Phase 1c). Stop the instance (README) |
| `wire.sh bootstrap` ends with `timed out waiting for the condition` at `zot` | `zot` waits for S3 credentials. Check `storage-admin`'s log: if it cannot reach or verify `https://s3.<domain>` (certificate, DNS, firewall), fix that and run `bootstrap` again |
| `apply` says `plan is not available in the selected region` for one node while another of the same plan was created | Probably a short stock-out (Phase 1c). Apply again |
| `destroy` fails once while deleting the reserved IP | It was detached before the instance was gone. Run destroy again |
| A guest `shutdown` leaves `power_status: running` in the API | Check that SSH no longer answers instead |

The full list of problems found, with evidence, is in the
OCI checklist ([multicluster-cloud-test-env-implementation-todo.md](../todo/multicluster-cloud-test-env-implementation-todo.md)), "Phase 5 の記録".

## Destroy

1. `deploy/infra/vultr/wire/wire.sh evidence` (the [environment's README](../../deploy/infra/vultr/README.md#order-of-a-full-run)
   says what it saves; also before destroying part of the window). Delete DNS records you added by hand.
2. `make cloud-test-down` (`tofu` asks before destroying). Non-interactively:
   `tofu plan -destroy -out=<file>`, read it, `tofu apply <file>`.
3. **Check that nothing is left; do not rely on the empty state.**
   - `tofu state list` prints no managed resource.
   - With the Vultr API (`VULTR_API_KEY`): `GET /v2/instances`, `/v2/reserved-ips`, `/v2/vpcs`,
     `/v2/firewalls` and `/v2/blocks` each list nothing. An empty output can also be a failed
     command, so check the exit status. Do the same after destroying part of the window (w2, the
     bare node).
   - The DNS zone has no record under the test domain. A record left pointing at an address Vultr
     hands to someone else is a subdomain takeover.
4. After the last run of the campaign, revoke the Cloudflare and `ghcr.io` tokens and delete the test
   GitHub App and its key files (checklist, Phase 6).
