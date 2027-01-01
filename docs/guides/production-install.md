# First production installation

The procedure for standing up a new minerva in [the configuration supported by the first release](../todo/first-release-criteria-todo.md) (D1). It is written for the people who install and operate it.

On 2026-12-26, on three machines in a real environment, we went from an empty state through installation, login, use of each service and stopping one node (R-04; [script](../todo/first-release-window-plan.md)). The `seaweedfs-meta` node-stop fix made after that window (R-28) has not been verified on three nodes (R-27). Remaining items are in the [TODO](../todo/first-release-criteria-todo.md).

- Release order and list of charts: [production-deployment-units.md](production-deployment-units.md)
- Recovery procedures: [incidents-and-recovery.md](runbook/incidents-and-recovery.md)
- Example production values: [`deploy/examples/platform/`](../../deploy/examples/platform/README.md)

## 1. Topology

One cluster that serves as both the Platform and the workload cluster. There are three nodes, all of them k3s `server` nodes (embedded etcd). The etcd quorum is two, so the cluster survives one node stopping.

The following three points were decided on 2026-12-24.

| Item | Decision | Reason |
|---|---|---|
| Storage | `local-path` for things that keep their own replicas, Longhorn (2 replicas) for things that exist only once | Table below |
| Entry points for users | Two load balancers (management and tenant) | Both use port 443, and TLS terminates in different places |
| kube-apiserver entry point | No dedicated entry point. Each node connects to itself (`127.0.0.1:6443`) | All three are `server` nodes, so every node has an apiserver. Operators connect to the address of any one of them |

### Storage

| What | StorageClass | When one node stops |
|---|---|---|
| `postgres`, `seaweedfs-meta`, SeaweedFS, `nats`, `nats-tenant`, ClickHouse and Keeper | `local-path` | Continues on the remaining replicas. The stopped node's share is missing until it returns |
| Prometheus, VictoriaLogs, Jaeger (if enabled), tenant Volumes, non-HA Databases | Longhorn (2 replicas) | Restarts on another node |

- `local-path` does not enforce capacity limits and cannot expand. Watch it with disk usage alerts.
- For Longhorn, capacity limits and expansion have been verified on Vultr with k3s v1.37 and version 1.13.1 ([results](../spikes/volume-rwx-spike-results.md)). Behavior when a node stops is checked in R-04.

### Entry points

| Entry point | Names | Destination | TLS |
|---|---|---|---|
| Management | `console`, `api`, `hydra`, `registry`, `mcp` and `s3` under `.<domain>` | Traefik's `web` (8000) | **Terminated at the load balancer.** `web` receives plaintext |
| Tenant | `*.apps.<domain>` and custom domains | Traefik's `apps` (443) and `appshttp` (80) | Passed through. Traefik terminates it |

- `web` is plaintext, so make sure port 8000 is reachable only from the load balancer. The chart refuses to render until you set `webTLS.terminatedUpstream: true`.
- List only the load balancer addresses in `traefik.ports.web.forwardedHeaders.trustedIPs`. Tenant Pods also run in this cluster, so listing Pod or node ranges would let tenants spoof the source. Set `webClientIPDepth` as well.
- If tenant NATS is to be used from outside the cluster, also open port 4222 as passthrough. Do not open port 8002 until you add a workload cluster.
- Do not expose `internal` (8001, the operator API). Use it with `kubectl port-forward`.

## 2. What you need

- Three Ubuntu 24.04 servers that can reach each other and have synchronized clocks
- A domain, and a DNS API token for DNS-01
- A container registry, into which you put images you built yourself (minerva does not distribute images)
- S3-compatible storage outside the cluster. **In a separate account, with object lock enabled.** Three buckets: for Postgres, for etcd and for replication. With AWS S3, [`aws.sh`](../../deploy/infra/backup-buckets/aws.sh) creates the buckets and keys with narrowed permissions
- An OAuth client for login (Google or GitHub). The callback is `https://console.<domain>/iam/login/callback`
- A Discord or Slack webhook that receives alerts
- A certificate to put on the management load balancer, covering all six management names in chapter 1. You need it before the cluster exists, so obtain it with DNS-01 from your workstation ([example](../../deploy/infra/vultr-ha/README.md)). **It is not renewed automatically.** Obtain a new one and replace it before it expires
- A place to keep keys that depends on neither the cluster nor your workstation (chapter 3)

