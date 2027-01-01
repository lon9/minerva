# Process list for goreman (`go install github.com/mattn/goreman@latest`),
# run after `scripts/dev-up.sh` has brought up docker-compose's infra.
# goreman reads .env in the current directory automatically - copy
# .env.example to .env first (see README.md's "Local development" section).
#
# The Go services run under air (`go install github.com/air-verse/air@latest`,
# configs in .air/*.toml) so edits to their code (or any pkg/sdk/services code
# they import) trigger an automatic rebuild + restart, matching the web
# consoles' Vite HMR below.
iam-authz: air -c .air/iam-authz.toml
iam-nodeagent: air -c .air/iam-nodeagent.toml
iam-admin: air -c .air/iam-admin.toml
project-admin: air -c .air/project-admin.toml
# Notification Service (docs/design/notification-service-design.md, ADR-0053/
# ADR-0054/ADR-0055). Unlike Audit Log Service below, this is NOT opt-in:
# services/project.Service.CreateProject calls notification-worker's
# ServiceOperatorService.OnProjectServiceEnabled unconditionally
# (services/project/notification_service_enabler.go) and rolls back the new
# Project row if that call fails, so notification-worker must always be
# running - and, after `make dev-bootstrap` registers its trusted
# ServiceAccount, configured - for CreateProject to succeed at all. Hence no
# separate `dev-notification`/`dev-up-notification` targets the way Audit
# Log Service gets below.
notification-worker: air -c .air/notification-worker.toml
notification-admin: air -c .air/notification-admin.toml
# Streamable HTTP MCP server (ADR-0034), its own OAuth 2.1 Resource Server -
# no Traefik entry needed locally, unlike the ForwardAuth-fronted services
# above (see README.md's "Using minerva via MCP").
mcp-adapter: air -c .air/mcp-adapter.toml
# Audit Log Service (docs/design/audit-log-design.md, docs/guides/RUNBOOK.md's "Audit Log
# Service" section). Not started by plain `make dev`/`goreman start` (no proc
# names given starts every entry in this file): run `make dev-up FEATURES=audit` once
# to bring up ClickHouse and migrate its schema, then `make dev FEATURES=audit`
# instead of `make dev` to include these two in the goreman process set.
audit-writer: air -c .air/audit-writer.toml
audit-admin: air -c .air/audit-admin.toml
# Organization Service (docs/design/organization-service-design.md, ADR-0058).
# Mandatory like Notification Service above, not opt-in like Audit Log
# Service below: since Phase 5 (docs/todo/organization-service-implementation-todo.md),
# services/project.Service.CreateProject/ListProjects call
# organization-admin's OrganizationPlatformAdminService unconditionally and
# fail closed if it's unreachable (ADR-0058), reusing project-admin's own
# trusted ServiceAccount credentials with no separate registration step -
# so organization-admin must always be running alongside project-admin, same
# as notification-worker. Part of $(DEV_PROCS) in mk/dev.mk.
organization-admin: air -c .air/organization-admin.toml
# PubSub Service (docs/design/pubsub-service-design.md, ADR-0106). Opt-in, like
# audit-writer/audit-admin: run `make dev-up FEATURES=pubsub` once (Tenant NATS in
# operator mode, tmp/nats-tenant/) with KUBECONFIG set to the dev cluster's
# (the NATS signing seeds live in its Secrets), set the PUBSUB_ADMIN_* block
# from .env.example, then `make dev FEATURES=pubsub` instead of `make dev`.
pubsub-admin: air -c .air/pubsub-admin.toml
# Application Service (docs/design/application-execution-design.md). Opt-in, like
# audit-writer/audit-admin above and unlike organization-admin: it needs a
# Kubernetes cluster (KUBECONFIG) to read/write Application CRDs, and the
# workloads they turn into are created by the separate orchestrator process
# (`make test-orchestrator` covers it without a cluster). Not part of
# $(DEV_PROCS); start it explicitly: `goreman start $(DEV_PROCS) application-admin`.
application-admin: air -c .air/application-admin.toml
# Reconciles the paas.dev CRDs (Application/Release/Environment/...) into the
# workloads on the kind dev cluster; it serves no gRPC. Opt-in: needs KUBECONFIG
# (set it in .env to the `make dev-cluster-up` kubeconfig, ~/.local/state/minerva/
# dev-cluster/kubeconfig) and the PLATFORM_* block in .env.example. Without it
# nothing created through application-admin/release-admin is ever rolled out.
# Start it explicitly: `goreman start $(DEV_PROCS) orchestrator`.
orchestrator: air -c .air/orchestrator.toml
# Git push webhook receiver (ADR-0084). Opt-in like application-admin: it reads
# Applications/Builds and writes Builds, so it needs a cluster (KUBECONFIG).
# Reached through Traefik's `/webhooks/git/` router (deploy/dev/traefik/local/
# webhook-ingress-routers.yml, no ForwardAuth: it checks the Application's own
# webhook secret). Start it explicitly: `goreman start $(DEV_PROCS) application-webhook`.
application-webhook: air -c .air/application-webhook.toml
# Build Service (docs/design/application-execution-design.md). Opt-in for the same
# reason as application-admin: it reads/writes Build CRDs and needs a cluster
# (KUBECONFIG). Running the builds is the separate build-controller below.
# Start it explicitly: `goreman start $(DEV_PROCS) build-admin`.
build-admin: air -c .air/build-admin.toml
# Release Service (docs/design/application-execution-design.md). Opt-in for the same
# reason: it reads/writes Release and Application CRDs and needs a cluster
# (KUBECONFIG). Rolling a Release out is the Orchestrator's ApplicationReconciler.
# Start it explicitly: `goreman start $(DEV_PROCS) release-admin`.
release-admin: air -c .air/release-admin.toml
# Function Service (docs/design/function-design.md). Opt-in like release-admin: it reads/writes
# Function and FunctionVersion CRDs and needs a cluster (KUBECONFIG).
# Start it explicitly: `goreman start $(DEV_PROCS) function-admin`.
function-admin: air -c .air/function-admin.toml
# Delivers PubSub messages to Functions (the trigger feature, ADR-0110). It needs pubsub-admin
# (its tenant API and the Tenant NATS: `make dev-up FEATURES=pubsub`) and a cluster (KUBECONFIG) to
# list the Functions' triggers. A Function is called as http://<function>.<namespace>.svc, a name
# that only resolves in the cluster, so FUNCTION_TRIGGER_DISPATCHER_CALL_ADDR sends every call to
# fn-internal-forward below instead (the Host header is kept). Its Hydra client is function-admin's:
# `make dev-bootstrap` mirrors it. Start it with `make dev FEATURES=function`.
function-trigger-dispatcher: air -c .air/function-trigger-dispatcher.toml
# Traefik's fninternal entryPoint (the Function gateway, deploy/helm/traefik/templates/
# function-gateway.yaml) on localhost:9080, the dispatcher's CALL_ADDR. Needs KUBECONFIG.
fn-internal-forward: while true; do kubectl -n traefik port-forward svc/traefik-fn-internal 9080:80; sleep 2; done
# workload-auth is the ForwardAuth target for IAM-mode Functions and Applications (ADR-0111, ADR-0122). Point
# the Orchestrator's PLATFORM_WORKLOAD_AUTH_ADDRESS at it (http://host.docker.internal:8117 locally:
# Traefik runs in the kind cluster, so localhost would not reach it);
# without that address IAM Functions are not published (fail closed).
workload-auth: air -c .air/workload-auth.toml
# Database Service (docs/design/database-service-design.md). Opt-in like function-admin: it
# reads/writes Database CRDs and needs a cluster (KUBECONFIG). The Orchestrator only
# turns them into PostgreSQL once PLATFORM_DATABASE_ENABLED=true and the CloudNativePG
# operator is installed in the cluster (docs/spikes/database-service-spike-results.md).
# Start it with `make dev FEATURES=database`, or `goreman start $(DEV_PROCS) database-admin`.
database-admin: air -c .air/database-admin.toml
# KV Service (docs/design/kv-service-design.md, ADR-0154). Opt-in like database-admin: it
# reads/writes KVStore CRDs and their Secrets and needs a cluster (KUBECONFIG). The Orchestrator
# only turns them into Valkey once PLATFORM_KV_ENABLED=true; no operator is needed.
# Start it with `make dev FEATURES=kv`, or `goreman start $(DEV_PROCS) kv-admin`.
kv-admin: air -c .air/kv-admin.toml
# Workspace Service (docs/design/workspace-design.md, ADR-0161). Opt-in like kv-admin: it
# reads/writes Workspace CRDs and execs into their Pods, so it needs a cluster (KUBECONFIG) with
# gVisor and Cilium. Start it with `make dev FEATURES=workspace`.
workspace-admin: air -c .air/workspace-admin.toml
# Writes the S3 credentials the Barman Cloud plugin reads into every Environment Namespace
# (ADR-0118). Without it, and without PLATFORM_DATABASE_BACKUP_OBJECT_STORE on the
# Orchestrator, Databases have no backups and TriggerBackup answers FAILED_PRECONDITION.
# Part of `make dev FEATURES=database`; needs KUBECONFIG, storage-admin and seaweedfs-s3-forward.
database-backup-credentials: air -c .air/database-backup-credentials.toml
# Workload Observability Service (docs/design/workload-observability-design.md). Opt-in
# for the same reason: it reaches each workload cluster's VictoriaLogs and
# Prometheus through the apiserver's service proxy and needs a cluster
# (KUBECONFIG). Without those backends installed every call is UNAVAILABLE.
# Start it explicitly: `goreman start $(DEV_PROCS) workloadobs-admin`.
workloadobs-admin: air -c .air/workloadobs-admin.toml
# Metering Service (docs/design/metering-service-design.md). Opt-in: it reads usage from the
# sources' internal UsageSourceService (workloadobs-admin, build-admin, registry-admin,
# storage-controller, database-admin) through Traefik's internal entryPoint
# (deploy/dev/traefik/local/usage-source-routers.yml), so those must be up for their meters to
# be collected, and its ServiceAccount is minted by `make dev-bootstrap` once it is up. It
# migrates its own Postgres (create the role once: docs/guides/RUNBOOK.md).
# Start it with `make dev FEATURES=metering`, or `goreman start $(DEV_PROCS) metering-admin`.
metering-admin: air -c .air/metering-admin.toml
# Config Service (docs/design/application-execution-design.md 3.5節, ADR-0078). Opt-in
# for the same reason: it reads/writes ConfigRevision CRDs and K8s Secrets and
# needs a cluster (KUBECONFIG). Secret values are write-only.
# Start it explicitly: `goreman start $(DEV_PROCS) config-admin`.
config-admin: air -c .air/config-admin.toml
# AI Service (docs/design/ai-service-design.md, ADR-0128). Opt-in: it holds the BYOK LLM API keys and
# nothing else depends on it yet. It migrates its own Postgres (create the role once:
# docs/guides/RUNBOOK.md), resolves Organization roles through organization-admin and Project ->
# Organization through project-admin, and its ServiceAccount is minted by `make dev-bootstrap`
# once it is up. Start it with `make dev FEATURES=ai`, or `goreman start $(DEV_PROCS) ai-admin`.
ai-admin: air -c .air/ai-admin.toml
# Secret Service (docs/design/secret-service-design.md, ADR-0153). Opt-in; needs its own Postgres
# database (`make dev-up` creates and migrates it; on an existing volume create the role once:
# docs/guides/RUNBOOK.md) and no cluster. Start it with `make dev FEATURES=secret`, or
# `goreman start $(DEV_PROCS) secret-admin`.
secret-admin: air -c .air/secret-admin.toml

