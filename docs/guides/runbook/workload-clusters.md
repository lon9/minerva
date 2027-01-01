# Runbook: Workload clusters: reaching the Platform, capacity, quota, cluster states

Part of the [Runbook](../RUNBOOK.md); the index there maps section names to files.

### Workload clusters reaching the Platform (ADR-0097)

Controllers in a workload cluster (orchestrator, build-controller) cannot use the `internal`
entryPoint or `*.svc.cluster.local` names. `deploy/helm/traefik/dynamic/workload-platform-routers.yml` serves the
only two surfaces they call on a dedicated `workload` entryPoint (local: `:8002`):
`StoragePlatformAdminService` (behind ForwardAuth) and `NotificationIngestService` (the worker
verifies the ingest-audience token itself). Declare the `workload` entryPoint in Traefik's static
config and allow only the workload clusters' networks to reach it; never bind any other router to it.

Adding a workload cluster, per cluster:

1. Create a **separate trusted system ServiceAccount and Hydra client** for each controller
   (e.g. `orchestrator-<cluster-id>`); the credential is what identifies the source cluster. Register
   it with `RegisterTrustedSystemService` so it gets the ingest audience (see "Adding an ingest
   sender"). This is enough for the claim-only surfaces (notification ingest, storage system
   buckets). The RoleBinding-gated surfaces (registry push/tag delete, environment reader,
   notification fan-out) need the SA in its service's group (ADR-0098): register it with
   `--service-group=<service>` (e.g. `minerva-operator trusted-system-services register
   --service-account=<id> --service-group=orchestrator`). The tenant Projects' RoleBindings name
   the service's group, not any one SA, so nothing else changes per cluster: no RoleBinding is
   added and no enabled Project needs a backfill. Do not reuse the control-plane SA's
   `service_name` (it is unique and belongs to the SA that serves the catalog). An SA whose calls
   Application Service confines to the cluster's own Projects (build-controller:
   `MintGitHubInstallationToken`, DES-02) is registered as `--service-name=<service>-<cluster-id>`
   (e.g. `build-wl2`, together with `--service-group=build`): the name is how the service tells the
   cluster apart, an exact match, and a group-only account is refused there. Its notifications are
   still the service's: notification-worker attributes them to the service group when the SA has
   one.
2. Point the cluster's controllers at the public hostnames: `ORCHESTRATOR_NOTIFICATION_WORKER_ADDR`,
   `BUILD_CONTROLLER_STORAGE_PLATFORM_ADMIN_ADDR`, `BUILD_CONTROLLER_NOTIFICATION_WORKER_ADDR`, `*_HYDRA_TOKEN_URL`, and the client id/secret.
   Leave `ORCHESTRATOR_NOTIFICATION_SOURCE_SERVICE` and
   `BUILD_CONTROLLER_NOTIFICATION_SOURCE_SERVICE` unset: the worker takes the source from the SA's
   registration, not from the sender.
3. Registry pull/push already goes through the public registry host.

Not yet verified against a real second cluster (no Helm chart for the controllers exists yet).

#### Tenant hostnames per workload cluster (ADR-0080 decision 6)

