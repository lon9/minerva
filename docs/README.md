# Documentation index

The list of minerva documents. For each service, read the pair "design document → implementation TODO". Names follow `<service>-design.md` and `<service>-implementation-todo.md`. User-facing guides are in English; design documents, ADRs, TODOs and spikes are mostly in Japanese.

| Directory | Role |
|---|---|
| [architecture/](architecture/) | Overall and cross-cutting design (control plane, cluster topology, scalability, footprint) |
| [design/](design/) | Design documents per service and feature |
| [todo/](todo/) | Implementation TODOs (checklists by phase; the source of truth for progress) |
| [spikes/](spikes/) | Spike plans and results, capacity plans |
| [guides/](guides/) | Operation and usage guides, references |
| [adr/](adr/README.md) | Architecture Decision Records (history of decisions) |
| [examples/](examples/) | Sample manifests for `minerva apply` |
| [assets/](assets/) | Logo and banner |

At the top level: [CONTRIBUTING.md](CONTRIBUTING.md) (contributing, DCO, running locally), [oss-license-audit.md](oss-license-audit.md) (OSS license audit).

## architecture

| File | Contents |
|---|---|
| [cluster-topology-design](architecture/cluster-topology-design.md) | Cluster topology design (single cluster / multiple clusters) |
| [control-plane-architecture](architecture/control-plane-architecture.md) | Control plane architecture design |
| [footprint](architecture/footprint.md) | Measured footprint |
| [scalability-design](architecture/scalability-design.md) | Scalability design (all services) |

## guides

| File | Contents |
|---|---|
| [RUNBOOK](guides/RUNBOOK.md) | Runbook (starting and stopping the local stack, health checks, common problems, and an index from section names to detail files). Details are split by service area in [guides/runbook/](guides/runbook/) |
| [mcp-guide](guides/mcp-guide.md) | Using minerva via MCP |
| [operator-cli-guide](guides/operator-cli-guide.md) | Using the Operator CLI |
| [vultr-test-env-runbook](guides/vultr-test-env-runbook.md) | Runbook for the Vultr multi-cluster test environment (includes the OCI record) |
| [production-deployment-units](guides/production-deployment-units.md) | Deployment units of the first release (migration Jobs, helmfile, CRD version) and switchover checklist |
| [production-install](guides/production-install.md) | First production installation (3-node k3s, keeping keys, node maintenance) |
| [real-env-benchmark-runbook](guides/real-env-benchmark-runbook.md) | Real-environment benchmark procedure (measure everything in one session; in Japanese) |
| [rpc-reference](guides/rpc-reference.md) | RPC reference (authentication, authorization and CLI/SDK/MCP implementation status) |
| [sdk-python](guides/sdk-python.md) | Notes for Python SDK developers (in Japanese) |
| [sdk-typescript](guides/sdk-typescript.md) | Notes for TypeScript SDK developers (in Japanese) |

## design

