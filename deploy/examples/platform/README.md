# Platform values (production template)

Overrides for the Platform's stateful and single-instance releases. The chart defaults
stay small for development (ADR-0060 resource budget); the safe production values live here
(open question D-1, decided as "override, not default"). Pass each file with `-f` after the
chart's own values. Replace `REPLACE_ME` and `minerva.example` before use.

| File | Chart | What it changes |
|---|---|---|
| `postgres.yaml` | `postgres` | WAL archiving and daily base backup to an external bucket, storage, `max_connections` |
| `seaweedfs-meta.yaml` | `postgres` (a second release, in `paas-storage`, before `seaweedfs`) | the filer metadata store `seaweedfs.yaml` points at, backed up to an external bucket |
| `seaweedfs.yaml` | `seaweedfs` | 3 masters, 3 volume servers with `001`, never two on one node, 2 filers on a Postgres metadata store, S3 gateway |
| `replicated-stores.yaml` | `nats`, `nats-tenant`, `clickhouse` | replicas never share a node |
| `backup-replicator.yaml` | `backup-replicator` | daily encrypted copy of tenant DB backups (`sys-database-backups`) to an off-cluster bucket |
| `etcd-snapshot.yaml` | `etcd-snapshot` | hourly encrypted etcd snapshot to an off-cluster bucket; one release per cluster in `kube-system`. Set for k3s; the chart defaults are kubeadm's |
| `prometheus.yaml` | `prometheus` | alerts to a chat and to the Operators, backup freshness of both Postgres Clusters |
| `traefik.yaml` | `traefik` | 3 replicas and a PodDisruptionBudget |
| `controllers.yaml` | `routing-controller`, `storage-controller` | 2 replicas (leader election). orchestrator and build-controller: `workload-cluster/` |

`deploy/infra/vultr/wire/combined.sh` fills in the blanks and layers these files for the first release's
single cluster (`wire.sh values`). The order to install them in is in
[`docs/guides/production-install.md`](../../../docs/guides/production-install.md).

Not listed because the default is already redundant: the Postgres Pooler (on), 2 replicas of
`iam-authz`, `iam-admin`, `project-admin`, `routing-admin`, `storage-admin`, and the controllers'
disruption budget (rendered when replicas > 1).

`examples_test.go` renders each chart with its file.