Each workload cluster `<cluster>` serves its Applications under `<name>-<hash>.<cluster>.apps.<domain>`.
Hostnames are built only by the Orchestrator, so this is configuration, not code. Do these when adding
a cluster (the cluster id must already be a DNS-1035 label of at most 63 characters, and its entry needs
`arch`, `amd64` or `arm64`; project-admin's cluster list rejects anything else):

On an arm64 cluster also set `BUILD_CONTROLLER_ARCH=arm64` (chart value `config.arch`) on its
build-controller. The two settings are not compared with each other or with the nodes, so keep them
equal. Buildpacks is unavailable there, so Functions deploy only from a prebuilt image (ADR-0144).

1. **Orchestrator**: set `PLATFORM_APPS_BASE_DOMAIN=<cluster>.apps.<domain>` on that cluster's
   orchestrator. A single-cluster setup (Platform doubles as the workload cluster) keeps `apps.<domain>`.
   The domain cannot change after Applications exist: hostnames are fixed at creation.
2. **DNS**: delegate the `<cluster>.apps.<domain>` zone to a DNS provider account scoped to that zone
   only, so the credential cert-manager holds can touch nothing else. Add `*.<cluster>.apps.<domain>`
   pointing at the cluster's Traefik LoadBalancer (the `apps` entryPoint).
3. **Certificate**: in that cluster, render and apply the wildcard (the ClusterIssuer's `__DNS01_SOLVER__`
   uses the scoped credential from step 2):
   `sed "s#__APPS_DOMAIN__#<cluster>.apps.<domain>#" deploy/cluster/cert-manager/apps-wildcard-certificate.yaml | kubectl apply -f -`.
   Wait for the Certificate to become `Ready`; Traefik's `TLSStore` default serves it.
4. **Who may share the apps domain (before anyone else deploys)**: without a Public Suffix List (PSL)
   entry, **everyone who can deploy an app under the apps domain must trust each other**, whether or
   not the installation is reachable from the internet. An app can set cookies on a parent domain
   that other apps then receive, and read cookies that others set on that parent. This reaches across
   clusters that share a registrable domain. Giving each cluster its own registrable domain does not
   help either: the apps within one cluster still share it. Without the entry:
   - Dedicate a registrable domain (the one bought from a registrar, e.g. `example-apps.com`) to
     apps; for an internal-only name, a domain that shares no parent with other systems. Put no other
     system under it, the Console and API included, or tenant apps can set cookies for them. Names
     that merely differ are not enough: apps under `tenant.example.com` can still set cookies for a
     Console under `platform.example.com`. This is stricter than ADR-0080 section 4. In the cluster
     config, `domain` and `platform.domain` must then be under different registrable domains (`join`
     does not check this).
   - minerva neither checks nor enforces any of this: creating a Project or inviting a user does not
     ask. It is the operator's rule to keep.
   - Even among trusted users, one compromised app can plant cookies for the others. Apps reduce this
     with cookies that have no `Domain` attribute and names starting with `__Host-`.

   **To take tenants who do not trust each other**, first have the entry reach browsers. One wildcard
   rule, `*.apps.<domain>`, covers every cluster ID (checked in Chromium, not in Firefox or Safari;
   whether `apps.<domain>` needs its own line, for a cluster that uses it directly, is not settled).
   It separates app hosts only, so the Console still needs ADR-0080 section 4. The PSL maintainers
   are likely to decline projects not serving more than thousands of users, need over two years left
   on the domain registration, and give no review deadline (design 8.1).
5. **Check**: `curl -sk https://nonexistent.<cluster>.apps.<domain>/ -o /dev/null -w '%{http_code}\n'`
   returns `404` over a valid certificate (an unknown host reaches Traefik; ADR-0080).

### Workload cluster capacity and quota (ADR-0097)

- Capacity is counted in units (one Application, Function or Database = one unit). Each cluster has
  two lines on the sum of what its live Projects have reserved, and the same two on the number of
  Functions alone (ADR-0146). The values are provisional until the load measurement:

  | Line (project-admin cluster list JSON key) | At this line | Initial value when the key is unset |
  |---|---|---|
  | `placement_units` | no new Project is placed on the cluster | 80% of `capacity_units` (40,000) |
  | `capacity_units` | a reservation that would pass it fails with `ResourceExhausted` | 50,000 |
  | `function_placement` | no new Project is placed on the cluster | 80% of `function_capacity` (2,400) |
  | `function_capacity` | a Function reservation that would pass it fails with `ResourceExhausted` | 3,000 |

  The keys set a **new** cluster's initial values only. Afterwards the database owns the lines: a
  restart does not apply a changed key; use `minerva-operator clusters set-limits <id>
  --placement-units N ...` (only the given lines change).

  A placement line must not exceed its capacity line. The gap between
  the two is the only room existing Projects have to grow, since a Project never moves between
  clusters. Before raising a line, check that the cluster really has room: the safety net is
  `PaasEtcdDatabaseNearQuota` (etcd usage, not the unit count). `minerva-operator clusters
  list` shows the lines and what is reserved.
- Nothing is reserved at `CreateProject`. `application-admin` reserves one unit per
  `CreateApplication` (`ProjectPlatformAdminService.ReserveQuota`) and returns it on a failed create,
  on `DeleteApplication`, and for the Applications that go down with a deleted Environment.
  Enforcement needs `APPLICATION_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR`; unset, nothing is enforced.
- Drift: a return that fails (Project Service unreachable at that moment) is logged
  (`application: return application quota`) and not retried, so `reserved` can stay above the real
  Application count. A Project's units disappear with the Project (`DELETED` does not count). To
  correct a live Project, compare `SELECT reserved FROM project_quotas WHERE project_id = ...` with
  the number of Application CRDs carrying that `project-id` label.

#### Cluster states (ADR-0146)

| State | New Projects | Existing Projects' reservations |
|---|---|---|
| `STANDBY` | not placed (a spare that never had any) | none yet |
| `ACTIVE` | placed here | allowed |
| `DRAINING` | not placed | allowed |

The database owns the state; configuration has no `state` key (project-admin refuses to start with
one). A newly configured cluster starts `STANDBY`. The only changes are `STANDBY` to `ACTIVE` or
`DRAINING`, `ACTIVE` to `DRAINING`, and `DRAINING` to `ACTIVE`. The changes are audited
(`project.cluster.*`, on the internal Project). `set-state` and `record-verification` take a human
Operator or the cluster automation (below); `set-limits` takes a human Operator only:

```sh
minerva-operator clusters list -o json      # state, verified, connectionFingerprint
minerva-operator clusters set-state <id> DRAINING   # stop placing new Projects early
# A pass of every check records itself (see clusters verify below).
minerva-operator clusters verify -f <cluster config file> --probe-image <ref>
minerva-operator clusters activate <id>             # the same as set-state <id> ACTIVE
```

`activate` changes the state only: nothing is applied or restarted.

**project-admin can activate a verified spare by itself** (ADR-0146). **It is off by default**
(`capacity.autoActivate.enabled=false`): you `activate` a spare yourself when
`ClusterActivationNeeded` fires, 10 minutes into a shortage. The default stays off until `clusters
verify` has passed in full on a real cluster. Before turning it on, know that it trusts the recorded
pass: `verify` runs only when you or CI run it, nothing repeats it, and a renewed certificate, an
upgraded component or a broken cluster leaves the pass valid. So prepare spares with `verify` (not
`record-verification`), and run it again after changing a spare.
With it on, every minute, if the `ACTIVE`
clusters can take less than `capacity.autoActivate.belowUnits` or `.belowFunctions` below their
placement lines, it makes the first `STANDBY` cluster in registration order that has a current check
and room under its placement lines `ACTIVE`, one at a time. The switch is audited
(`project.clusters.stateChange`, actor `project-service`, `automatic: true`) and announced by
`ClusterAutoActivated`. So **a cluster with a recorded pass can start receiving Projects at any
time.** To hold one back, set its placement line to 0 (`set-limits <id> --placement-units 0`; set it
back to use it), or `set-state <id> DRAINING` to take it out of the spares.
**The architecture is not considered.** Placement ignores it too, so activating an arm64 spare means
new Projects there cannot use Buildpacks builds or deploy Functions from source. With both
architectures, register spares in the order you want them used, hold back the ones you do not, or
switch by hand. A Platform with no `ACTIVE` cluster (`defaultClusterUnused`, before the first
activation) is short of room, so the first cluster to pass its check is activated.

`record-verification <id> --fingerprint <connectionFingerprint>` records a pass by hand, for checks
run another way (nothing re-checks them), with the fingerprint read before they ran.

- **`clusters verify -f <file>` is the acceptance check.** It records the pass only when every check
  is `PASS`; any `FAIL` or `SKIP` records nothing. All of them have not yet passed together on a real
  cluster. It checks the registration, the cluster's composition (node architecture, required CRDs,
  components rolled out), that the Platform's services reach the cluster, that other clusters refuse
  its audience (`identity.audience`) and that IAM accepts its tokens (`identity.trust`: creates a
  `default/default` token, so the kubeconfig must allow creating `serviceaccounts/token` in
  `default`; on a failure, check the registered issuer and JWKS URL and `iam/cluster-ca`. iam-admin ignores a cluster whose `jwks_url` is not `https`, so that issuer is unknown to it; only the dev stack sets `clusterJWKS.allowHTTP`). The checks
  that run Pods need `--probe-image <ref>`, so a pass needs it. With it, it checks tenant isolation: build the image with `make image-cluster-verify-probe` (push it where the
  cluster's nodes can pull it; `PLATFORMS=` as for the other images). It creates two test
  `Environment`s labelled `paas.dev/verify-run`, so the config file's kubeconfig must also get, list,
  create and delete environments, create and get pods, get, list, create and delete namespaces, and
  get configmaps, runtimeclasses, services and nodes. It removes them when it ends. If you stop it
  with Ctrl-C, they stay until the next run, or remove them with
  `kubectl delete environments.paas.dev,namespaces -l paas.dev/verify-run`. Run one verify
  per cluster at a time. The same flag runs `to-platform.system` and `to-platform.tenant`: a Pod
  completes TLS with each of the Platform's names and verifies the certificate. The workload entry
  point (8002) is tried from a Namespace `minerva-verify-*` with no tenant policy, under the CA in the
  cluster's `platform-ca` ConfigMaps; `api.`, `registry.`, `s3.` (443) and `nats.` (4222) are tried from
  a test Environment and must have publicly trusted certificates. A pass says that the names resolve,
  the network lets the connections through and the certificates verify, not that routes, client
  certificates or credentials work. On a timeout, check the network admission (join step 3); on an
  x509 error, the certificate served for that name. `storage-ingress.volume` (same flag) writes to a
  1Gi claim of the default StorageClass in a Namespace `minerva-verify-volume-*` (also needs creating
  persistentvolumeclaims; a volume whose class retains it stays). On a Pod that stays `Pending`,
  `kubectl describe pvc` while the check waits. `storage-ingress.entrance` needs no image: from your
  machine it requests `https://verify-<random>.<id>.apps.<domain>/` without a proxy, and passes on any
  HTTP status under a publicly trusted certificate (a certificate from a staging ACME server fails).
  On a name that does not resolve, check the `*.<id>.apps.<domain>` record; on an x509 error,
  `kubectl -n traefik describe certificate apps-wildcard`. It does not prove that the address the name
  resolves to is this cluster's. `monitoring` needs no image: through the apiserver's service proxy
  (get and create on `services/proxy` in `monitoring`) it sees `Watchdog` in the cluster's
  Alertmanager, sends the test alert `MinervaClusterVerify`, waits for the receiver to accept a
  notification and silences the alert. **Each run sends one message to the cluster's Discord or Slack
  channel**; check that it arrived, since the counters only say that the receiver accepted a request.
  On "no Watchdog", check that the cluster's Prometheus reaches the Alertmanager; on failed requests,
  the Alertmanager's log and the Secret `monitoring/alertmanager-webhook`. The composition is read with the
  config file's `kubeconfigFile` (`distribution: existing` only), which must be able to get nodes,
  CRDs, Deployments and DaemonSets; if the cluster's issuer is not the registered one,
  `composition.cluster` fails and nothing else is read. For `identity.audience` the machine must
  reach the apiserver of the Platform and of every registered workload cluster at the address in its
  `connection.yaml`: one that is down fails the check. It sends them a 10-minute token of the
  Platform's `default/default` ServiceAccount (no rights in a workload cluster); only a 401 counts
  as refused. If a cluster accepts it, remove the new cluster's audience from that apiserver's
  authentication configuration.
- **After activating a new cluster** (yourself or automatically), check what the acceptance check cannot, because it needs a
  Project placed on the cluster (a `STANDBY` cluster has none). On the first Project that is placed
  there: deploy an Application from an image in the Platform registry (the nodes' kubelet credential
  provider pulls it with the Pod's own token; on `distribution: existing` configuring it is your job,
  and an `ImagePullBackOff` with 401 means it is missing), and exchange a Workload Identity token for
  a `WorkloadIdentityBinding` (the samples repository has one that does). If either fails,
  `set-state <id> DRAINING`; the Projects already placed there stay.
- **Connection files in the values directory (ADR-0147).** A cluster registered without
  `clusters join` has no `<valuesDir>/<id>/connection.yaml`. Write it, and write it again after the
  cluster's apiserver CA changes. It applies nothing:

  ```sh
  minerva-operator clusters record-connection -f <cluster config file> \
    --default-runs-workloads=<true|false>   # needed only while there is no platform/connection.yaml
  ```

  The config file's `apiServerURL` must be the registered one. The CA comes from `kubeconfigFile`,
  after checking the cluster's issuer; `--ca-file <pem>` is
  required when another registration has the same issuer. It is not
  checked against the cluster.
  `platform/connection.yaml` wins over a config file: to change the Platform's domain or addresses,
  edit that file first. This does not re-render any other cluster's values.
- The machine's `ufw` must be inactive (an active one drops the Pods' traffic, so `clusters create` refuses
  the machine and changes nothing; restrict traffic outside the machine instead).