| File | Contents |
|---|---|
| [agent-orchestrator-design](design/agent-orchestrator-design.md) | Agent orchestrator design (draft: minimal version and a proposed always-on configuration) |
| [agent-platform-design](design/agent-platform-design.md) | Platform for agents: design |
| [agent-platform-use-cases](design/agent-platform-use-cases.md) | Platform for agents: use cases |
| [ai-service-design](design/ai-service-design.md) | AI Service design (`ai-admin`) |
| [application-execution-design](design/application-execution-design.md) | Application execution platform design (Application / Build / Release / Orchestrator) |
| [audit-log-design](design/audit-log-design.md) | Audit Log Service design |
| [kv-service-design](design/kv-service-design.md) | KV Service design (`kv-admin` + Valkey) |
| [workspace-design](design/workspace-design.md) | Design of agent workplaces (`workspace-admin` + gVisor Pods) |
| [cli-sdk-design](design/cli-sdk-design.md) | CLI / SDK design |
| [cluster-autoscaling-design](design/cluster-autoscaling-design.md) | Design of workload cluster autoscaling and creation |
| [cluster-autoscaling-create-and-join-design](design/cluster-autoscaling-create-and-join-design.md) | Workload cluster autoscaling and creation: chapter 6, creation and connection (except 6.3 `join`) |
| [cluster-autoscaling-join-design](design/cluster-autoscaling-join-design.md) | Workload cluster autoscaling and creation: 6.3 steps of `join` |
| [container-registry-design](design/container-registry-design.md) | Container Registry design (`registry-admin` + zot) |
| [database-service-design](design/database-service-design.md) | Database Service design (`database-admin`) |
| [docs-portal-design](design/docs-portal-design.md) | Documentation portal design |
| [function-design](design/function-design.md) | FaaS (Function) design |
| [iam-service-design](design/iam-service-design.md) | IAM Service design |
| [kind-stack-design](design/kind-stack-design.md) | Kind stack design |
| [mcp-adapter-design](design/mcp-adapter-design.md) | MCP Adapter design |
| [metering-service-design](design/metering-service-design.md) | Metering Service design (`metering-admin`) |
| [multicluster-test-environment-design](design/multicluster-test-environment-design.md) | Multi-cluster test environment (public cloud) design |
| [multicluster-cloud-test-plan](design/multicluster-cloud-test-plan.md) | Cloud test environment plan (OCI → Vultr) |
| [notification-service-design](design/notification-service-design.md) | Notification Service design |
| [observability-design](design/observability-design.md) | OpenTelemetry instrumentation design |
| [operator-cli-sdk-design](design/operator-cli-sdk-design.md) | Operator CLI / SDK design |
| [organization-service-design](design/organization-service-design.md) | Organization Service design |
| [project-service-design](design/project-service-design.md) | Project Service design |
| [pubsub-service-design](design/pubsub-service-design.md) | PubSub Service design (`pubsub-admin`) |
| [routing-service-design](design/routing-service-design.md) | Routing Service design (`routing-admin` / `routing-controller`) |
| [manifest-service-design](design/manifest-service-design.md) | Manifest service design (`manifest-admin`, applying manifests from the UI and MCP) |
| [secret-service-design](design/secret-service-design.md) | Secret Service design (`secret-admin`) |
| [cluster-join-dedicated-data-clusters-design](design/cluster-join-dedicated-data-clusters-design.md) | Design of `clusters join` / `remove` and the separated topology |
| [sdk-common-behavior](design/sdk-common-behavior.md) | Specification of common SDK behavior (language independent) |
| [storage-cluster-separation-design](design/storage-cluster-separation-design.md) | Storage cluster separation design |
| [storage-cluster-separation-migration](design/storage-cluster-separation-migration.md) | Storage cluster separation: design of migrating old data |
| [storage-service-design](design/storage-service-design.md) | Storage Service design (`storage-admin` / `storage-controller`) |
| [tenant-nats-cluster-separation-design](design/tenant-nats-cluster-separation-design.md) | Tenant NATS cluster separation design |
| [web-console-design](design/web-console-design.md) | Web Console design |
| [web-console-ux-renewal-plan](design/web-console-ux-renewal-plan.md) | Web Console UI/UX renewal plan and TODO |
| [web-console-wireframes](design/web-console-wireframes.md) | Web Console wireframes (Phase 0) |
| [workload-observability-design](design/workload-observability-design.md) | Workload Observability Service design (`workloadobs-admin`) |
| [zot-pull-through-cache-design](design/zot-pull-through-cache-design.md) | Pull-through cache design for workload clusters |

## todo

The source of truth for progress. Unfinished items are the `- [ ]` entries in each file; count them with `grep -c '^\s*- \[ \]' docs/todo/*.md`.

