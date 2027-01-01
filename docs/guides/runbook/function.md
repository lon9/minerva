# Runbook: FaaS (Function / Knative Serving)

Part of the [Runbook](../RUNBOOK.md); the index there maps section names to files.

## FaaS (Function / Knative Serving)

Design: [function-design.md](../../design/function-design.md); progress: [function-implementation-todo.md](../../todo/function-implementation-todo.md);
decisions: ADR-0108 (Knative `Configuration` + self-generated IngressRoute), ADR-0109 (Version model, limits),
ADR-0111 (invocation auth). Knative runs only on workload clusters whose Orchestrator has
`PLATFORM_KNATIVE_ENABLED=true` (Helm `config.knativeEnabled`); elsewhere `Function`s get `Ready=False`,
reason `KnativeUnavailable`.

Local dev: run `make dev-cluster-up FEATURES=function` (idempotent) and `make dev-up FEATURES=function`
(the Tenant NATS, see "PubSub Service (local development)"), set `PLATFORM_KNATIVE_ENABLED=true` in `.env`,
then `make dev FEATURES=function`. It brings up application, registry and pubsub with it and starts
`function-trigger-dispatcher`. Rerun `make dev-bootstrap` once the processes are up.

PubSub triggers locally: the dispatcher calls a Function as `http://<function>.<namespace>.svc`, which only
resolves in the cluster, so on the host `FUNCTION_TRIGGER_DISPATCHER_CALL_ADDR` (`localhost:9080`, written by
`make dev-bootstrap`) sends every call through the `fn-internal-forward` process to the in-cluster Traefik's
`fninternal` entryPoint, which routes by the unchanged Host header. Its Hydra client is function-admin's.
The Helm chart leaves the setting unset. To try it, create a Topic and a Subscription, give a Function
`--trigger 'orders|orders|thumbs|1|/events'` and publish to the Topic; the message arrives as a binary-mode
CloudEvent `POST /events` (`docs/todo/function-implementation-todo.md` has the same walkthrough on the Kind stack).
If nothing arrives, check in order: the `function-trigger-dispatcher` log for `calling Functions through
FUNCTION_TRIGGER_DISPATCHER_CALL_ADDR`, `fn-internal-forward` (`kubectl -n traefik get svc traefik-fn-internal`),
then the Function's `status.triggers`.

### Triaging a Function that does not respond

Walk the chain from the tenant-facing object inwards and stop at the first broken link:

1. **Function** (`kubectl -n env-<environment_id> get function <fn-id> -o yaml`): read `status.conditions`.
   `Ready=False` reasons map to causes: `KnativeUnavailable` (flag off / CRDs missing), `HostnameConflict`
   (an older Function or Application owns the hostname), `QuotaExceeded` (the Revision was rejected by the
   env ResourceQuota; note a Function uses `services`: 1 for the `ExternalName` Service plus 2 per Revision (the public one and `-private`), so 3 with one Revision and 5 with the two it keeps), `NonRootRequired` (image runs as root),
   `BuildMissing` / `VersionNotFound` / `ConfigNotFound` (the referenced object is gone).
2. **FunctionVersion**: `status.phase` should be `Ready`. A new Version in progress keeps the old one serving.
3. **Knative Configuration** `<fn-id>`: `kubectl -n env-... get configuration.serving.knative.dev <fn-id>`;
   `Ready` and `latestReadyRevisionName` come from here. There is no Knative `Service`, `Route` or `Ingress`
   (ADR-0108), so a missing Route is expected, not a fault.
4. **Revision** `<fn-id>-<version-id>` and its Deployment `<fn-id>-fnv-*-deployment`: `ImagePullBackOff`,
   `CreateContainerConfigError` and quota failures show here. A Revision whose image never pulled ends as
   `ProgressDeadlineExceeded` and does not recover by itself once the cause is fixed (its `FunctionVersion` is
   `Failed`): fix the cause, then deploy again. For `failed to fetch anonymous token ... 401` in the Pod events,
   the node's pull credential is stale; see "Handing the kubelet its pull credential". On the kind stack a
   `stack.sh up` recreates `svc/zot`, which causes exactly this until `make dev-stack-bootstrap` is rerun.
