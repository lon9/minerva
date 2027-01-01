# Runbook: Application execution platform: orchestrator, build, release, etcd, noisy-neighbor limits

Part of the [Runbook](../RUNBOOK.md); the index there maps section names to files.

## Application execution platform (orchestrator / build / release)

Design: [application-execution-design.md](../../design/application-execution-design.md); progress:
[application-execution-implementation-todo.md](../../todo/application-execution-implementation-todo.md).
The local cluster is `make dev-cluster-up` (kind + Cilium + gVisor + the production admission policies + CRDs +
Flagger + Traefik + Prometheus + an in-cluster registry; ADR-0089). It uses its own kubeconfig under
`${XDG_STATE_HOME:-~/.local/state}/minerva/dev-cluster/` and never touches your default context.
`make dev-cluster-down` deletes it.

`make dev-cluster-up FEATURES=workloadobs` installs VictoriaLogs and the Fluent Bit log-collector into the
`monitoring` namespace (versions pinned in `deploy/dev/cluster/versions.env`), which is where `workloadobs-admin` looks by
default (`goreman start $(DEV_PROCS) workloadobs-admin`). It is safe to rerun.

`make dev-cluster-up FEATURES=routing` makes the cluster able to issue custom-domain certificates
without the internet (ADR-0105): Pebble (a test ACME CA) in the `pebble` namespace, a CoreDNS rewrite that sends every
`*.custom-e2e.test` name to the tenant Traefik, and the `custom-domains-acme-http01` ClusterIssuer pointed at Pebble. It
is what `go test ./e2e/devcluster/ -run CustomDomain` needs (the tests skip without it). `dev-cluster-up` itself carries
the rest of the HTTP-01 path (cert-manager's `--acme-http01-solver-runtime-class-name=gvisor`, Traefik's `acme-solver`
provider, the CustomDomain CRD). When a certificate never issues, read the `Challenge` in the Environment namespace:
its `status.reason` names the cause (for example the gVisor admission policy rejecting the solver Pod).

### Orchestrator (`cmd/orchestrator`)

- Local dev: `make dev FEATURES=application` starts `make dev` plus orchestrator, application-admin, application-webhook, build-admin, build-controller, release-admin, config-admin and, as its dependency, registry-admin and `zot-forward`; storage-admin, storage-controller and the SeaweedFS S3 port-forward (`localhost:8333`) come with `FEATURES=storage`. `make dev-cluster-up` installs SeaweedFS (`deploy/dev/cluster/storage.sh`, keys kept in the state dir) and writes the `STORAGE_*` settings to `.env`. Start one alone with `goreman start $(DEV_PROCS) orchestrator`. Set `KUBECONFIG` in `.env` to the
  `make dev-cluster-up` kubeconfig and uncomment the `PLATFORM_*` block in `.env.example` (kind values).
  `make dev-bootstrap` then registers the opt-in admin services (application/build/release/config/workloadobs) that are
  running and writes their Hydra credentials; start them first, then rerun it.

- RBAC: `deploy/helm/workload-rbac` component `orchestrator` (cluster-scoped; no Secret/ConfigMap access; Pods are list/watch only).
- Workload clusters: install `deploy/helm/orchestrator` once per cluster (ADR-0097), with that cluster's own
  `config.appsBaseDomain` (`<cluster>.apps.<domain>`). Required values have no defaults; `helm template` fails naming the
  missing one. Its RBAC is the `orchestrator` component of `deploy/helm/workload-rbac` (install that chart in the same cluster).