- **`clusters create` (ADR-0147)** sets up the one server node of a `distribution: k3s` cluster over SSH
  (k3s, Cilium, gVisor, the same files as the OCI cloud-init: `pkg/k3snode`) and writes the
  administrator's kubeconfig to `kubeconfigFile` (mode 0600, never over a file that is there). It
  refuses a node with other settings and a Debian-less machine. It has run end to end only in one
  privileged Debian container (amd64), never on a real machine (design 6.3, "`create`").
- **`clusters join` (ADR-0147)** registers the cluster as `STANDBY`, installs its components and
  updates the clusters joined before. It has run end to end once, on the Kind dev stack, re-joining
  an installed cluster (design 6.3); never on real machines or an empty cluster. Its node setup
  for `distribution: k3s` ran on real k3s only in two containers, called outside the command, never
  on real machines ("k3s nodes" below). In its Platform step it changes the live Platform:
  - It applies the Secret `kube-clusters` of nine namespaces and the ConfigMap `iam/cluster-ca`,
    rebuilt for every cluster from `<valuesDir>/*/connection.yaml`. With
    `defaultRunsWorkloads: true` the bundle also has the CA the Platform's Pods trust their own
    apiserver by (`iam/kube-root-ca.crt`). A CA added to `cluster-ca` by hand is dropped.
  - It runs `helmfile sync` of `platform-cluster.yaml.gotmpl` for eleven releases only
    (`project-admin`, `iam-admin` and the nine with `kubeClusters`), with the charts of `--repo`.
    Check out the revision that is installed, and make sure `<valuesDir>/base`, `shared`,
    `platform/values` and `platform/bootstrap` hold **all** of those releases' values, bootstrap's
    client IDs included: `sync` replaces a release's values. join does not check this.
  - Before changing anything it refuses a run that would remove or move a live connection, change
    a cluster's token audience or credential, or be overridden by `platform/values` or
    `platform/bootstrap`. It does not look at the other values of those releases.
  - To take back the Platform step, use `helm rollback` on the releases it upgraded. Note their
    revisions (`helm list -A`) and save the nine `kube-clusters` Secrets and `iam/cluster-ca`, if
    present, before the join. project-admin registers its list again when it starts, so a cluster
    that was registered before gets its old connection back (and a verification of it counts again);
    a cluster new to the installation is not removed from the registry, there is no way to do so.
    **`helm rollback` does not restore what join applies directly:** the `kube-clusters` Secrets and
    `iam/cluster-ca` (put the saved ones back, and delete `cluster-ca` if there was none), and the mTLS objects of step 4 (join creates them
    only where missing; keep them while any cluster trusts them), nor what step 1 applies to the new
    cluster outside Helm (issuers, Secrets, the tenant wildcard certificate, Knative). The rollback of a
    whole join was tried once on Kind, after a successful one.
  - **When this step fails partway, the Platform is left half changed.** Seen on Kind with one
    release made to fail (a bad value, rejected by the apiserver): the `kube-clusters` Secrets and
    `iam/cluster-ca` were already applied for all releases; 3 of the 11 releases were upgraded, one
    was left `failed` and 7 were not applied (which ones will differ). join had not annotated or
    restarted anything itself, but the releases whose upgrade changed their Pods (`project-admin`,
    `iam-admin`) had rolled and ran with the new values; every Deployment stayed ready. project-admin, once upgraded, had already
    registered the new connection: there `wl2`'s `jwks_url` changed (the Kind registration
    differed from what join generates), which voided its acceptance check while it stayed
    `ACTIVE`. So check `clusters list` after a failure. Fixing the cause and running the step
    again finished it. To go back instead, with or without a rerun: put the saved
    `kube-clusters` Secrets back first (`kubectl replace` of manifests saved without
    `resourceVersion` and `uid`), then `helm rollback` the releases whose revision changed (the
    `failed` one too), delete `iam/cluster-ca` if there was none, and restart every service of
    those namespaces that has started since the failed run and that the rollback did not roll, as
    they read the Secrets at start. Run on Kind straight from the half-failed state, the values,
    manifests, Secrets and registrations matched what was saved.
  - **A failed first join of a new cluster leaves it registered**, `STANDBY` and unverified, also
    after the restore. Fix the cause and run the join again, or take the cluster out with
    `clusters remove` ("Removing a cluster that never took a Project" below). Do not just destroy
    it: while its row is there, a join of any other cluster needs its
    `<valuesDir>/<id>/connection.yaml`, its config file (`--connected-config`) and the cluster
    itself with its orchestrator, and adds its connection to the Platform again. `verify` of any
    other cluster also fails `identity.audience` unless it can reach this one and is refused there
    (seen on real VMs on 2026-12-12, after the machine of a cluster with a Project was destroyed).
    A cluster that has taken a Project cannot be removed: restore the same cluster (ADR-0140). `DRAINING` changes neither, and a cluster set
    to `DRAINING` can no longer be removed.
  - With `defaultRunsWorkloads: false`, project-admin drains `default` when it starts again (join
    refuses only if `default` holds reservations). If no other cluster is `ACTIVE`, `CreateProject`
    then has nowhere to place a Project until a cluster is activated: the new one is `STANDBY`, and
    needs its acceptance checks and `record-verification` first.
  - The apiserver's certificate must cover the host of `apiServerURL`, and the Platform must
    reach it: join cannot check either from the operator's machine.