# manifest-admin (ADR-0179). Opt-in; no database and no cluster. It reads and writes through
# Traefik (MANIFEST_ADMIN_GATEWAY_URL). Start it with `make dev FEATURES=manifest`.
manifest-admin: air -c .air/manifest-admin.toml
# Storage Service (docs/design/storage-service-design.md). Opt-in for the same reason as
# application-admin: it reads/writes Bucket CRDs and Namespaces and needs a cluster
# (KUBECONFIG). Creating the SeaweedFS buckets is the separate storage-controller
# below. Start it explicitly: `goreman start $(DEV_PROCS) storage-admin`.
storage-admin: air -c .air/storage-admin.toml
# Routing Service (docs/design/routing-service-design.md, custom domains). Opt-in: it
# needs a cluster (KUBECONFIG) to create CustomDomain CRDs, and its ServiceAccount
# is minted by `make dev-bootstrap` once it is up. routing-controller realizes the
# CRDs as cert-manager Certificates/IngressRoutes; for HTTP-01 against Pebble run
# `make dev-cluster-up FEATURES=routing` too. Start explicitly:
# `goreman start $(DEV_PROCS) routing-admin routing-controller`.
routing-admin: air -c .air/routing-admin.toml
routing-controller: air -c .air/routing-controller.toml
# Container Registry (docs/design/container-registry-design.md). Opt-in: the token
# endpoint needs zot in front of it to be useful, and REGISTRY_ADMIN_TOKEN_SERVICE,
# _TOKEN_REALM, _SIGNING_KEY_PATH (PEM P-256), _HYDRA_PUBLIC_URL, _JWKS_URL,
# _JWT_ISSUER, _JWT_AUDIENCE and _ZOT_URL are required. Logic is covered by
# `go test ./services/registry/... ./cmd/registry-admin/...`.
# Part of `make dev FEATURES=application` (with zot-forward; `make dev-cluster-up` installs zot and
# writes these variables to .env). Otherwise start it explicitly:
# `goreman start $(DEV_PROCS) registry-admin zot-forward`.
registry-admin: air -c .air/registry-admin.toml
# Provisions/purges the SeaweedFS bucket behind each Bucket CRD. Opt-in: needs
# KUBECONFIG and a reachable SeaweedFS S3 gateway (the default StorageCell, registered by
# `make dev-cluster-up`, names its endpoint and keys). Reconcile logic is covered by
# `go test ./services/storage/...`.
# `goreman start $(DEV_PROCS) storage-controller`
storage-controller: air -c .air/storage-controller.toml
# The Go services run on the host while SeaweedFS runs in the kind cluster
# (deploy/dev/cluster/storage.sh), so its S3 gateway is exposed on localhost:8333
# for storage-admin/storage-controller (the default StorageCell's endpoint). The loop
# reconnects when the filer Pod restarts. Needs KUBECONFIG.
seaweedfs-s3-forward: while true; do kubectl -n paas-storage port-forward svc/seaweedfs-s3 8333:8333; sleep 2; done
# Same for zot (deploy/dev/cluster/zot.sh): registry-admin reaches it as
# REGISTRY_ADMIN_ZOT_URL=http://localhost:5050. Build pushes use the ClusterIP instead.
zot-forward: while true; do kubectl -n registry port-forward svc/zot 5050:5000; sleep 2; done
# Application/Function URLs (https://<host>.apps.localtest.me:9443/). The apps
# entryPoint of the in-cluster Traefik is ClusterIP only, so *.apps.localtest.me
# (which resolves to 127.0.0.1) reaches it through this forward. Self-signed cert.
apps-forward: while true; do kubectl -n traefik port-forward deploy/traefik 9443:9443; sleep 2; done
# routing-admin's DNS checks against dev-dns (deploy/dev/cluster/routing.sh, part of
# `make dev-cluster-up FEATURES=routing`): kubectl port-forward carries TCP only, hence the
# "tcp://" resolver in ROUTING_DNS_RESOLVERS. Needs KUBECONFIG.
dev-dns-forward: while true; do kubectl -n routing port-forward svc/dev-dns 5353:53; sleep 2; done
# Serves the dev cluster's OIDC JWKS without credentials on localhost:8118: the
# API server wants the kubeconfig's, but jwks_url (PROJECT_ADMIN_CLUSTERS_FILE, written
# by deploy/dev/cluster/workload-identity.sh) must be readable anonymously.
# IAM Admin fetches it to verify projected tokens. Needs KUBECONFIG.
k8s-oidc-proxy: kubectl proxy --port=8118
# Opt-in (`goreman start $(DEV_PROCS) k8s-oidc-proxy-extra`): the same for each workload-only cluster in
# DEV_WORKLOAD_CLUSTERS (ports 8119, 8120, ... in list order, as workload-identity.sh registers them).
k8s-oidc-proxy-extra: d=${DEV_CLUSTER_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/minerva/dev-cluster}; p=8118; for c in $DEV_WORKLOAD_CLUSTERS; do p=$((p+1)); kubectl --kubeconfig "$d/kubeconfig-$c" proxy --port=$p & done; wait
# Runs the sandboxed build Pods. Opt-in, needs KUBECONFIG plus a cluster with the
# gvisor RuntimeClass (ADR-0070); reconcile logic is covered by `go test ./services/build/`.
# `goreman start $(DEV_PROCS) build-controller`
build-controller: air -c .air/build-controller.toml
web-console: pnpm --dir web/console dev
operator-console: pnpm --dir web/operator-console dev
# Fronts iam-admin's Connect API with the same ForwardAuth chain as
# production (deploy/dev/traefik/local/*.yml, backends pointed at localhost
# since everything above already runs on this host) - both consoles'
# vite.config.ts proxy Connect calls here instead of straight to iam-admin,
# since iam-admin's Connect handlers trust ForwardAuth's
# X-Minerva-Principal-* headers and reject every call without them.
# entrypoints.internal fronts IamPlatformAdminService (ADR-0022/ADR-0023)
# for Operator Console's local dev, mirroring the production "internal"
# entryPoint deploy/helm/traefik/dynamic/platform-admin-routers.yml expects - see
# deploy/dev/traefik/local/platform-admin-routers.yml.
# Static config (entryPoints, the file provider, OTel tracing/metrics -
# docs/design/observability-design.md 7章) lives in traefik-static.yml instead of
# CLI flags: Traefik ignores --entrypoints.*/--providers.* flags once
# --configfile is set, so it has to be the single source of static config.
traefik: traefik --configfile=deploy/dev/traefik/local/traefik-static.yml