- It validates its configuration at startup and refuses to start without `PLATFORM_TRAEFIK_NAMESPACE`,
  `PLATFORM_EGRESS_DENY_CIDRS` and the Storage Service coordinates (`PLATFORM_STORAGE_NAMESPACE`/`_PORT`/
  `_POD_LABELS`). Where a node or the platform has a **public** address, neither these nor the built-in
  private ranges cover it, and the startup check of the apiserver address does not see it (in a
  cluster it is the Service IP). Set `PLATFORM_EGRESS_PORT_LIMITS` (chart value
  `config.egressPortLimits`, JSON `[{"cidr":"203.0.113.10/32","ports":[80,443]}]`) so that tenants reach
  only the listed TCP ports there (ADR-0081, SEC-018); `deploy/infra/vultr/wire/wire.sh values` does.
  On Cilium these limits never open an address that sits on a node of the tenant's own cluster: see
  "Tenants calling their own cluster's public URLs" below.
  Other settings: `PLATFORM_APPS_BASE_DOMAIN`, `PLATFORM_GATEWAY_PORT`,
  `PLATFORM_GATEWAY_URL` (the gateway origin; injected into every Application and Function as `MINERVA_API_URL`, together with `MINERVA_PROJECT_ID`/`MINERVA_ENVIRONMENT_ID` from the workload's labels — the `MINERVA_` prefix is rejected in `container.env` and config keys),
  `PLATFORM_POD_SECURITY_VERSION`, `PLATFORM_WORKLOAD_IDENTITY_AUDIENCE` (must be Hydra's token URL, `<IAM_ADMIN_HYDRA_PUBLIC_URL>/oauth2/token`: Hydra's jwt-bearer grant requires the assertion's `aud` to be that URL, and IAM derives its expected audience from it).
- `PLATFORM_ENV_SECRET_READERS` (required; chart value `config.secretReaders`) names, as JSON, the RBAC subject of
  `build-controller`, `config-admin`, `database-admin` and `kv-admin` in that cluster. The Orchestrator binds
  `env-secret-reader-<service>` to each in every `env-` Namespace; their ClusterRoles carry no Secret read, so a
  controller cannot read `kube-system` or `paas-system` Secrets (IMP-14). It must agree with `workload-rbac`'s
  `platformIdentity`: a ServiceAccount in `serviceAccount` mode, a `User` named `<userPrefix>system:serviceaccount:<ns>:<sa>`
  for the Platform's admin services in `oidcUser` mode (the build-controller stays a ServiceAccount).
- `PLATFORM_REGISTRY_NAMESPACE`/`_POD_LABELS`/`_PORT` (all three or none, optional) add an `allow-egress-registry`
  NetworkPolicy to every Environment namespace. Set them when the registry runs inside the cluster (the dev cluster's
  zot: `registry`, `app.kubernetes.io/name=zot`, `5000`): `allow-egress-internet` excludes the Pod/Service ranges, so
  without it the Build Pod's `push` step times out dialing the registry's ClusterIP. Leave them unset when the registry
  is reached over the internet.
- `PLATFORM_FLAGGER_ENABLED` defaults to false. Without Flagger, a Release with a `Canary` strategy is marked
  `Failed` with reason `CanaryUnavailable`; the orchestrator itself still runs. `RollingUpdate` Releases are
  unaffected.
- Install the CRDs **before** the controllers: `helm upgrade --install paas-crds deploy/helm/paas-crds` in every
  cluster that runs a controller or serves these resources (the Platform cluster and each workload cluster).
  The CRDs are in the chart's `templates/` so `helm upgrade` applies schema changes, and carry
  `helm.sh/resource-policy: keep` so `helm uninstall` never deletes a CRD (which would delete every tenant
  object). After changing CRD types run `make generate-crds`; it regenerates `config/crd/bases` and syncs the
  chart (`make sync-crd-chart`), and the chart test fails on any drift. Keep exactly one `storage: true`
  version per CRD (also enforced by the chart test); when adding a version, ship it served, switch storage in a
  later release, and only drop the old version after rewriting stored objects.
- An Application cannot be created until its Environment's Namespace exists: `CreateApplication` returns
  `UNAVAILABLE` (the CLI/SDK/Console retry) and the `Environment` CRD's `NamespaceReady` condition carries the
  reason. Check it first with `kubectl get environment env-<environment_id> -o yaml`.
- A Release whose image runs as root shows the `NonRootRequired` condition; a canary that cannot add Pods
  within the Environment Quota shows `QuotaExceeded`.

### Application webhook (`cmd/application-webhook`)

- Platform cluster: install `deploy/helm/application-webhook` once (ADR-0097). For several workload clusters set
  `kubeClusters.secretName` (one `<cluster-id>.kubeconfig` key per cluster; the Secret is read again while the service runs) and, to give a cluster a projected token without a rollout, `kubeClusters.tokenClusterIDs`; the kubeconfigs must use `tokenFile`, not embedded credentials.
  The service charts carry no RBAC: install `deploy/helm/workload-rbac` (component `webhook`) in each workload cluster.

### Private repositories: Git credentials and the GitHub App (ADR-0121)

Tenants clone private repositories with a Git credential (`minerva git-credentials create`, Web Console "Git Credentials"):
an HTTPS token or SSH deploy key stored in a Secret in the Environment's Namespace, or a `github-app` credential that
stores nothing and mints a one-repository, read-only token when a Build starts. The `github-app` type needs the
platform's GitHub App; without it the GitHub App RPCs answer `FAILED_PRECONDITION` and the other types still work.
Only github.com is supported.

**Registering the App (operator, once per deployment).** Create a GitHub App (Settings > Developer settings):

- Permissions: `Contents: Read-only` and `Metadata: Read-only`, nothing else. Subscribe to `push`, `installation` and
  `installation_repositories`.
- Webhook URL `https://<platform>/webhooks/github-app` and a random webhook secret (the same for every installation).
- "Request user authorization (OAuth) during installation" ON, with Setup URL `https://<console>/github-app/callback`.
  The callback must carry `code`: the platform refuses to link an installation it cannot prove the installing user can
  access, so a callback without `code` links nothing.
- "Redirect on update" ON. GitHub only redirects to the Setup URL right after a fresh install. If the App is already
  installed on the account (for example the first callback failed), Connect GitHub opens
  `github.com/settings/installations/<id>` and never returns; with this option, saving that settings page redirects to the
  Setup URL with `installation_id` and `code`, so the link can still be completed. Uninstalling and installing again also works.
- Generate a private key (`.pem`) and note the App ID, slug, client ID and client secret.
- Create one Secret per component, never put the values in Helm values:
  - application-admin: `kubectl -n paas-system create secret generic github-app --from-literal=client-secret=... --from-file=private-key.pem=...`
    and set `githubApp.appID`, `slug`, `clientID`, `secretName` (and optionally `installationsNamespace`) in the chart.
  - application-webhook: a Secret with key `webhook-secret`; set `githubApp.secretName` (and `installationsNamespace`
    when it differs from the release Namespace).
  - build-controller: set `BUILD_CONTROLLER_APPLICATION_PLATFORM_ADDR` (the internal Traefik entryPoint, as iam-admin uses) with its
    existing `BUILD_CONTROLLER_HYDRA_*`. Without it a Build of a `github-app` credential fails with `GitHubInstallationUnavailable`.
- Apply the `GitHubInstallation` CRD (the `paas-crds` chart) in the Platform cluster. application-admin and application-webhook
  keep these links in the Namespace above (the `application` and `webhook` components of `deploy/helm/workload-rbac`; a
  Platform cluster that has neither turns on `components.githubInstallations`); they hold no secret.
- Startup fails if a secret reference does not resolve, so a bad key shows up on rollout, not on the first Build.

**How a Project connects.** `minerva github-app install-url --project <id>` (or Connect GitHub in the Console) returns the install
URL; GitHub redirects the browser to the Setup URL; the Console page (or `minerva github-app complete --callback-url ...`) links the
installation. One installation links to one Project: a second Project gets `ALREADY_EXISTS` and must use a separate installation
on GitHub. Then `minerva git-credentials create --type github-app --github-installation <id> --github-repository <id>`.
A `github-app` credential already names its repository, so the Git URL can be left out wherever the credential is used
(`builds trigger`, `functions deploy`, `applications update --git-branch ... --git-credential <id>`, and the Console forms).
The server fills in `https://github.com/<owner>/<name>.git` from the repository recorded when the credential was created; a
URL that is given is kept and must still match the credential's host. A repository renamed on GitHub afterwards keeps working
through GitHub's redirect, but the stored name stays the old one until the credential is recreated.

**GitHub App on the kind stack.** Off unless `$STATE_DIR/github-app.env` (mode 0600; `STATE_DIR` is
`~/.local/state/minerva/dev-cluster`) holds `GITHUB_APP_ID`, `GITHUB_APP_SLUG`, `GITHUB_APP_CLIENT_ID`, `GITHUB_APP_CLIENT_SECRET`
and `GITHUB_APP_PRIVATE_KEY_FILE`; `stack.sh up` then writes the Secret `application/application-admin-github-app` and an
application-admin overlay (the same App as the host-run `make dev` can be reused). Adding `GITHUB_APP_WEBHOOK_SECRET` also
writes `paas-system/application-webhook-github-app` and turns on `/webhooks/github-app`; leave it out where GitHub cannot
reach the stack. The OCI setup reads the same file from `wire.sh`'s state directory (`bootstrap/github-app.env`). build-controller's
`githubApp.applicationPlatformAddr` is set in its Kind values. Traps found on the stack:
- The App is usually already installed on the account, so `installations/new` shows no approval page. Turn on "Redirect on update"
  and save the installation settings page; GitHub redirects to the Setup URL with `code`. Paste that URL into
  `minerva github-app complete --project <id> --callback-url <url>` (the code is single use; a Setup URL on another port, such as
  Vite's 5173, works the same because only the query is read).
- `enable` of a service reaches the others asynchronously: an immediate `github-app install-url` can answer `FailedPrecondition`; retry after ~10 s.
- A git Build in an Environment needs `git-credentials create --type github-app` first; the Git URL is then optional.
- After the zot Service is recreated its ClusterIP changes and every node's containerd credentials go stale
  (Application Pods `ImagePullBackOff`, `401` on the anonymous token): rerun `make dev-stack-bootstrap`, then delete the Pod by name.
- Never wrap `make dev-stack-bootstrap` in `flock tmp/air-build.lock`: the script takes that lock itself for each `go run`, so the outer one deadlocks it.
- Applications are served on `<name>-<suffix>.apps.localtest.me` (see the IngressRoute), over HTTPS on the `apps` port (443), not on `web` (8000).

**Rotating the App private key.** GitHub lets several keys coexist: add the new key in the App settings, update the `github-app`
Secret's `private-key.pem`, restart application-admin, then delete the old key on GitHub. Rotating the webhook secret needs both
GitHub's setting and the application-webhook Secret changed together (deliveries fail with 401 in between).

**Triage.**
- Connect GitHub lands on `github.com/settings/installations/<id>` and does not come back: the App is already installed on
  that account but not linked (typically the first callback failed, e.g. application-admin logged
  `link github installation: namespaces "paas-system" not found`). Fix the cause, then either turn on "Redirect on update" and
  save the installation settings page, or uninstall the App on GitHub and press Connect GitHub again.
- A Build fails with `GitHubInstallationUnavailable`: the message names the cause (installation suspended or uninstalled, the
  repository removed from the installation, App not enabled for build-controller). Fix it on GitHub or re-link, then re-trigger.
- A Build stays Pending and application-admin logs `GitHub rejected the App credentials`: the private key or App ID is wrong.
- Pushes do not start Builds: check the App's "Recent Deliveries" on GitHub (401 = webhook secret mismatch), then that the
  Application's `autoBuild.url` is `https://github.com/<owner>/<repo>` for the credential's repository and its branch matches.
- `installation` events only mirror the state shown in the Console; access is always decided by GitHub when the token is minted,
  so a missed event never grants more than GitHub allows. A repository removed from an installation fails at minting.

### Build (`cmd/build-admin`, `cmd/build-controller`)

- Workload clusters: install `deploy/helm/build-controller` once per cluster (ADR-0097). Images and `config.registryHost` are
  required; `registryToken`, `tagCleanup` and `logArchive` are off unless set and reject partial settings at render time. Its RBAC is the
  `build` component of `deploy/helm/workload-rbac`.
- RBAC: `deploy/helm/workload-rbac` component `build`. Build Pods require the gVisor `RuntimeClass` with no fallback (ADR-0070);
  a cluster without it rejects them at admission (`templates/admission-require-gvisor-runtimeclass.yaml` of `deploy/helm/workload-rbac`).
- Concurrency and limits: `BUILD_CONTROLLER_CONCURRENCY_GLOBAL`/`_PER_ENV`, `BUILD_ADMIN_MAX_QUEUED_PER_ENV`,
  `BUILD_CONTROLLER_TIMEOUT_DEFAULT`/`_MAX` (default must not exceed max; checked at startup),
  `BUILD_CONTROLLER_POD_REQUESTS`/`_LIMITS`.
- Unreferenced completed Builds are deleted after `BUILD_CONTROLLER_UNREFERENCED_TTL` (the Release `buildRef` is
  re-checked right before deletion). Unset, it defaults to 7 days when tag cleanup is on
  (`BUILD_CONTROLLER_REGISTRY_ADMIN_ADDR` set) and to off otherwise, so an expired Build never leaks its pushed tag. Build logs live in the `sys-build-logs` system bucket.
- Registry push credentials are short-lived and only mounted in the push container (ADR-0069); the controller
  authenticates to the registry with `BUILD_CONTROLLER_REGISTRY_CLIENT_ID`/`_SECRET`.
- Notifications: with `BUILD_CONTROLLER_NOTIFICATION_WORKER_ADDR` set (chart: `notification.workerAddr`), a Build reaching
  `Succeeded` or `Failed` sends `build.succeeded` / `build.failed` (PROJECT scope; payload `build_id`, `environment_id`,
  `reason`, `message`, plus `image_ref` on success) once, after the terminal status is written. It reuses the
  `BUILD_CONTROLLER_HYDRA_*` client, which is the Build Service's trusted account, so `source_service` defaults to `build`
  (`BUILD_CONTROLLER_NOTIFICATION_SOURCE_SERVICE`); a mismatch is dropped by the worker, not retried. Unset sends nothing.
  Delivery is best-effort: an event queued while the worker is down can be lost on controller restart.

### etcd capacity (CRDs are the database, ADR-0082)

- Measured on the dev cluster (`MINERVA_ETCD_CAPACITY_APPS=2000 go test ./e2e/devcluster -run EtcdCapacity -v`):
  about 3.3 KB of etcd per object and about 79 KB per Application at full history (1 Application + 10 Builds +
  10 Releases + 3 ConfigRevisions). Services' informer caches cost about 2.6-4.0 KB per object.
- At the 70% alert threshold that is roughly 19,000 Applications on the default 2 GiB quota and 76,000 on 8 GiB
  (etcd's recommended maximum), before the Deployment/Service/HPA objects the Orchestrator adds (assume 10-20% less).
- `PaasEtcdDatabaseNearQuota` fires above 70% of `--quota-backend-bytes`. Responses, in order: compact and
  defragment; shorten `RELEASE_RETENTION_COUNT` / `BUILD_CONTROLLER_UNREFERENCED_TTL`; raise the quota (up to 8 GiB).
  At 100% etcd goes read-only (NOSPACE) and every CRD write fails.
- The etcd scrape target in `deploy/helm/prometheus/values.yaml` is provisional; kubeadm serves metrics on loopback
  only by default, and a managed control plane that hides etcd needs the provider's own size alarm.

### etcd snapshot, backup and restore (ADR-0082)

The CRDs (and the config Secrets) live only in etcd, so a snapshot is the database backup. A snapshot contains
every Secret in clear unless etcd encryption at rest is on (ADR-0078), so encrypt it before it leaves the cluster
and restrict who can read the off-cluster copy. Frequency, retention and the destination are the infrastructure
owner's; managed Kubernetes that hides etcd uses the provider's control-plane backup instead.

**Automated (OPS-02, ADR-0137):** `deploy/helm/etcd-snapshot` runs an hourly CronJob on the control-plane node that
saves a snapshot, encrypts it (rclone crypt, passphrase from the `ENCRYPTION_KEY` Secret key) and writes it to an
off-cluster S3 bucket, deleting copies older than `retention` (7d). Install one release per cluster in `kube-system`
(hostNetwork + hostPath), with a destination Secret made out of band (`ACCESS_KEY_ID`, `ACCESS_SECRET_KEY`,
`ENCRYPTION_KEY`). Create the bucket with object lock and a default retention of at least `retention`. Keep a copy of
the passphrase outside the cluster: without it a snapshot cannot be read. Verified on Kind against a SeaweedFS
container outside the cluster: the object starts with the `RCLONE` header, is COMPLIANCE-locked (a delete is denied),
and decrypts and restores (`etcdutl snapshot restore`, 63 namespaces read back).

Take and protect a snapshot by hand (kubeadm-style control plane; verified on the kind dev cluster with etcd 3.7.0):

```sh
# 1. Save inside the etcd Pod; /var/lib/etcd is a host path, so the file is on the node.
kubectl -n kube-system exec etcd-<node> -- etcdctl --endpoints=https://127.0.0.1:2379 \
  --cacert=/etc/kubernetes/pki/etcd/ca.crt --cert=/etc/kubernetes/pki/etcd/server.crt \
  --key=/etc/kubernetes/pki/etcd/server.key snapshot save /var/lib/etcd/snapshot.db
# 2. Copy it off the node, encrypt, and remove the clear copy from the node.
openssl enc -aes-256-cbc -pbkdf2 -salt -pass env:SNAPSHOT_KEY -in snapshot.db -out snapshot.db.enc
```

Restore drill (do this regularly, never first during an incident). It restores into a scratch etcd and reads the
CRDs back, so it proves the snapshot is usable without touching the live cluster:

```sh
openssl enc -d -aes-256-cbc -pbkdf2 -pass env:SNAPSHOT_KEY -in snapshot.db.enc -out snapshot.db
docker run --rm -v "$PWD":/s --entrypoint etcdutl registry.k8s.io/etcd:3.7.0-0 \
  snapshot restore /s/snapshot.db --data-dir /s/restored
docker run -d --name etcd-drill -v "$PWD/restored":/data registry.k8s.io/etcd:3.7.0-0 \
  etcd --data-dir /data --listen-client-urls http://0.0.0.0:2379 --advertise-client-urls http://127.0.0.1:2379
docker exec etcd-drill etcdctl get --prefix --count-only -w fields /registry/paas.dev/applications/ | grep Count
docker rm -f etcd-drill
```

Drill result (2026-10-05, 311 MB snapshot of the load-test dev cluster): the encrypted round trip reproduced the
snapshot byte for byte, `etcdutl snapshot restore` succeeded, and the scratch etcd served 1,500 Applications,
19,179 Releases, 19,380 Builds and 5,935 ConfigRevisions. Note `--count-only` needs `-w fields` on etcd 3.7.

Restoring a kubeadm control plane (stop kube-apiserver, replace the etcd data dir with the `etcdutl` output, start
etcd, then kube-apiserver) is **not rehearsed**. The production cluster is k3s: see the next section.

After a restore the Orchestrator re-reconciles every Application from the restored CRDs.
Everything written after the snapshot is lost together (CRDs and config Secrets alike, so they stay consistent
with each other). What outlives the restore is outside etcd: pushed image tags, build logs and storage buckets
whose Build/Bucket CRD no longer exists. Those are leaked until a manual cleanup. Conversely, CRDs of Projects deleted
(in Project Service's Postgres) since the snapshot come back; `paas_orphan_resources` reports them, and the
Operator Console's **Orphaned Resources** page lists them by name, cluster and namespace (it re-runs the check each time
it is opened; it never deletes, so cleanup stays a manual decision).

### Restoring etcd on k3s (R-05, drilled on three throwaway servers 2026-12-25)

For the three-server cluster of [production-install.md](../production-install.md). Needed from outside the cluster: the
bucket's key, the snapshot's passphrase (`ENCRYPTION_KEY`) and the k3s **server token** (the whole `K10...::server:...`
line). Without the token a snapshot cannot be used. Everything written after the snapshot is lost.

**1. Which case is it?**

- One server is broken and the other two work: do not restore. Replace the server (production-install.md, 6.1).
- Two servers are gone for good and the third has its disk: do not restore either. The third has the current data: case C.
  If they are only down, bring them back instead.
- The data itself is wrong (deleted, corrupted), or the only server left has a database that does not open: case A. A
  machine that is gone is replaced afterwards as in 6.1.
- All machines are gone: case B.

**2. Fetch and decrypt the newest snapshot** (cases A and B) on the workstation. The file holds the whole cluster: keep it in a
directory only you can read, and delete it afterwards.

```sh
umask 077; mkdir restore
export ENCRYPTION_KEY=<passphrase>          # and the four values of the bucket:
export RCLONE_CONFIG_REMOTE_ENDPOINT=<https://...> RCLONE_CONFIG_REMOTE_ACCESS_KEY_ID=<id> RCLONE_CONFIG_REMOTE_SECRET_ACCESS_KEY=<key>
export RCLONE_CONFIG_REMOTE_REGION=<region>  # AWS refuses the request without the bucket's own
export RCLONE_CONFIG_CRYPT_REMOTE=remote:<bucket>
docker run --rm -u "$(id -u):$(id -g)" -v "$PWD/restore:/out" -e ENCRYPTION_KEY \
  -e RCLONE_CONFIG_REMOTE_TYPE=s3 -e RCLONE_CONFIG_REMOTE_PROVIDER=Other -e RCLONE_CONFIG_REMOTE_ENDPOINT -e RCLONE_CONFIG_REMOTE_REGION \
  -e RCLONE_CONFIG_REMOTE_ACCESS_KEY_ID -e RCLONE_CONFIG_REMOTE_SECRET_ACCESS_KEY \
  -e RCLONE_CONFIG_CRYPT_TYPE=crypt -e RCLONE_CONFIG_CRYPT_REMOTE -e RCLONE_CONFIG_CRYPT_FILENAME_ENCRYPTION=off \
  --entrypoint sh rclone/rclone:1.76.1 -ec '
    export RCLONE_CONFIG_CRYPT_PASSWORD="$(rclone obscure "$ENCRYPTION_KEY")"
    name=$(rclone lsf crypt:<clusterName> | sort | tail -1); echo "$name"
    rclone copyto "crypt:<clusterName>/$name" /out/snapshot.db'
```

The name is the time it was taken, in UTC. To go back further, list with `rclone lsf` and pick an older one.

**3A. Same machines.** As root on the nodes:

```sh
# a. On ALL servers. Not `systemctl stop k3s`: see the warning below.
k3s-killall.sh
# b. On the first server (see below), with the snapshot copied to /root/snapshot.db (mode 0600).
K3S_TOKEN=$(cat /etc/rancher/k3s/cluster-token) k3s server --cluster-reset --cluster-reset-restore-path=/root/snapshot.db
systemctl start k3s && rm /root/snapshot.db
# c. On each of the others, one after the other, once the first answers `k3s kubectl get --raw /readyz`.
mkdir /root/k3s-db-old && mv /var/lib/rancher/k3s/server/db/* /root/k3s-db-old/
systemctl start k3s
```

**Which is the first, and what the configs must say** (`/etc/rancher/k3s/config.yaml`), before b and c: the first server has
`cluster-init: true` and no `server:` line, every other one has `server: https://<first server's private IP>:6443` and no
`cluster-init`. As installed, that is the server that started the cluster. If it is gone or was replaced, take another and
change the lines: k3s refuses the reset while `server:` is set, a second `cluster-init` with an emptied database would
start a second cluster, and a `server:` that names a dead machine cannot join.

The data of `local-path` volumes stays (drilled). Do **not** run `k3s-uninstall.sh`: it deletes it. The old
databases (`server/db/etcd-old-*` on the first server, `/root/k3s-db-old` on the others) hold every Secret; delete them
once the check below passes.

> **`systemctl stop k3s` is not enough.** It leaves the containers running. Every controller among them keeps watching
> from a revision the restored etcd has not reached, and silently sees nothing new until it does. In the drill all nodes
> were `Ready` and writes worked, but a Service made after the restore had no working address and no name in any Pod.
> With `k3s-killall.sh` and otherwise the same steps, both worked at once.

Controllers outside this cluster that watch it (another cluster's) have the same problem: restart them.

**3B. New machines.** Give them the names of the old ones: `local-path` volumes and the Node objects are bound to names. The
addresses may differ (drilled); the server list must hold the new ones. Remove the old machines' host keys, also where an
address stayed the same, or SSH refuses the new ones. Put the saved token in the state directory. Then, instead of the plain
`install-servers`:

```sh
ssh-keygen -R <address> -f "$MINERVA_MC_STATE/known_hosts"      # for each server
install -m 600 <saved token> "$MINERVA_MC_STATE/server-token"
deploy/infra/vultr/wire/wire.sh install-servers --from-snapshot restore/snapshot.db
```

It installs k3s on the first server without starting it, restores there, removes the lost machines' Node objects (the
snapshot shows them as `Ready`), and joins the other two. If it stops after the first server is up, run it again
**without** `--from-snapshot`; if it then says a node was refused for its password, `kubectl delete node <name>` first.
Running the plain `install-servers` by mistake makes an empty cluster: run `k3s-uninstall.sh` on all three and start over.

**The new machines cannot pull our images or the tenants' yet**: `install-servers` does not bring the credentials. Point
`api-platform.<domain>` at the new first server if its address changed (everything from here on connects by that name), then run
`wire.sh pre-helm` and `wire.sh pull-credentials platform` (production-install.md, 4.2). If public addresses changed, `pre-helm` has
also rendered the tenants' egress limits again: apply the `orchestrator` release before tenants run (6.1, step 4).

The kubeconfig and the cluster's CA are the old ones. The volumes are not: PersistentVolumes come back as objects whose
data is gone: a Pod on a `local-path` volume waits for a directory that no longer exists, until its PVC and the Pod are
deleted. So continue with ADR-0137's order (Postgres, then `seaweedfs-meta`) before relying on any workload.

**3C. One server left, with its data.** Do 3A with that server as the first and without the snapshot: a. `k3s-killall.sh`,
the config lines as above, then

```sh
K3S_TOKEN=$(cat /etc/rancher/k3s/cluster-token) k3s server --cluster-reset
systemctl start k3s
```

Nothing it had is lost. Then replace the two lost machines as in production-install.md 6.1. If one of them comes back
with an old database, empty it as in 3A c before k3s starts there.

**4. Check.** `Ready` alone proves little (see the warning).

```sh
kubectl get nodes                                   # three, control-plane,etcd
k3s secrets-encrypt status                          # on a node: "All hashes match"
kubectl run a --image=busybox:1.37 -- sh -c 'mkdir /w; echo ok >/w/index.html; httpd -f -p 8080 -h /w'
kubectl expose pod a --port 80 --target-port 8080
kubectl wait --for=condition=Ready pod/a
kubectl run b --rm -i --restart=Never --image=busybox:1.37 -- wget -qO- -T5 http://a.default.svc.cluster.local   # ok
kubectl delete pod,service a
kubectl -n kube-system create job --from=cronjob/etcd-snapshot after-restore   # and see it complete
```

If addresses changed, host-network Pods that the snapshot brought back keep the old one in their status and in the
EndpointSlices (one `cilium-envoy` in the drill). This lists them; delete each, and its controller makes it again:

```sh
kubectl get pods -A -o json | jq -r '.items[] | select(.spec.hostNetwork and .status.podIP and .status.podIP != .status.hostIP) | "\(.metadata.namespace) \(.metadata.name)"'
```

Then spread what started while the first server was alone (case B): both CoreDNS Pods were on it in the drill, so losing
it would have stopped name resolution. `kubectl -n kube-system rollout restart deployment/coredns` fixed that; look for
others with `kubectl get pods -A -o wide`. A Job that was running at the time of the snapshot runs again.

Drill result (k3s v1.37.0, etcd 3.7.1; snapshots of 12 to 21 MB taken by the chart with the example's values, in an S3
bucket outside the cluster). Each time what was written before the snapshot was back, a Secret's value and a custom
resource included, and what was written after it was gone.

- Case A: three `Ready` servers about a minute after stopping k3s.
- Case B: from empty machines with `install-servers --from-snapshot`, 5 min 42 s, mostly downloads. The old kubeconfig
  worked, a new snapshot completed, and with the restored first server killed, writes and name resolution went on
  after 13 s. Again with three new addresses: 6 min 13 s, and 9 min 31 s with the image credentials. Names, Services and
  WireGuard worked between all nodes, and the old kubeconfig still did.
- Case C: with the server that started the cluster dead, another one reset, keeping what was written after the last
  snapshot, and the third joined it with an emptied database. A new Service worked.

Not drilled: real machines, a real cluster's amount of data, Longhorn volumes, the Platform's services on top, and the
`k3s-uninstall.sh` routes above. These are left to R-05 and R-07 on real machines
([first-release-criteria-todo.md](../../todo/first-release-criteria-todo.md)); no RTO is claimed from this.

### Off-cluster replication of in-cluster backups (OPS-03, ADR-0137)

Platform Postgres and etcd write off-cluster directly. The backups that land in the Platform's SeaweedFS (tenant DB
backups in `sys-database-backups`) are copied daily by `deploy/helm/backup-replicator`: a CronJob that runs
`rclone copy` from the in-cluster S3 into `<bucket>/<clusterName>/<bucket>` on an off-cluster S3 bucket, encrypted
(rclone crypt, `ENCRYPTION_KEY`). It only copies: a delete at the source does not reach the replica, and the job then
fails (source bucket not found), which the CronJob freshness alert catches. A failed bucket does not stop the
others: every bucket is tried and the job fails at the end. `database-backup-credentials` creates
`sys-database-backups` when it starts, so an installation with no tenant Database yet has the bucket. Both Secrets are made out of band: the
source key is read/list only, the destination key may read, list and write but not delete, and carries
`ENCRYPTION_KEY` (keep a copy outside the cluster). Prune the replica with the bucket's lifecycle (object lock, default retention >= 14d), not from
the job. Example values: `deploy/examples/platform/backup-replicator.yaml`.

Tenant audit archives are found automatically with `auditArchives.enabled`: the job calls
`AuditPlatformAdminService.ListArchiveBuckets` for the archiving Projects, then
`StoragePlatformAdminService.GetBucketReadCredentials` for read-only credentials on each bucket, and copies it to
`<clusterName>/audit-archive/<project_id>/<bucket name>/` (the Project and logical name, not `bkt-<uid>`, so a replica
says whose data it is after losing the cluster). It runs as a platform-automation ServiceAccount (Hydra client secret
in a Secret). A bucket whose credentials or copy fail is reported and the job exits non-zero after trying the rest. To
restore, read the Project's path with the same crypt remote and `ENCRYPTION_KEY`, and verify it with
`minerva audit verify-archive`.

Verified on Kind against a SeaweedFS container outside the cluster: the object arrives encrypted (`.bin` suffix, no
plaintext), decrypts with the passphrase, and survives `rclone purge` of the source bucket and a re-run. To restore,
follow "Tenant databases: restoring from the off-cluster replica" in
[incidents-and-recovery.md](incidents-and-recovery.md). Not covered here: the replica-freshness alert (OPS-04).

### Rollout (Flagger + Traefik)

- Flagger `MetricTemplate`s (`error-rate`, `latency-p99`) are in `deploy/helm/flagger/templates/metrictemplates.yaml`; fill in
  the Prometheus address when applying. Flagger needs a Prometheus that scrapes Traefik.
- Tenant traffic enters on the dedicated `apps` entryPoint (TLS) and routes by `Host(<hostname>)` (ADR-0080).
  An unknown host returns 404.
- Pre-deploy check (ADR-0080 decision 4): `PLATFORM_APPS_BASE_DOMAIN` must not share a registrable parent
  domain with the Console/API. If it does, the Console/API cookies must be host-only (no `Domain` attribute);
  the only cookie the platform issues is Hydra's login session, and `deploy/dev/compose/hydra/config_test.go` fails if
  `serve.cookies.domain` is ever set. Confirm the Console/API host is not a subdomain of the apps-domain's
  parent unless the cookie rule above holds. Without a Public Suffix List entry, sharing the registrable
  domain is not allowed even with host-only cookies ("Tenant hostnames per workload cluster", step 4).
- Known gap: when the canary returns only 5xx the built-in success-rate query has no samples and Flagger
  treats it as "no traffic" instead of a failure (see the TODO's Phase 4 observations).

## Noisy-neighbor limits (multi-tenant isolation)

What bounds one tenant's effect on the others, and what does not.

| Resource | Bound by | Where |
|---|---|---|
| CPU / memory / Pods / ephemeral storage (requests **and** limits) | Environment `ResourceQuota` `tenant-quota` + `LimitRange` `tenant-defaults` (container defaults: 128Mi request / 1Gi limit ephemeral) | Orchestrator `DefaultQuota`, `Environment.spec.quota` (`limitsEphemeralStorage`) |
| Requests to a tenant app, per client IP | `apps-ratelimit` (100/s, burst 200) | `deploy/dev/traefik/apps/middlewares.yaml`, `apps.rateLimit` in the traefik chart |
| Requests to a tenant app, per host (all clients together) | `apps-ratelimit-host` (1000/s, burst 2000, `requestHost`) | same; `apps.hostRateLimit` |
| Control-plane API calls, per verified principal | `minerva-principal-ratelimit` (100/s, burst 200), after ForwardAuth | `deploy/helm/traefik/dynamic/middlewares.yml` |
| PIDs per Pod | **kubelet `podPidsLimit`** (node setting; there is no per-Namespace PID quota in Kubernetes) | node config, see below |

Rate limits are counted **per Traefik replica**, so the effective cap is the value times the replica count. If a Console page or a
trusted system service gets `429`, raise the value; do not remove the middleware.

**PID limit (not enforced by this repo).** Set `podPidsLimit` in the kubelet configuration of every workload node (for example
`4096`) so a fork bomb in one Pod cannot exhaust the node's PIDs. Check with
`kubectl get --raw /api/v1/nodes/<node>/proxy/configz | jq .kubeletconfig.podPidsLimit` (`-1` means unlimited).

**Not bounded yet:** disk IO and network bandwidth, `PriorityClass`, the shared Knative activator under Function load (spike S6 measured
+12ms p95; the cause is not isolated), and per-**Project** (rather than per-principal) limits on control-plane APIs.