| File | Contents |
|---|---|
| [review-followup-implementation-todo](todo/review-followup-implementation-todo.md) | Remaining review findings |
| [agent-orchestrator-implementation-todo](todo/agent-orchestrator-implementation-todo.md) | Agent orchestrator minimal version |
| [agent-platform-implementation-todo](todo/agent-platform-implementation-todo.md) | Platform for agents |
| [ai-service-implementation-todo](todo/ai-service-implementation-todo.md) | AI Service |
| [application-execution-implementation-todo](todo/application-execution-implementation-todo.md) | Application execution platform |
| [audit-log-implementation-todo](todo/audit-log-implementation-todo.md) | Audit Log Service |
| [cli-sdk-implementation-todo](todo/cli-sdk-implementation-todo.md) | CLI / SDK |
| [kv-service-implementation-todo](todo/kv-service-implementation-todo.md) | KV Service |
| [cluster-autoscaling-implementation-todo](todo/cluster-autoscaling-implementation-todo.md) | Workload cluster autoscaling and creation |
| [container-registry-implementation-todo](todo/container-registry-implementation-todo.md) | Container Registry |
| [database-service-implementation-todo](todo/database-service-implementation-todo.md) | Database Service |
| [web-provisioning-implementation-todo](todo/web-provisioning-implementation-todo.md) | Creation from the Web UI (manifest service) |
| [volume-implementation-todo](todo/volume-implementation-todo.md) | Volume (stage 1: RWO) |
| [volume-rwx-implementation-todo](todo/volume-rwx-implementation-todo.md) | Volume (stage 2: RWX, mounting into Workspace) |
| [declarative-apply-implementation-todo](todo/declarative-apply-implementation-todo.md) | Declarative apply |
| [docs-portal-implementation-todo](todo/docs-portal-implementation-todo.md) | Documentation portal |
| [first-release-criteria-todo](todo/first-release-criteria-todo.md) | Required conditions of the first release (required, known limitations, what comes after) |
| [first-release-window-plan](todo/first-release-window-plan.md) | Script for the real environment of the first release (pass criteria, cost estimate, preparation) |
| [function-implementation-todo](todo/function-implementation-todo.md) | FaaS |
| [helm-core-services-implementation-todo](todo/helm-core-services-implementation-todo.md) | Helm charts of core control plane services |
| [iam-implementation-todo](todo/iam-implementation-todo.md) | IAM Service |
| [kind-stack-additions-roadmap](todo/kind-stack-additions-roadmap.md) | Overall roadmap of Kind stack additions |
| [kind-stack-database-implementation-todo](todo/kind-stack-database-implementation-todo.md) | Database Service on the Kind stack |
| [kind-stack-exec-platform-implementation-todo](todo/kind-stack-exec-platform-implementation-todo.md) | Execution platform on the Kind stack |
| [kind-stack-function-implementation-todo](todo/kind-stack-function-implementation-todo.md) | Function (Knative) on the Kind stack |
| [kind-stack-implementation-todo](todo/kind-stack-implementation-todo.md) | Running the whole stack on Kind |
| [kind-stack-metering-implementation-todo](todo/kind-stack-metering-implementation-todo.md) | Metering Service on the Kind stack |
| [kind-stack-observability-implementation-todo](todo/kind-stack-observability-implementation-todo.md) | Observability (OTel Collector / Jaeger) on the Kind stack |
| [kind-stack-pubsub-implementation-todo](todo/kind-stack-pubsub-implementation-todo.md) | PubSub Service on the Kind stack |
| [kind-stack-routing-implementation-todo](todo/kind-stack-routing-implementation-todo.md) | Routing Service on the Kind stack |
| [mcp-adapter-implementation-todo](todo/mcp-adapter-implementation-todo.md) | MCP Adapter |
| [metering-service-implementation-todo](todo/metering-service-implementation-todo.md) | Metering Service |
| [multi-cluster-helm-implementation-todo](todo/multi-cluster-helm-implementation-todo.md) | Multi-cluster Helm configuration |
| [multicluster-cloud-test-env-implementation-todo](todo/multicluster-cloud-test-env-implementation-todo.md) | 3-cluster cloud test environment (OCI; stopped by account suspension, kept as a record) |
| [vultr-multicluster-test-env-implementation-todo](todo/vultr-multicluster-test-env-implementation-todo.md) | Cloud test environment (Vultr, 5 clusters + bare VMs) |
| [large-scale-measurement-implementation-todo](todo/large-scale-measurement-implementation-todo.md) | Large-scale measurement |
| [notification-service-implementation-todo](todo/notification-service-implementation-todo.md) | Notification Service |
| [observability-implementation-todo](todo/observability-implementation-todo.md) | OpenTelemetry instrumentation |
| [operator-cli-sdk-implementation-todo](todo/operator-cli-sdk-implementation-todo.md) | Operator CLI / SDK |
| [organization-service-implementation-todo](todo/organization-service-implementation-todo.md) | Organization Service |
| [perf-improvement-plan-todo](todo/perf-improvement-plan-todo.md) | Additional performance tests and improvements |
| [platform-status-claims-implementation-todo](todo/platform-status-claims-implementation-todo.md) | Moving platform-level statuses into claims |
| [project-service-implementation-todo](todo/project-service-implementation-todo.md) | Project Service |
| [pubsub-service-implementation-todo](todo/pubsub-service-implementation-todo.md) | PubSub Service |
| [refactor-plan-todo](todo/refactor-plan-todo.md) | Refactoring plan |
| [resource-deletion-cascade-implementation-todo](todo/resource-deletion-cascade-implementation-todo.md) | Cleaning up related resources on resource deletion |
| [routing-service-implementation-todo](todo/routing-service-implementation-todo.md) | Routing Service |
| [secret-service-implementation-todo](todo/secret-service-implementation-todo.md) | Secret Service |
| [scalability-implementation-todo](todo/scalability-implementation-todo.md) | Scalability (measurement, investigation, order of implementation) |
| [sdk-multilang-implementation-todo](todo/sdk-multilang-implementation-todo.md) | Multi-language SDKs (TypeScript and Python) |
| [storage-cluster-separation-implementation-todo](todo/storage-cluster-separation-implementation-todo.md) | Storage cluster separation |
| [storage-service-implementation-todo](todo/storage-service-implementation-todo.md) | Storage Service |
| [tenant-nats-cluster-separation-implementation-todo](todo/tenant-nats-cluster-separation-implementation-todo.md) | Tenant NATS cluster separation |
| [web-console-implementation-todo](todo/web-console-implementation-todo.md) | Web Console (Tenant Console) |
| [web-ui-mock-implementation-todo](todo/web-ui-mock-implementation-todo.md) | Web UI mock (UI debugging without a backend) |
| [workload-observability-implementation-todo](todo/workload-observability-implementation-todo.md) | Workload Observability Service |
| [zot-pull-through-cache-implementation-todo](todo/zot-pull-through-cache-implementation-todo.md) | Pull-through cache |