- **Removing a cluster that never took a Project** (`clusters remove`, design 6.8). For a failed
  first join that will not be run again, or a spare that is no longer wanted. It does not touch the
  cluster, which may be gone. A human Operator runs it:

  ```sh
  minerva-operator clusters remove <id> --values-dir <valuesDir> \
    --platform-kubeconfig <Platform kubeconfig>   # --repo if not run in the checkout
    # with a dedicated NATS cluster, also: --nats-kubeconfig <file>
  ```

  - It refuses a cluster that is not `STANDBY`, and a registered one whose `connection.yaml` the
    values directory lacks.
  - **If its `connection.yaml` has public addresses,** add `--connected-config <file>` for every
    other joined cluster, as for join (give none otherwise). Their orchestrators, and that of
    `default` where it runs workloads, are applied last with the limits of the clusters that stay,
    so they must be reachable. An address another cluster or the Platform also has stays limited.
    A running limit is lifted only if it is exactly one of the removed addresses.
  - **Once lifted, tenants of the other clusters reach every port of those addresses**, the
    apiserver and kubelet included if the machines still run. Destroy them, or keep them closed to
    the other clusters. The command does not check this.
  - As for join, check out the installed revision, and keep all values of the eleven releases
    in the values directory: it runs `helmfile sync` for them, project-admin first and alone.
    project-admin activates no cluster outside its list, so deploy a project-admin that has this
    rule before using the command.
  - Run it again if it stops. If it reports that a `kube-clusters` Secret still has the cluster's
    key, something else applied that key too: delete the key and run again.
  - What stays: the four ServiceAccounts `*-<id>` and their Hydra clients (no longer trusted;
    there is no way to delete them), and `<valuesDir>/<id>/values` and `bootstrap`. Its client
    certificate is no longer renewed, but a copy of it stays valid until it expires.
  - Run on Kind for made-up clusters: one whose first join had stopped in the Platform step, and
    one taken through trusted ServiceAccounts, a client certificate and a public address, with a
    connected second cluster (design 6.8). Not run against a real cluster or real public addresses.
