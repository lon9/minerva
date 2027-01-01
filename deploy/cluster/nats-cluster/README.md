# NATS cluster (Tenant NATS only)

Files for a Kubernetes cluster that holds nothing but the Tenant NATS (`deploy/helm/nats-tenant`).
Design: [tenant-nats-cluster-separation-design.md](../../../docs/design/tenant-nats-cluster-separation-design.md);
decision: ADR-0150; checklist: [tenant-nats-cluster-separation-implementation-todo.md](../../../docs/todo/tenant-nats-cluster-separation-implementation-todo.md).

1. Bootstrap the secrets from a machine that reaches both clusters (RUNBOOK, PubSub Service):
   `go run ./scripts/pubsub-dev-nats -production -kube-context <platform> -tenant-kube-context <nats cluster> ...`.
   The auth Secret lands here; the keys and `nats-system-creds` stay in the Platform.
2. Issue a certificate for `nats.<domain>` (cert-manager `Certificate`) into the `tls.secretName` Secret. NATS
   terminates TLS itself; clients connect with TLS first. The chart's reloader (`reloader.image`) makes a
   renewed certificate take effect without a restart.
3. Install `deploy/helm/nats-tenant` with `nats-tenant-values.yaml`. Narrow who may connect with
   `service.loadBalancerSourceRanges` (the load balancer) and `networkPolicy.clientFrom` (an `ipBlock` for
   the range the pods see). Only 4222 is published; 6222 and 8222 stay between the replicas.
4. Point `nats.<domain>` at the load balancer's address, and set pubsub-admin's `config.natsURL` and
   `config.publicNATSURL` to it. On the Platform, remove the Tenant NATS from Traefik with
   `--set traefik.ports.tenantnats.enabled=false` and do not install `nats-tenant` there.

5. Monitoring: set `metrics.image.*` on the `nats-tenant` release (the chart then runs
   `prometheus-nats-exporter` beside each server, annotated for scraping) and install
   `deploy/helm/prometheus` with `prometheus-values.yaml` in the `monitoring` namespace (with the same
   Alertmanager webhook Secret as the Platform). The Platform adds a `federations` entry to its own
   Prometheus values (`job: nats-cluster`, `target`: this Prometheus, `match`:
   `{__name__=~"gnatsd_.*|jetstream_.*"}`; select by name, because the `job` label of a scraped Pod is
   its `app` label, not `annotated-pods`). pubsub-admin's `$SYS` series
   (`minerva.pubsub.nats.storage.reserved_ratio`) keep coming from the Platform.

6. Tenant Environment Namespaces on a Platform whose egress denies the load balancer's address range
   need `PLATFORM_TENANT_NATS_CIDRS` (orchestrator chart `config.tenantNATSCIDRs`): each becomes an ipBlock
   on `allow-egress-tenant-nats` (port 4222 only). Also list the address in `config.tenantNATSAddrs`
   (`PLATFORM_TENANT_NATS_ADDRS`): the orchestrator then refuses to start when that IP lies inside the
   deny ranges and no `tenantNATSCIDRs` entry covers it, instead of silently cutting tenants off from
   PubSub. A public address needs neither.

`fromEntities` (Cilium) is deliberately not provided: a standard NetworkPolicy `ipBlock` is the production
path behind a load balancer. The kind spike needed `fromEntities: world` only because a NodePort arrives
as `world` after SNAT.