## spikes

| File | Contents |
|---|---|
| [agent-workspace-spike-results](spikes/agent-workspace-spike-results.md) | Agent workplace spike results |
| [application-execution-spike-plan](spikes/application-execution-spike-plan.md) | Application execution platform spike plan (real machines) |
| [arm64-readiness-inventory](spikes/arm64-readiness-inventory.md) | Inventory for arm64 support |
| [database-service-capacity-plan](spikes/database-service-capacity-plan.md) | Database Service capacity plan (provisional) |
| [database-service-spike-results](spikes/database-service-spike-results.md) | Database Service spike results (Phase 0) |
| [function-spike-plan](spikes/function-spike-plan.md) | FaaS spike plan (real machines) |
| [kv-service-spike-results](spikes/kv-service-spike-results.md) | KV Service spike results (Phase 0) |
| [metering-service-spike-results](spikes/metering-service-spike-results.md) | Metering Service Phase 0 spike results |
| [volume-rwx-spike-results](spikes/volume-rwx-spike-results.md) | Volume (RWX) spike results (precondition for ADR-0176 stage 2) |
| [routing-service-spike-plan](spikes/routing-service-spike-plan.md) | Routing service spike results (real machines) |
| [tenant-nats-cluster-separation-spike](spikes/tenant-nats-cluster-separation-spike.md) | kind spike results of putting tenant NATS in a separate cluster |
| [zot-pull-through-cache-spike-plan](spikes/zot-pull-through-cache-spike-plan.md) | zot pull-through cache spike plan (real machines, for bandwidth) |