- **k3s nodes** (`distribution: k3s`, design 6.3). The node guard and the node setup were tried on
  k3s v1.37.0 over SSH, one server and one agent in privileged containers, and not through the
  `join` command. Not tried: real or virtual machines, several servers, arm64, the other steps,
  and pulling a tenant image from a real Platform registry.
  - The cluster exists already (nothing builds one yet) and is reached with `kubeconfigFile`.
    It needs what `preflight` asks of any cluster except the trust of the Platform: gVisor,
    Cilium, a default StorageClass, an issuer of its own and a JWKS readable without a
    credential (`anonymous-auth=true` and a binding of
    `system:service-account-issuer-discovery` to `system:unauthenticated`).
  - List **every** node in `nodes` with its `role`; join refuses if the count differs from the
    cluster's. `ssh` must know the host keys, and the user needs passwordless `sudo`. Every node needs
    a running D-Bus system bus: join reads the unit's state with `systemctl` without `sudo`, and
    without the bus `guard.nodes` says the unit is not `active` although k3s runs.
  - Set `platform.apiServerURL`, the URL the cluster's apiserver reaches the Platform's at.
  - Build the credential provider for the **nodes'** architecture from the installed revision,
    and name it in `credentialProviderFile`:
    `CGO_ENABLED=0 GOOS=linux GOARCH=<arch> go build -trimpath -o registry-credential-provider ./cmd/registry-credential-provider`.
    join checks the architecture, not the version.
  - For private images of ours, set `secrets.registryPullToken` and `registry.{host,username}`.
    containerd uses that credential for any Pod's pull from the host, tenant Pods included, so
    give a token that can only read our packages.
  - **join restarts k3s** on each node whose files change, servers first, one at a time. With one
    server the apiserver is away meanwhile. A rerun restarts nothing that is up to date.
  - **If k3s does not come back on a node**, join stops, and a rerun is refused by `guard.nodes`
    while the unit is not `active`. Read `journalctl -u k3s` (`k3s-agent` on an agent) and remove
    the cause. The units the k3s installer writes have `Restart=always`, so k3s then starts by
    itself; run join again, and it restarts that node. If a file join wrote is the cause (not
    seen so far), take it back as described below, start k3s, and run join again.
  - It refuses to overwrite a `registries.yaml` or credential provider config it did not write
    (those of `wire.sh` too), and settings that collide with its apiserver argument.
  - It does not remove what it wrote. To take it back, delete the files named in design 6.3 and
    `/etc/rancher/k3s/minerva-applied` on each node and restart k3s there.