Scan images for vulnerabilities before pushing them, and pin them by digest ([procedure](production-deployment-units.md), section 1.6).

## 3. Keeping the keys

**If you lose the keys listed here, you cannot restore even with backups.** Put a copy outside the cluster as soon as each is created, and update it every time it changes. Keep one previous generation too.

### 3.1 Needed first

When the whole cluster is lost, these are needed before anything else. Never let them exist only inside the cluster.

| Key | Location | If lost |
|---|---|---|
| k3s server token | `/var/lib/rancher/k3s/server/token` on each node | etcd snapshots cannot be used. The Secret encryption key inside a snapshot is also protected by this token ([k3s documentation](https://docs.k3s.io/cli/etcd-snapshot)) |
| Passphrase of etcd snapshots | `ENCRYPTION_KEY` of `kube-system/etcd-snapshot-destination` | etcd snapshots cannot be read |
| Replication passphrase | `ENCRYPTION_KEY` of `paas-storage/backup-replicator-destination` | Replicas of tenant DB backups and audit archives cannot be read |
| Keys of the external buckets | The two above, plus `postgres/postgres-backup-credentials` and `paas-storage/seaweedfs-meta-backup-credentials` | Backups are unreachable (can be recreated on the provider side) |

### 3.2 Restored from etcd too, but keep copies

Restoring etcd brings these back as Secrets. Keep copies in case etcd cannot be restored.

| Key | Location | If lost |
|---|---|---|
| Encryption key of `iam-admin` | `iam/iam-admin-master-key` | Credentials of registered login IdPs cannot be decrypted |
| Encryption key of `secret-admin` | `secret/secret-admin-master-key` | **All tenants' Secret values are lost** |
| Encryption key of `ai-admin` | `ai/ai-admin-master-key` | Registered AI API keys cannot be decrypted |
| Encryption key of notification destinations | `notification/notification-destination-master-key` | Registered webhook URLs cannot be decrypted |
| Hydra system secret | `hydra/hydra-system` | Keys and sessions stored by Hydra cannot be read |
| NATS operator keys | `pubsub/operator`, `pubsub/operator-identity`. Copies are `bootstrap/nats-operator.json` and `nats-operator-identity.json` in the state directory | Tenant NATS accounts cannot be issued |
| Audit archive signing key | `audit/audit-archive-signing-key` | New archives cannot be signed. Losing the public key means old archives cannot be verified |
| Registry token signing key | `registry/registry-token-key` | Issued tokens become invalid (can be recreated) |

If you built with `deploy/infra/vultr-ha`, also keep copies of the load balancer certificate and key (`tls/` in the state directory), and of the Tofu state and variables. The certificate can be recreated, but without it neither `tofu plan` nor `tofu destroy` works. Without the state, Tofu does not know what was created.

For the NATS operator keys, `prereqs` makes the copies, and restores from them on a cluster that has no keys. If you replace the signing key under a different name ([procedure](runbook/managed-services.md)), add the copy of the new Secret yourself.

The same values also remain in the state directory on your workstation. Decide what to do with them after storing the copies (delete or encrypt).

## 4. Procedure

### 4.1 Nodes and cluster

`wire.sh install-servers` installs k3s with embedded etcd, Cilium and gVisor on the three machines, one at a time. The first starts the cluster, and the second and third join it. The settings are in [`pkg/k3snode`](../../pkg/k3snode/servers.go).

Prepare the following:

- On your workstation, install the tools pinned in `mise.toml` (`mise install` at the repository root). Run the later commands inside the repository too; outside it, a different version of `helm` or `helmfile` may be used
- SSH access to the three machines as a user that can use `sudo`
- Between the three machines, allow etcd (2379, 2380), apiserver (6443), kubelet (10250), Cilium VXLAN (UDP 8472), WireGuard (UDP 51871) and health checks (4240). Make none of them reachable from outside the cluster (open 6443 to operators only). Also check that a firewall inside the servers (such as `ufw`) is not blocking them
- `/var/lib/rancher/k3s/server/db` must be on a disk with fast synchronous writes (SSD). In an environment where one synchronous write took 18 ms, etcd lagged and k3s repeatedly restarted the whole process (2026-12-24, a local rehearsal)
- A file listing the servers. Its format is at the top of [`servers.sh`](../../deploy/infra/vultr/wire/servers.sh). Use for `private_ip` an address reachable from the other two

- If `multipathd` is running, stop it or exclude Longhorn volumes from it ([Longhorn documentation](https://longhorn.io/kb/troubleshooting-volume-with-multipath/)). It can be running by default on Ubuntu Server
- Point the DNS name `api-platform.<domain>` at the address of one server reachable by operators. If that server stops, repoint it to another

```sh
export MINERVA_MC_OUTPUTS=<list of servers>
export MINERVA_MC_STATE=<directory for keys, readable only by you>
deploy/infra/vultr/wire/wire.sh install-servers
```

On a freshly created Ubuntu, the automatic updater (`unattended-upgrades`) may be using `apt`, and you may see `Waiting for cache lock`. It proceeds if you wait.

If it stops partway, fix the cause and run it again. It does not touch running servers. If even one node does not respond, or has data but k3s is not running, it stops without changing anything.

**To replace a node** (including when a disk is lost), follow section 6.1.

**If you lost all three**, do not run this command as it is. It would create a different, empty cluster. Restore from a snapshot (`install-servers --from-snapshot`; "Restoring etcd on k3s" in the [Runbook](runbook/application-execution.md)).

Once it is up, check it.

```sh
kubectl get nodes                       # all three Ready, with control-plane and etcd roles
sudo k3s secrets-encrypt status         # on each node: enabled, and the hashes of all three match
kubectl get runtimeclass gvisor
```

At this point, put a copy of `$MINERVA_MC_STATE/server-token` in your key storage (3.1).

### 4.2 Registry authentication and values

```sh
export MINERVA_IMAGE_REGISTRY=<where you keep your images>      # e.g. ghcr.io/<owner>/minerva
export MINERVA_IMAGE_TAG=<tag>
export MINERVA_BACKUP_ENDPOINT=<URL of the S3 outside the cluster>
export MINERVA_BACKUP_REGION=<its region>                       # required on AWS, e.g. ap-northeast-1
export MINERVA_BACKUP_BUCKET=<replication destination for tenant data>
export MINERVA_POSTGRES_BACKUP_BUCKET=<bucket for Postgres>
deploy/infra/vultr/wire/wire.sh pre-helm                    # kubeconfig, image authentication, values
deploy/infra/vultr/wire/wire.sh pull-credentials platform   # authentication for tenant images
```

Both restart k3s on the three machines one at a time. Put the token that reads images in `~/.config/minerva/ghcr-pull.token`.

The values are generated in `$MINERVA_MC_STATE/work`. [`combined.sh`](../../deploy/infra/vultr/wire/combined.sh) removes the single-node settings from the development stack values and layers on the [production examples](../../deploy/examples/platform/README.md) and the values specific to this topology. Do not edit them by hand; to change something, edit `combined.sh` or the examples and regenerate.

- In `load_balancers` of the server list, write the source addresses the load balancers use when connecting to nodes. Ranges that include Pods or nodes are rejected at generation time. Check the address that actually reaches the node with `tcpdump`. Check again if you recreate a load balancer
- Enable PROXY protocol on the tenant load balancer. Without it, every user address seen by tenant apps is the load balancer's
- Load balancer targets: management forwards 443 to 8000 on each node; tenant forwards 443 to 443 and 80 to 80
- `config-admin` is told that encryption of Secrets at rest has been verified. Always look at `secrets-encrypt status` in 4.1

### 4.3 Foundation, Secrets, SeaweedFS

For each external bucket, prepare a file with two lines, `ACCESS_KEY_ID=` and `ACCESS_SECRET_KEY=`.

| File (default location) | Used by |
|---|---|
| `~/.config/minerva/postgres-backup.env` | The Platform's Postgres and `seaweedfs-meta` |
| `~/.config/minerva/etcd-backup.env` | etcd snapshots |
| `~/.config/minerva/backup-destination.env` | Replication of tenant data. Use a key that can only read, list and write this bucket, and cannot delete |

```sh
export MINERVA_ACME_EMAIL=<contact address>
deploy/infra/vultr/wire/wire.sh prereqs platform
```

If there is a `.env` at the root of the repository where you run this command, its `ALERTMANAGER_WEBHOOK_URL` (alert destination), `ALERTMANAGER_HEARTBEAT_URL` (the external monitor of 4.7) and login provider settings are used. Do not use it for production with a development `.env` left in place. The login provider can also be written in `$MINERVA_MC_STATE/bootstrap/login.env` ([RUNBOOK](RUNBOOK.md)).

The token from 4.2 is used for all images pulled from the same host (for example `ghcr.io`). If the token is invalid, even public images (such as CloudNativePG) fail with `403`, and it stops here.

If anything is missing, it lists everything and stops before installing anything. It installs, in order, cert-manager, Longhorn, CloudNativePG, `seaweedfs-meta`, SeaweedFS, Secrets, certificates and Knative. If it stops partway, fix the problem and run it again.

When it finishes, put a copy of `$MINERVA_MC_STATE/bootstrap` in your key storage (chapter 3).

### 4.4 The remaining releases

```sh
eval "$(deploy/infra/vultr/wire/wire.sh env platform)"
helmfile -f deploy/helmfile/helmfile.yaml.gotmpl sync
```

Close ports 80, 443 and 8000 on each node's public address with a firewall so that they are unreachable except from the load balancers.

`zot`, `build-controller` and `database-backup-credentials` do not become Ready until 4.5 is done. helmfile does not wait for these three.

### 4.5 First operator and service registration

Use a CLI of the same version as what you install (from the repository: `go build -o <location> ./cli/cmd/minerva ./cli-operator/cmd/minerva-operator`). An old CLI does not match APIs that have changed.

The operator API is not exposed, so keep a `port-forward` open while you proceed. Reopen it if Traefik restarts.

```sh
kubectl -n traefik port-forward svc/traefik-internal 8001:8001 &
minerva-operator config profiles create prod --url https://console.<domain>
minerva-operator auth login --profile prod
```

Then register the trusted ServiceAccounts of each service. helmfile is applied once more with the registered values, which also installs replication of tenant data (`backup-replicator`).

```sh
MINERVA_OPERATOR_PROFILE=prod deploy/infra/vultr/wire/wire.sh bootstrap
```

### 4.6 Backups

`backup-replicator` is installed in 4.5. `etcd-snapshot` is not in helmfile, so install it by hand.

```sh
helm upgrade --install etcd-snapshot deploy/helm/etcd-snapshot -n kube-system -f <etcd-snapshot.yaml>
```

Copy [`etcd-snapshot.yaml`](../../deploy/examples/platform/etcd-snapshot.yaml) for the values and rewrite the destination. The settings for k3s (certificate locations and names, node labels) are in the example. The chart's defaults are for kubeadm, so it does not work on k3s without the example.

k3s also has its own snapshot-to-S3 feature, but the official documentation does not mention client-side encryption and recommends server-side encryption. In the ADR-0137 design, the chart encrypts before sending.

Run each Job once by hand and check that the data arrived in the external bucket. **Also check the first base backups of `postgres` and `seaweedfs-meta`** (`kubectl get backups.postgresql.cnpg.io -A`). If one fails, it is not retried until the next daily run.

```sh
kubectl -n kube-system create job --from=cronjob/etcd-snapshot etcd-snapshot-first
kubectl -n kube-system wait --for=condition=complete job/etcd-snapshot-first --timeout=5m
```

How to restore is in "Restoring etcd on k3s" in the [Runbook](runbook/application-execution.md).

### 4.7 Monitoring

1. Use the `prometheus.yaml` example. The Secret for the alert destination (`monitoring/alertmanager-webhook`) is created by `prereqs` in 4.3
2. In a monitoring service outside the cluster, create a monitor that "notifies you when the HTTP POST sent at a fixed interval stops". The service is [Healthchecks.io](https://healthchecks.io/) (decided 2026-12-25, R-11). Use a period of 5 minutes and a grace time of 10-15 minutes. Write its URL into `ALERTMANAGER_HEARTBEAT_URL` before running `prereqs` of 4.3. If you do not, a placeholder URL is used and `AlertmanagerNotificationsFailing` appears on the Prometheus alerts page
3. Stop Prometheus and check that the notification arrives from that monitor ("Alerting and escalation" in the [RUNBOOK](RUNBOOK.md))
4. Watch `https://console.<domain>/` from [UptimeRobot](https://uptimerobot.com/) (R-12). Use email notifications for both services

### 4.8 Operator UI

Do not put `operator-console` on a public entry point. **Undecided:** where it is placed and how it is routed (IMP-68). Until then, use the `minerva-operator` CLI.

## 5. Checks before you start using it

- [ ] You can retrieve the copies of chapter 3 without relying on either the cluster or your workstation
- [ ] Pods of replicated StatefulSets and Postgres are on separate nodes (`kubectl get pods -A -o wide`)
- [ ] `tenant-isolation-check` passes (generate the values with `wire.sh isolation-values platform ...`)
- [ ] A Pod in a non-permitted Namespace reaches nothing beyond the list in [5.1](#51-what-an-unrestricted-pod-may-reach)
- [ ] From outside, ports 8000, 8001 and 6443 are unreachable without going through a load balancer
- [ ] Logged in as a user, you can publish an Application, create a Database and write to a Bucket
- [ ] Each of Postgres, `seaweedfs-meta`, etcd and replication has a new backup in the external bucket
- [ ] Alerts reach both chat and operator notifications
- [ ] With one node stopped, the operations above still work or recover automatically

### 5.1 What an unrestricted Pod may reach

Tenant Pods are stopped by the Environment's NetworkPolicy. This section is about Pods in other Namespaces (such as ones an operator created). Anything without authentication that would be harmful to reach is closed with NetworkPolicy. The following are deliberately left open. If you reach something not in this list, suspect a configuration error.

| Reachable | Why it is left open |
|---|---|
| DNS (`kube-dns`), Kubernetes API, `metrics-server` | Basic cluster functions. All but DNS require authentication |
| Traefik ports 80, 443, 4222 and 8000, `hydra-public` | Public entry points. Also reachable from the internet; authentication happens behind them |
| Traefik port 8002 | Entry point for workload clusters. Each route has authentication (token, mTLS, signature). Only public key distribution has none. If the peers are known, narrow it with `networkPolicy.workloadFrom` |
| Admission webhooks (cert-manager, CloudNativePG, Longhorn port 9502, Knative) | The caller, kube-apiserver, comes from node addresses, so it cannot be selected by Pod criteria. Closing it wrongly stops writes across the whole cluster |
| `barman-cloud` (port 9090) | Verifies the peer with mTLS |
| `k8s-oidc-proxy` | Returns only public keys |
| cert-manager metrics (port 9402), `kube-dns` metrics (port 9153) | Only certificate names and counts; no tenant data |
| `hubble-peer`, `cilium-envoy` | Run on the host network, so NetworkPolicy does not apply |

Connecting directly to a Pod IP, not through a Service, also reaches the following. All are read-only and cannot change settings or data (checked on 2026-12-26 on all declared ports of all Pods).

| Directly reachable Pod port | Contents |
|---|---|
| Metrics of `orchestrator`, `routing-controller`, `iam-nodeagent`, `function-trigger-dispatcher`, `cloudnative-pg` and Longhorn's `csi-*` | Counts and durations. The four checked (`orchestrator`, `routing-controller`, `iam-nodeagent`, `function-trigger-dispatcher`) contained no tenant IDs |
| `flagger` (port 8080) | Metrics and Go diagnostics (`pprof`) |
| `log-collector` (port 2020) | Fluent Bit version and processing counts. No log contents |
| Liveness checks of `database-backup-credentials`, cert-manager and `longhorn-csi-plugin` | Just `ok` |

The `build-controller` (port 9092) metrics exposed Project IDs and build durations, so they were closed after this check. They are reachable only from the `monitoring` Namespace (checked on Kind on 2026-12-26: unreachable from other Namespaces and from Pods in the same `build` Namespace, while Prometheus kept scraping).

Open the UIs of closed components with `port-forward`. NetworkPolicy does not stop `port-forward`.

```sh
kubectl -n longhorn-system port-forward svc/longhorn-frontend 8090:80    # Longhorn
kubectl -n monitoring port-forward svc/jaeger 16686:16686                # Jaeger (only when tracing is enabled)
```

### 5.2 Tracing (off by default)

Jaeger and `otel-collector` are installed only for investigations ([ADR-0186](../adr/0186-tracing-is-off-by-default-in-production.md)). To enable them, regenerate the values and apply.

```sh
MINERVA_TRACING=1 deploy/infra/vultr/wire/wire.sh values
eval "$(deploy/infra/vultr/wire/wire.sh env platform)"
helmfile -f deploy/helmfile/helmfile.yaml.gotmpl sync
```

- The destination of each service changes, so service Pods are rolled both when enabling and when reverting.
- To revert, run the same three commands without `MINERVA_TRACING`. Jaeger and its records are removed. **When you regenerate `values` for any other reason, tracing is also turned off again unless you set it.**
- If you use helmfile directly without `wire.sh`, besides `MINERVA_TRACING` you must also set each service's `otlpEndpoint` and Traefik's `traefik.tracing.otlp.enabled` yourself.

## 6. Node maintenance

**Always one node at a time.** StatefulSets that hold data have nothing that limits how many stop at once (no PodDisruptionBudget). Stopping two in a row loses both replicas or drops below quorum.

1. Check that everything is healthy. Do not start if anything is missing.

   ```sh
   kubectl get nodes
   kubectl get clusters.postgresql.cnpg.io -A       # READY equals INSTANCES
   kubectl get statefulsets -A                      # READY is complete
   ```

2. `kubectl drain <node> --ignore-daemonsets --delete-emptydir-data`. `local-path` Pods do not move to other nodes and become `Pending`. This is expected.
3. Do the maintenance, then `kubectl uncordon <node>`.
4. Repeat the check of step 1. For SeaweedFS, the Pod coming back is not enough. If a disk was lost, data is not re-replicated automatically, so follow "losing a volume server" in the [Runbook](runbook/incidents-and-recovery.md).
5. Move to the next node only after everything is complete.

### 6.1 Replacing a node

The procedure for losing one machine and replacing it with a new machine of the same name. It is the same for the first machine, and when the address changes. Before starting, check that the other two are healthy (step 1 above). **Do not use it if you lost two or more** ("Restoring etcd on k3s" in the [Runbook](runbook/application-execution.md)).

**Before starting, check that the SeaweedFS copies on the two remaining machines are correct** ("after a server lost its power" in the [Runbook](runbook/incidents-and-recovery.md)). A machine that lost power earlier may be silently holding a corrupted copy. If the correct copy exists only on the machine you are about to lose, it cannot be recovered after the replacement.

1. Prepare the new machine and regenerate the server list. On Vultr, the Tofu state must be updated first ("A replaced node" in the [procedure](../../deploy/infra/vultr-ha/README.md)).
2. Remove the old SSH host key. Even with the same address, a reinstalled machine has a different key. If the old one remains, the connection is refused and it stops with `does not answer`.

   ```sh
   ssh-keygen -R <address of the node> -f "$MINERVA_MC_STATE/known_hosts"
   ```

3. If the DNS name `api-platform.<domain>` pointed at the lost node, repoint it to a remaining one (by default it is the first machine). All later steps connect to the cluster by this name. Even if the address does not change, it does not answer until the replacement is done.
4. If the public address changed, **before adding the node to the cluster**, update the restriction on traffic from tenants to the new address. If skipped, the new node's public address is left out of this restriction (ports 80 and 443 only).

   ```sh
   deploy/infra/vultr/wire/wire.sh values
   eval "$(deploy/infra/vultr/wire/wire.sh env platform)"
   helmfile -f deploy/helmfile/helmfile.yaml.gotmpl -l name=orchestrator sync --skip-needs
   kubectl get networkpolicy -A -o yaml | grep -c '<new public address>/32'     # not 0
   ```

   `values` needs the same environment variables as 4.2.
5. Delete the old registration. This also removes it from the etcd members. Right after losing the first machine, it can take about a minute to complete.

   ```sh
   kubectl delete node <name>
   ```

6. Add the machine to the cluster and install image authentication. **`install-servers` does not install authentication.** The two commands below restart k3s only on nodes without authentication.

   ```sh
   deploy/infra/vultr/wire/wire.sh install-servers
   deploy/infra/vultr/wire/wire.sh registry-auth
   deploy/infra/vultr/wire/wire.sh pull-credentials platform
   ```

7. `local-path` volumes do not come back. Pods that were on the node wait for the vanished directory and do not start. For each store, confirm that the remaining two have replicas, then delete **only the PVCs and Pods that were on that node**. For SeaweedFS, then perform "losing a volume server" in the [Runbook](runbook/incidents-and-recovery.md).

   ```sh
   # PVCs bound to that node
   kubectl get pv -o json | jq -r --arg n <name> '.items[] | select(any(.spec.nodeAffinity.required.nodeSelectorTerms[]?.matchExpressions[]?; .values == [$n])) | .spec.claimRef | "\(.namespace) \(.name)"'
   ```

   The following two do not come back just by deleting the PVC and Pod.

   - **ClickHouse (audit log)**: the empty machine has no tables, and reinstalling does not create them (the record that they were applied is in Postgres). On the remaining machine, drop the old registration and create the table with the same definition. The contents are copied automatically.

     ```sh
     CH() { kubectl -n clickhouse exec "$1" -- clickhouse-client --multiquery -q "$2"; }
     ALIVE=clickhouse-1 EMPTY=clickhouse-0        # swap them in the opposite case
     CH $ALIVE "SYSTEM DROP REPLICA '$EMPTY' FROM TABLE audit.audit_events"
     CH $EMPTY "CREATE DATABASE IF NOT EXISTS audit"
     CH $EMPTY "$(CH $ALIVE 'SHOW CREATE TABLE audit.audit_events FORMAT TSVRaw')"
     CH $EMPTY "SYSTEM SYNC REPLICA audit.audit_events"
     CH $EMPTY "SELECT total_replicas, active_replicas, is_readonly FROM system.replicas"   # 2 2 0
     ```

   - **Longhorn**: it treats the empty disk as "a different disk from before" and does not use it (`DiskFilesystemChanged`). **After confirming that every volume has a healthy replica on another node**, remove the disk registration and add it again. You can also do this in the UI ([5.1](#51-what-an-unrestricted-pod-may-reach), Node -> Edit node and disks).

     ```sh
     LH="kubectl -n longhorn-system" NODE=n3
     DISK=$($LH get nodes.longhorn.io $NODE -o json | jq -r '.spec.disks|keys[0]')
     RESERVED=$($LH get nodes.longhorn.io $NODE -o json | jq -r '.spec.disks[].storageReserved')
     $LH patch nodes.longhorn.io $NODE --type merge -p "{\"spec\":{\"disks\":{\"$DISK\":{\"allowScheduling\":false}}}}"
     $LH get replicas.longhorn.io -o json | jq -r --arg n $NODE '.items[]|select(.spec.nodeID==$n)|.metadata.name' | xargs -r $LH delete replicas.longhorn.io
     $LH patch nodes.longhorn.io $NODE --type json -p "[{\"op\":\"remove\",\"path\":\"/spec/disks/$DISK\"}]"
     # If refused with "being syncing", wait a few seconds and retry
     $LH patch nodes.longhorn.io $NODE --type merge -p "{\"spec\":{\"disks\":{\"disk-$NODE\":{\"allowScheduling\":true,\"diskType\":\"filesystem\",\"path\":\"/var/lib/longhorn/\",\"storageReserved\":$RESERVED,\"tags\":[]}}}}"
     $LH get volumes.longhorn.io                    # all attached ones are healthy
     ```

8. Verify. `kubectl get nodes -o wide` shows all three `Ready` with the new address. The hashes of `sudo k3s secrets-encrypt status` match on every node. Also regenerate the values of the chapter 5 `tenant-isolation-check` with `wire.sh isolation-values` and make it pass.

**You do not need to fix the settings of the two remaining machines.** The old address of the vanished machine remains in `server:` of `/etc/rancher/k3s/config.yaml`. k3s tries this peer on every restart, but if it is unreachable it starts from its local data. You need to fix it only when you empty that node's etcd data and join it again (3A in the Runbook).

On 2026-12-25, on three disposable machines, we replaced the third and then the first machine, changing addresses. Both returned in about 3 minutes, and Service name traffic worked between all nodes. Restarting the two remaining machines with the old `server:` also took 9 seconds to come back (a value from a local network; in a real environment it can be longer by the time spent waiting for the unreachable peer). On 2026-12-26 we made the third real machine lose its disk and recovered it, keeping the same address, with only steps 2 and 5-8 (excluding the isolation check). Everything was complete in 5 minutes 31 seconds, with no data lost. Not observed: an address change on real machines (DNS in step 3, applying the NetworkPolicy in step 4).
