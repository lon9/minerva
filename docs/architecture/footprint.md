# Measured footprint

Measurements backing the README's Design goals. All values come from a single-host dev stack, not a
production cluster, so treat them as an order-of-magnitude reference.

## Idle control plane (2026-12-31)

- **Environment**: `minerva-dev` kind cluster (1 control-plane node + 1 worker) on WSL2, 16 vCPU,
  16 GB host memory. One replica per service and no requests sent during the measurement. Measured
  about 6 hours after the host and cluster restarted, with about 1 GiB of host swap in use. The 10
  running tenant Pods (applications, databases and KV stores) are excluded from the totals; a
  scheduled Function that runs every 5 minutes was left active.
- **Method**: kubelet summary API (`/stats/summary`) on both nodes. Memory is the Pod working set;
  CPU is the average over a 60-second window from the cumulative CPU time. The stack has no
  metrics-server, so `kubectl top` is not available.
- **Reproduce**: with the Kind stack running (see `docs/CONTRIBUTING.md`), run
  `KUBECONFIG=$HOME/.local/state/minerva/dev-cluster/kubeconfig python3 -I scripts/measure-footprint.py`.
  It needs only a kubeconfig, no port-forward. Options: `--window <seconds>` (default 60),
  `--top <n>`, `--per-pod` for every Pod. Groups are derived from the directory names under `cmd/`,
  so new services are classified automatically. Repeated runs differ by less than a few percent (a
  second run with a 30-second window gave 1,601 MiB for the minerva services and 6,881 MiB in
  total).

| Group | Pods | Memory | CPU (cores) |
|---|---|---|---|
| minerva services (Go) | 37 | 1,602 MiB (average 43 MiB, largest 79 MiB) | 0.022 |
| Open-source components | 37 | 2,838 MiB | 0.141 |
| Kubernetes + Cilium | 13 | 2,423 MiB | 0.192 |
| **Total (excluding tenant workloads)** | **87** | **6,863 MiB** | **0.355** |

The open-source group is dominated by ClickHouse (562 MiB, plus 136 MiB for its keeper), SeaweedFS
(about 374 MiB across filer, volume and master), Postgres (271 MiB, plus the connection poolers) and
Prometheus (213 MiB). It also includes optional parts of the dev stack (Knative, Flagger, a dev DNS,
an ACME test server and an NFS server), so a minimal install is smaller. In the Kubernetes group,
kube-apiserver is the largest single Pod (948 MiB), followed by the two Cilium agents.

The 2026-12-20 measurement gave 87 Pods, 7,750 MiB and 0.333 cores. The lower memory figure is not
evidence of an improvement: this run was taken shortly after a restart, the working set does not
include swapped-out memory, and tracing was not installed.

## Other measurements

| Measurement | Value | Source |
|---|---|---|
| etcd per Application (1 Application + 10 Builds + 10 Releases + 3 config revisions) | about 79 KB (3.3 KB per object), measured with 2,000 Applications | [application-execution-implementation-todo.md](../todo/application-execution-implementation-todo.md) |
| Applications per cluster | 50,000 (provisional target; ceiling about 60,000) | [ADR-0097](../adr/0097-multi-cluster-workload-clusters-for-execution-platform-scale.md) |
| Smallest managed database plan (`db.nano`) | 53 MiB idle, about 107 MiB in use | [database-service-spike-results.md](../spikes/database-service-spike-results.md) |
| Telemetry instrumentation overhead | within 1% on p50/p99, about 7.8 MB memory | [observability-implementation-todo.md](../todo/observability-implementation-todo.md) |
| Workload authorization (cache hit / miss) | about 0.27 ms / 5.2 ms average | [application-execution-implementation-todo.md](../todo/application-execution-implementation-todo.md) |

## Not measured

Multi-node etcd replication load, write-rate limits, and Function counts above about 3,000 per
cluster have not been measured. The numbers above come from one host and do not guarantee behavior
on a production cluster.