5. **Pod**: gVisor (`runtimeClassName`) and PSS admission denials appear as ReplicaSet events.
6. **Ingress**: `IngressRoute` `<fn-id>` (public, `apps` entryPoint) and `<fn-id>-internal` (`fninternal`, 9082),
   the Middlewares (`-ratelimit`, `-bodylimit`, `-auth`, `-headers`) and the `ExternalName` Service `<fn-id>`.
   A 401 on an `IAM` Function is `workload-auth` rejecting a missing or invalid token and a 403 is a missing
   `function.functions.invoke`; neither is logged, they are counted in `minerva.workload_auth.requests` by `outcome`
   (`unauthenticated`, `denied`). A 503 from it means IAM Authz is unreachable and the route fails closed; that
   is the case that writes an error log (`workload-auth: check permission failed, denying`). An `IAM` Function with no
   `PLATFORM_WORKLOAD_AUTH_ADDRESS` configured is deliberately not published.
   The same holds for a web Application (ADR-0122): `IngressRoute` `<app-id>` carries the Middlewares
   `<app-id>-auth` and `<app-id>-headers` in `IAM` mode (the default), none in `PUBLIC`; without the address
   an `IAM` Application is `Ready=False` with reason `AuthUnavailable` and has no public route.

### Leaked Revisions (Revision GC)

Knative's `config-gc` never collects Revisions that have no Route (all of ours), so the FunctionReconciler
deletes everything beyond the newest two. A leak costs etcd and Knative controller memory. Watch
`paas_crd_objects{kind="KnativeRevision"}` against `{kind="Function"}`: the ratio should settle at about 2.
Investigate when `KnativeRevision` exceeds `3 x Function` for 30 minutes, or `FunctionVersion` exceeds
`10 x Function` (retention keeps ten plus the active/serving ones). Look for Reconciler errors on
Function objects first (RBAC `delete` on `revisions`, an unreachable API server), then delete strays by hand:
`kubectl -n env-... delete revision.serving.knative.dev <name>` for Revisions no `FunctionVersion` references.
These thresholds are the alerts `FunctionRevisionsLeaking` and `FunctionVersionsLeaking` of `deploy/helm/prometheus/rules/function-revision-alerts.yml` (both `severity: warning`, `for: 30m`, a promtool test beside the file). They read `paas_crd_objects`, which only the Orchestrator exports; the Prometheus chart scrapes it per Pod with `orchestrator.enabled=true` (`namespace` = where the orchestrator chart is released), and the alerts stay silent without it or without Knative (no `Function` series).

### Activator and the Knative control plane

- The activator (`knative-serving`) is the shared data-plane hop for scaled-to-zero Functions and carries
  cold-start traffic; it is HPA-managed (Knative default 1-20 replicas, 100% CPU target), scaling on request
  load, not on Function count. If cold-start latency or 5xx rise cluster-wide, check
  `kubectl -n knative-serving get hpa activator` and raise `minReplicas` before touching Functions. Noisy
  neighbours were measured at about +12 ms p95 (spike S6); a larger effect points at an undersized activator.
- The controller and autoscaler memory scales with Function count (measured 531 Mi / 372 Mi at 3,000
  Configurations). The provisional per-cluster ceiling is 3,000 Functions; beyond it add a workload cluster
  (ADR-0097). Raise the limits before the OOM, not after: a restarted controller re-reconciles every
  Configuration and takes minutes at that scale.
- `knative-serving` is outside the env Namespace policies; the NetworkPolicies that let the activator and
  autoscaler reach Function Pods (`allow-ingress-from-knative-serving`) come from the `EnvironmentReconciler`,
  so an Environment created before Knative was enabled gets them only when it is next reconciled.

### Upgrading Knative

`Configuration`-only use is outside Knative's mainstream path, so every upgrade needs a regression pass.

1. Read the release notes for `config-*` key renames (`config-features`, `config-autoscaler`,
   `config-observability`), the queue-proxy metrics names (`kn_serving_invocation_duration_seconds_*`) and the
   Revision/Configuration status conditions the Reconciler maps.
2. Bump `KNATIVE_VERSION` in `deploy/dev/cluster/versions.env`, run `go test ./deploy/cluster/knative/...`, and
   rehearse on a non-production workload cluster: `deploy/cluster/knative/apply.sh` (idempotent; it re-applies the
   upstream manifests and only the keys we own via field manager `minerva-faas`).
3. Verify on the rehearsal cluster: deploy a Function, confirm scale-from-zero, a rollout (old Revision serves
   until the new one is `Ready`), a rollback, Revision GC to two, the NetworkPolicy path, and that
   `kn_serving_invocation_duration_seconds_count` still appears in Prometheus.
4. Roll production clusters one at a time. Existing Revisions keep running through the upgrade; metrics settings
   in `config-observability` apply only to **new** Revisions, so redeploy a Function to confirm.
5. Rollback is re-applying the previous version's `serving-core.yaml` (CRDs are applied first by `apply.sh`).