- **The clusters joined before.** Every orchestrator limits what its tenants reach on the public
  addresses of all clusters' nodes (SEC-018), so a join changes those limits everywhere. Give the
  config file of **each** workload cluster joined before:

  ```sh
  minerva-operator clusters join -f w3.yaml \
    --connected-config w1.yaml --connected-config w2.yaml
  ```

  The machine therefore needs an administrator kubeconfig for every cluster. Of these files only
  `id`, `arch`, `domain`, `distribution`, `kubeconfigFile`, `apiServerURL`, `publicAddresses` and
  `valuesDir` are read and checked: the cluster's own config file works as it is, and a copy with
  those keys alone is enough (secrets need not resolve; a misspelled key is still an error). The
  file given with `-f` is checked in full. Each file must agree
  with the registry (`arch`, `apiServerURL`), with `<valuesDir>/<id>/connection.yaml` (`domain`,
  `publicAddresses`, `distribution`) and name the same `valuesDir`, and its kubeconfig must reach
  the cluster with the registered issuer. With `defaultRunsWorkloads: true`, the orchestrator of
  the Platform's cluster is updated too, with `helmfile.yaml.gotmpl` and the `platform/` layers.
  Join writes each cluster's generated values and runs `helmfile sync` for the `orchestrator`
  release only. Before changing anything it runs `helmfile template` for each and refuses when:
  - anything but the limits would differ from the running Deployment (image, command, env). The
    usual cause is a cluster wired by hand whose values are not in the values directory: put them
    there (client IDs in `<id>/bootstrap/`, `platform/bootstrap/` for the Platform's cluster).
    The comparison covers the containers only; `sync` applies the whole chart, so keep the
    checkout at the installed revision.
  - `<id>/values` or `<id>/bootstrap` sets `config.egressPortLimits` (remove it; `wire.sh` writes
    it to the cluster layer).
  - a range that is limited now would no longer be. If a node's address is gone for good, first
    apply that orchestrator yourself without it, then join again. This last check covers the
    orchestrator of the cluster being joined too, if it has one (its other fields are not
    compared), so after removing an address apply every orchestrator that limits it.

  A cluster that is down therefore blocks every join and every removal that changes limits.
  Restore that cluster first ([ADR-0140](../../adr/0140-workload-cluster-loss-recovers-only-by-restoring-the-same-cluster.md));
  there is no option to skip it.
  If this step fails partway, the new cluster is already registered (`STANDBY`) and some
  orchestrators have the new limits; run join again with the same files. Until then, tenants of
  the others can reach every port on the new cluster's nodes that the network lets through.
- **Dedicated Storage and Tenant NATS clusters**
  ([design](../../design/cluster-join-dedicated-data-clusters-design.md)). Say so in the cluster
  config file, so that tenant egress is limited to their public ports and the network rules name them
  (`to` is `storage` or `nats` in what a hook reads):

  ```yaml
  platform:
    storage:
      publicAddresses: [198.51.100.20]
    nats:
      publicAddresses: [198.51.100.30]
      kubeconfigFile: ~/.kube/nats   # join changes the NATS cluster's NetworkPolicy
  ```

  join writes `<valuesDir>/nats/generated/nats-tenant.yaml` (`networkPolicy.clusterClientCIDRs`:
  the public addresses of the Platform's and every cluster's nodes) and runs `helmfile sync` of
  `nats-tenant` alone, with the layers in `<valuesDir>/nats/`. It refuses, changing nothing, if the
  StatefulSet or the ConfigMap would change, or if a peer admitted now would be lost. Keep other
  peers in `clientFrom`. `clusters remove` takes `--nats-kubeconfig` for the same. A firewall in
  front of the data clusters is still yours to open. Not run on real clusters.
- **Trusted ServiceAccounts in `clusters join`.** For each workload cluster it creates or finds
  `database-backup-credentials-<id>`, `build-controller-<id>`, `orchestrator-<id>` and
  `function-trigger-dispatcher-<id>`, stores the client secrets in that cluster, writes the client
  IDs to `<valuesDir>/<id>/bootstrap/` and registers the accounts as trusted.
  - **A human Operator must run this step.** Any other caller (`cluster-automation` included)
    stops here until a Secret and a client ID exist for all four. After an Operator's run it passes
    without re-checking the registrations, so it does not notice a revoked trust.
  - It rotates a client secret only when the one in the cluster is not known to be that client's:
    the Secret is empty or the placeholder, or neither the bootstrap layer nor the installed
    release names the client ID. For a cluster wired by hand, whose client IDs only its releases
    hold, it keeps the secrets and writes the IDs to the bootstrap layer.
  - Comments in a bootstrap file are lost when join changes it; other keys are kept.
- **CI and other automation** use their own ServiceAccount, never an Operator's login. A human
  Operator registers it once with the service group `cluster-automation` and no other name or group
  (ADR-0147):

  ```sh
  minerva-operator service-accounts create --name=cluster-automation   # shows the client secret once
  minerva-operator trusted-system-services register --service-account=<id> --service-group=cluster-automation
  ```

  In CI, set `MINERVA_SERVICE_ACCOUNT_CLIENT_ID` and `MINERVA_SERVICE_ACCOUNT_CLIENT_SECRET` from
  the CI's secret store; the CLI profile supplies the endpoint and token URL. It may run
  `clusters list`, `set-state` and `record-verification`, and `clusters verify`, which records a
  pass and also calls IAM's `CheckClusterTokenTrust`. `verify` also needs the kubeconfigs named
  in its config file, so CI needs those too. The whole config file is validated, so `acme.email` and
  every `secrets` reference must resolve; `verify` does not use them, so CI can point them at dummy
  values instead of real tokens. Because it can make a cluster `ACTIVE`
  after recording a check the Platform does not repeat, protect its secret as an administrator
  credential. Like every trusted service it can also send audit and notification events under its
  own name and use Storage system buckets of its own group (design 4.4). To cut it off, `trusted-system-services revoke` it.
- Only a cluster with a current acceptance check can become `ACTIVE`. Changing its `arch`,
  `api_server_url`, `oidc_issuer` or `jwks_url` voids the check (it stays `ACTIVE` if it was). A
  renewed certificate or an upgraded component does not, so check again yourself after those.
- IAM trusts a cluster's issuer from registration, `STANDBY` included, and draining does not
  withdraw it: configure a cluster only if you trust it.
- The seeded `default` cluster is `ACTIVE` and counts as checked, so the single-cluster setup needs
  none of this. On a Platform that runs no workloads, set `PROJECT_ADMIN_DEFAULT_CLUSTER_UNUSED=true`
  (chart value `defaultClusterUnused`): `default` is drained before the first request and cannot be
  activated.
- With no `ACTIVE` cluster below its placement lines, `CreateProject` fails (`ResourceExhausted`).

#### Workload cluster capacity alerts (ADR-0146)

Two kinds of alert reach the same channel. The capacity alerts come from the **Platform's** Prometheus
and read what is reserved (`rules/cluster-capacity-alerts.yml`). The physical alerts come from **each
cluster's own** Prometheus (`rules/cluster-physical-alerts.yml`, `etcd-quota-alerts.yml`) and name the
cluster in their summary. Reserved quota says nothing about CPU, memory or Pod room, so a cluster can be
full with units to spare: watch both.

Settings (`PROJECT_ADMIN_CAPACITY_*`, chart values `capacity.*` of `deploy/helm/project-admin`; changing
one restarts project-admin). The defaults are provisional. 0 is a setting.

| Chart value | Default | Meaning |
|---|---|---|
| `standbyTarget` | 1 | Verified `STANDBY` clusters to keep. 0: keep none (the dev stack, and the OCI test environment, whose shared base is rendered from the dev stack's values) |
| `standbyLeadDays` | 7 | Days to prepare a spare |
| `hardwareLeadDays` | 60 | Days to procure machines |
| `marginDays` | 7 | Added to both lead times |
| `minRemainingUnits` / `minRemainingFunctions` | 8000 / 480 | `ClusterCapacityLow` below this. 0: off |
| `autoActivate.enabled` | false | project-admin activates a spare by itself (see "Cluster states") |
| `autoActivate.belowUnits` / `.belowFunctions` | 8000 / 480 | Switch, and raise `ClusterActivationNeeded` if it lasts, when the `ACTIVE` clusters alone can take less than this. 0: never for that dimension |

Keep each activation threshold below one cluster's placement line (project-admin warns at startup
otherwise: one activation would not end the shortage, and another spare would follow) and well above
what can be reserved or placed within a minute. `minRemaining*` looks at the room including spares;
`autoActivate.below*` at the `ACTIVE` clusters alone.

"Room" is what new Projects can still be placed on: below the placement lines of the `ACTIVE` clusters,
plus the placement lines of the `STANDBY` clusters with a current check. A cluster past either placement
line counts for neither units nor Functions. "Days" is the room divided by the daily growth of everything
reserved over the last 7 days, for units and for Functions, whichever is shorter. There is no forecast
until the Platform Prometheus has 3 days of data, nor while growth is zero or negative; only
`ClusterCapacityLow` and the spare count cover those. Keep its retention (15 days by default) longer than
7 days. In the Prometheus UI: `minerva:project_capacity_days_to_full`,
`minerva:project_capacity_placeable:sum`, `minerva:project_reserved_growth:per_day`.

| Alert | What to do |
|---|---|
| `ClusterStandbyNeeded` (`reason="below_target"`) | Prepare a cluster, run its acceptance checks, `record-verification`, and leave it `STANDBY`. A check voided by a changed endpoint also lowers the count |
| `ClusterStandbyNeeded` (`reason="growth"`) | The same, before the days it names run out. With no spare when the room ends, `CreateProject` fails (`ResourceExhausted`) |
| `ClusterHardwareNeeded` | Order the machines for the cluster after the spares you have. Environments that need no procurement can silence it, or set `hardwareLeadDays` equal to `standbyLeadDays` |
| `ClusterAutoActivated` | Nothing failed: a spare is now `ACTIVE`, and the alert clears after an hour. Run the checks under "After activating a new cluster" on its first Project, and prepare the next spare if `ClusterStandbyNeeded` follows |
| `ClusterActivationNeeded` | The `ACTIVE` clusters have been short of room for 10 minutes. In `clusters list`: with a usable spare (`STANDBY`, verified, room under its placement lines) and automatic activation on, project-admin's log says why the switch fails; with automatic activation off, `activate` it. With no usable spare, prepare one or check why it is not (a voided check, a placement line of 0) |
| `ClusterCapacityLow` | Activate a spare now (`activate <id>`) if none was activated for you. With none, existing Projects keep growing up to their capacity lines while new Projects fail. Raise a placement line (`set-limits`) only after checking the cluster has real room |
| `ClusterCapacityMetricsMissing` | project-admin is down, not scraped (`up{job="project-admin"}`), or cannot read its database (its log has the OTel callback error). No capacity alert can fire meanwhile. A stopped Prometheus shows as the missing Watchdog heartbeat instead |
| `ClusterPodsUnschedulable` | `kubectl get pods -A --field-selector=status.phase=Pending` and the events say why. If it is room: add a node where you can ("Adding a node" below). A node autoscaler at its maximum also shows only here. If no node can be added, drain the cluster (below). One Pod with an unsatisfiable request or selector also fires it: fix the Pod |
| `ClusterPodCountNearLimit` | Add a node ("Adding a node" below), or drain the cluster. The limit counts tainted and cordoned nodes too, so the real room can be smaller |
| `ClusterNodePoolAtMaximum` | Only where a Cluster Autoscaler runs (`clusterAutoscaler.enabled` in the `prometheus` chart; run the autoscaler with `--emit-per-nodegroup-metrics`). A node group has reached its maximum and Pods wait. Raise the group's maximum (for the `clusterapi` provider, the `cluster.x-k8s.io/cluster-api-autoscaler-node-group-max-size` annotation) if the hardware allows, or drain the cluster |
| `ClusterAutoscalerMetricsMissing` | The autoscaler is enabled in the chart but not scraped for 10 minutes: check its Pod and `clusterAutoscaler.target`. `ClusterNodePoolAtMaximum` cannot fire meanwhile |
| `PaasEtcdDatabaseNearQuota` | See "etcd capacity" below. If compaction and the quota do not bring it down, drain the cluster |

Draining (`minerva-operator clusters set-state <id> DRAINING`):

- **When:** a physical limit is reached or close and cannot be lifted soon (no node to add, etcd quota
  already at its maximum, the cluster is failing). It only stops new Projects. Projects already there keep
  reserving, so it does not by itself stop the cluster from filling further; lower its `capacity_units`
  (`set-limits`) as well if it must stop.
- **Check first** that another `ACTIVE` cluster has room, or that a spare is ready to activate;
  otherwise draining makes `CreateProject` fail.
- **Back to `ACTIVE`:** once the alert has resolved because the limit was lifted (not because Pods were
  deleted meanwhile), and the acceptance check is still current. Run the check again after replacing nodes
  or upgrading components. Placement is fill-first in registration order, so a reactivated earlier cluster
  takes new Projects before a later one.

Where the physical rules cannot see:

- `PaasEtcdDatabaseNearQuota` needs `etcd.enabled=true` and a reachable metrics endpoint
  (`etcd.target`). It is off by default. A k3s server without `--cluster-init` stores its data in SQLite
  and has no etcd metrics, so watch the server's disk there instead.
- There is no "node pool at maximum" alert: nothing exports it without a node autoscaler.

Delivery: every cluster needs its own Secret `monitoring/alertmanager-webhook`. A workload-only cluster
sets `clusterID: <its id>`, `platformAlerts.enabled: false` and `alertmanager.bridge.enabled: false`
in its `prometheus` values (`deploy/infra/vultr/wire/lib.sh` and the Kind `clusters/wl2/` do). Without
`platformAlerts.enabled: false`, `ClusterCapacityMetricsMissing` and `MeteringCollectionMetricsMissing`
fire there for good; without `clusterID`, its alerts claim to be `default`.


#### Tenants calling their own cluster's public URLs (SEC-018)

With Cilium's defaults no `ipBlock` rule matches the cluster's own nodes. Where a public address
sits on a node (no external load balancer or NAT in front), tenant Pods therefore cannot call what
their own cluster publishes, `egressPortLimits` or not. Off by default; to allow it, set on the
`workload-rbac` release of that cluster:

```yaml
tenantPublicIngress:
  enabled: true
  traefikNamespace: traefik # where that cluster's Traefik runs
```

**This opens TCP 80 and 443 of every node of the cluster to its tenant Pods**, private addresses,
control plane nodes and nodes missing from `publicAddresses` included. It also lets them connect to
the Traefik Pods' ports 9443 and 9080 directly. Enable it only after checking, on **each** node,
that nothing but the public ingress listens on 80 or 443:

- `ss -ltnp '( sport = :80 or sport = :443 )'` on the node shows host processes and `hostNetwork`
  Pods. Do not expect `hostPort` Pods to show there with Cilium; list them with
  `kubectl get pods -A -o jsonpath='{range .items[*]}{.metadata.namespace}/{.metadata.name} {.spec.containers[*].ports[*].hostPort}{"\n"}{end}'`.
  Check Services of type `NodePort` or `LoadBalancer` too.
- **Do not enable it where the kube-apiserver listens on 443.**
- A cloud firewall that limits who may reach 80 and 443 from outside should be assumed not to apply
  to this traffic (not verified).

Where to put the value: a joined workload cluster, `<valuesDir>/<ID>/values/workload-rbac.yaml`,
then run `join` for it again (not tried for this value; it is a whole join, see "Adding a node"
step 2) or upgrade that release alone with the same value layers. A Platform that also runs
workloads, `<valuesDir>/platform/values/workload-rbac.yaml` and upgrade the release. Do not put it
in `base/` or `shared/`: every cluster would get it. To turn it off, set `enabled: false` and apply
again; the policy is removed with the release's next upgrade.

Check: `kubectl get ciliumclusterwidenetworkpolicy tenant-public-ingress-egress` is `Valid`, then
call a public URL of an app on the same cluster from a tenant Pod, from more than one node if the
cluster has several. Verified on Kind with a temporary `hostPort` on Traefik; node addresses that
are public, NodePort, a load balancer on the node's address and IPv6 were not tried.

#### Trusted proxies on the web entryPoint

This applies to a Platform that also runs tenant workloads (`defaultRunsWorkloads: true`) and sits
behind an HTTP proxy, so that its `traefik` values set
`traefik.ports.web.forwardedHeaders.trustedIPs`.

**Keep every address a tenant Pod can connect from out of `trustedIPs`**: the Pod CIDR, and any
wider range that contains it, IPv6 included. Tenant Pods connect to Traefik's port 8000 directly
(`allow-egress-minerva-gateway`). With their addresses trusted and `webClientIPDepth` at 1 or
more, a tenant picks the address the per-address rate limits count (login, registry, S3,
webhooks, Workload Identity exchange):

- a new `X-Forwarded-For` on every request is never limited;
- another client's address, sent fast enough, gets that client refused.

Seen on Kind on 2026-12-01, on the login route. **Nothing checks this setting**, neither the
chart nor `clusters join`.

List each proxy's own address as a single address (`/32`, `/128`), as Traefik sees it. Where
Traefik sees a proxy as its node's `cilium_host` address, which is inside the Pod CIDR
(`kubectl get ciliumnode -o yaml`, type `CiliumInternalIP`), list that one address for each such
node, and check the list again whenever a node is added or replaced. **Check on your cluster
first** that a tenant Pod connecting to Traefik through a node's address or a `hostPort` does not
arrive from `cilium_host`: if it does, trusting that address lets the tenant forge again. This was
not checked. A proxy missing from the list puts all its clients in one bucket. On Kind, trusting one such address stopped the forging
from a tenant Pod; clients behind a real proxy were not tried with that setting, nor was any of
this on real k3s with a proxy.

The values of the OCI test environment trust the whole Pod CIDR (`deploy/infra/vultr/wire/lib.sh`).
That Platform runs no tenant workloads (ADR-0145); do not copy the range to one that does.

#### Adding a node to a workload cluster (ADR-0146)

For an installation whose node count you change by hand. minerva does not add nodes, and nothing in
it has to be told about a node except a new public address (step 2). The capacity lines count units,
not machines, so they stay as they are. The `join` re-runs below have not been tried with a changed
address on any real cluster (unit tests cover a workload cluster's address, not a Platform one).
If no node can be added, drain the cluster ("Draining" above). Removing or replacing a node is not
covered.

1. **Prepare the machine.** The same architecture as the cluster (ADR-0144), and what its first
   nodes have: Cilium's prerequisites, gVisor's `runsc` registered in containerd under the handler
   `runsc` (ADR-0070), and room for the log collector and the other DaemonSets. Neither the
   `gvisor` RuntimeClass nor the Pods that use it (Applications, Functions, Jobs, Builds) select
   nodes, so **such a Pod placed on a node without `runsc` cannot start**. On `distribution: existing` the node setup is yours (design 6.5),
   including the access to private images (a registry mirror or pull token if you use one) and the
   kubelet credential provider for the Platform registry; a missing one shows up later as
   `ImagePullBackOff` with 401. A new **control plane** node also needs the apiserver
   authentication configuration that trusts the Platform's issuer for this cluster's audience.
   On `distribution: k3s`, `join` does those last three itself; `runsc` is still yours.
   **The order differs there:** join the node and cordon it first (step 4, before its check), add
   it to `nodes` with its `role`, then run `join` again as in step 2, even when no address is
   new. join refuses while the list and the cluster's nodes differ in number. It restarts k3s on
   the new node (and on others only if their files differ). Then run the check of step 4 and
   uncordon.
2. **Public address.** Every orchestrator limits what its tenants reach on the public addresses of
   all clusters' nodes (SEC-018). Nothing finds these addresses or notices a new one. If the node
   adds none (it has no public address, or is reached through one already listed), skip this step.
   Otherwise apply the new limits **before the node joins** when you know the address in advance.
   If you only learn it afterwards, then until the limits are applied, tenants of the other
   clusters can reach every port on it that the network lets their nodes reach. Tenant traffic
   leaves with its node's address, so a rule for the nodes admits their tenants too: open nothing on
   the new address but 80 and 443 (and 4222 on a Platform node) before then, and do not send the
   other clusters' connections to it (the apiserver, port 8002).
   - **A workload cluster joined with `clusters join`:** add the address to `publicAddresses` in its
     config file and run `join` for **that** cluster again, with `--connected-config` for every
     other one ("The clusters joined before"). Do not edit `connection.yaml`: join writes it.
     This is a whole join, not only the limits: it applies every release of that cluster and the
     Platform step with the charts of `--repo` and the values directory, so keep both at what is
     installed. Do it while all of the cluster's nodes are `Ready` (preflight requires that), and
     let your network hook or rules allow the new node's connections to the Platform. The cluster
     keeps its state: the database owns it.
   - **A Platform node:** add the address to `publicAddresses` in
     `<valuesDir>/platform/connection.yaml` and to `platform.publicAddresses` in every cluster
     config file, then run `join` for one workload cluster in the same way. With
     `defaultRunsWorkloads: true` it updates the orchestrator of `default` too.
   - **No workload cluster, or a cluster wired by hand** (`join` refuses what it would change there):
     add the limit to `config.egressPortLimits` yourself in **every** orchestrator's values and
     apply them (`deploy/infra/vultr/wire/wire.sh values` takes one address per cluster). Before a
     later `clusters join` with the same values directory, remove the key from `<id>/values` and
     `<id>/bootstrap` (`platform/` for `default`; "The clusters joined before") and have the
     address in the `publicAddresses` that join reads, or join refuses to run.
   - `join` refuses to lift a running limit, on the cluster being joined, on the clusters joined
     before and on a `default` that runs workloads, so an address missing from a file stops the
     run ("The clusters joined before" says how to remove one for good).
3. **DNS and the load balancer.** If tenant traffic is to enter through the new node, add it to
   `*.<id>.apps.<domain>` or to the load balancer, only after step 4.
4. **Join the node and check it before it takes Pods.** Add it the way your distribution does, and
   cordon it as soon as it appears (`kubectl cordon <node>`; a Pod can be scheduled in between).
   Wait until it is `Ready` and its DaemonSet Pods are running
   (`kubectl get pods -A -o wide --field-selector spec.nodeName=<node>`). Then start a Pod under
   gVisor **on that node**. `spec.nodeName` skips the scheduler, so the cordon does not hold it
   back. Use any image with `dmesg` that the node can pull:

   ```sh
   kubectl -n default run gvisor-check --restart=Never --image=busybox:1.37 \
     --overrides='{"apiVersion":"v1","spec":{"nodeName":"<node>","runtimeClassName":"gvisor","automountServiceAccountToken":false}}' \
     --command -- dmesg
   kubectl -n default wait pod/gvisor-check --for=jsonpath='{.status.phase}'=Succeeded --timeout=90s
   kubectl -n default logs gvisor-check     # must start with "Starting gVisor..."
   kubectl -n default delete pod gvisor-check
   ```

   This shows that the node runs gVisor Pods, not that it can pull private images or that tenant
   isolation holds on it. A node without `runsc` fails this with
   `no runtime for "runsc" is configured`. For the Platform registry's credential provider, start a
   Pod on the node with an image reference in that registry that does not exist and read its pull
   error: `failed to fetch anonymous token` means the kubelet sent no credential, while
   `failed to fetch oauth token` means it sent one (which the registry then refuses for a
   ServiceAccount outside any Project). This is containerd 2.3's wording on the Kind stack, and
   it does not show that a tenant's pull succeeds. Then `kubectl uncordon <node>`.
5. **Check the cluster again.** Run `clusters verify -f <file> --probe-image <ref>`: a recorded pass
   does not notice a new node. Its `composition.nodes` sees only that every node is `Ready` and of
   the cluster's architecture, and its test Pods are not placed on every node, so it does not
   replace step 4. Then watch `ClusterPodsUnschedulable` and `ClusterPodCountNearLimit` resolve. If
   you drained the cluster for lack of room, see "Back to `ACTIVE`" above.
