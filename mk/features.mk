# FEATURES selects the opt-in services of the local stack, e.g.
#   make dev-cluster-up FEATURES="function database"
#   make dev-up         FEATURES="audit pubsub"
#   make dev            FEATURES="audit function"
# FEATURES=all selects every feature. The same value can be given to all three commands; each one
# uses only the parts that concern it, so a feature with nothing to do there is ignored.
#
# A feature is a service (or the closely tied services one design doc covers). Selecting a feature
# also selects what it needs to run (FEATURE_<feature>_REQUIRES, transitively), so `FEATURES=function`
# also starts application, registry and pubsub. The core (IAM, Project, Notification, Organization,
# mcp-adapter, both consoles, Traefik) is always started by `make dev`; it is not a feature.
#
# Everything about one feature is defined here, in its FEATURE_<feature>_* block below. dev.mk and
# cluster.mk only consume the lists derived from them. `make features` prints each feature's
# block (`make features FEATURES=function` shows the resolved set with what it requires).
#
# metering reads usage from workloadobs, build, registry, storage and database. They are not
# required: a source that is not up is skipped with a warning and its meters are not collected, so
# add the features whose meters you want. metering's cluster add-on (kube-state-metrics and the
# usage rules) is what makes the compute meters work (docs/design/metering-service-design.md).
# `all` is for the host-run path (`make dev`). `make dev-stack-up` installs database, workloadobs and
# metering's add-ons itself as Helm releases, so do not combine it with `make dev-cluster-up
# FEATURES=...` on one cluster.
# Prerequisites per feature (kind cluster, KUBECONFIG, .env switches, databases): docs/guides/RUNBOOK.md.
#
# Per-feature variables (all optional):
#   _REQUIRES      features that must run for this one to work
#   _PROCS         goreman processes `make dev` starts. Everything but audit, pubsub, ai and secret needs a
#                  Kubernetes cluster (KUBECONFIG of `make dev-cluster-up`); the *-forward processes
#                  and k8s-oidc-proxy reach it from the host
#   _DEV_ENV       environment assignments put in front of `goreman start`; goreman keeps variables
#                  already in its environment over .env, so these win
#   _ADDON_SCRIPT  idempotent installer `make dev-cluster-up` runs, in ALL_FEATURES order
#   _ADDON_DESC    what that installer adds, shown by `make features`
#   _DEV_UP_FLAG   scripts/dev-up.sh flag (one docker-compose profile) `make dev-up` passes
#   _DEV_UP_DESC   what that flag starts, shown by `make features`

# The order of the cluster add-ons follows this list.
ALL_FEATURES := application storage registry function routing database kv workspace secret manifest workloadobs metering audit pubsub ai o11y

# `application` is the services application-execution-design.md covers: the Orchestrator reconciles
# what application/build/release/config write. build pushes images to the registry.
FEATURE_application_REQUIRES := registry
FEATURE_application_PROCS := orchestrator k8s-oidc-proxy apps-forward application-admin application-webhook build-admin build-controller release-admin config-admin

FEATURE_storage_PROCS := storage-admin storage-controller seaweedfs-s3-forward

FEATURE_registry_PROCS := registry-admin zot-forward

# function-trigger-dispatcher needs pubsub-admin and the Tenant NATS; the Orchestrator in
# `application` reconciles the Function CRDs.
# The add-on is Knative Serving + FaaS settings (ADR-0108); set PLATFORM_KNATIVE_ENABLED=true in .env.
FEATURE_function_REQUIRES := application pubsub
FEATURE_function_PROCS := function-admin workload-auth function-trigger-dispatcher fn-internal-forward
FEATURE_function_ADDON_SCRIPT := deploy/cluster/knative/apply.sh
FEATURE_function_ADDON_DESC := Knative Serving

# The add-on is the test ACME CA, test DNS and the custom-domains ClusterIssuer (ADR-0105); needed
# by the custom-domain e2e.
FEATURE_routing_REQUIRES := application
FEATURE_routing_PROCS := routing-admin routing-controller dev-dns-forward
FEATURE_routing_ADDON_SCRIPT := deploy/dev/cluster/routing.sh
FEATURE_routing_ADDON_DESC := Pebble, test DNS, ClusterIssuer

# The Orchestrator in `application` turns Database CRDs into PostgreSQL, but only when
# PLATFORM_DATABASE_ENABLED is on (ADR-0116); database-backup-credentials needs storage (Procfile).
FEATURE_database_REQUIRES := application storage
FEATURE_database_PROCS := database-admin database-backup-credentials
FEATURE_database_DEV_ENV := PLATFORM_DATABASE_ENABLED=true DATABASE_ADMIN_USAGE_ENABLED=true PLATFORM_PROMETHEUS_NAMESPACE=monitoring
FEATURE_database_ADDON_SCRIPT := deploy/dev/cluster/database.sh
FEATURE_database_ADDON_DESC := CloudNativePG, Barman Cloud plugin

# The Orchestrator in `application` turns KVStore CRDs into Valkey, but only when
# PLATFORM_KV_ENABLED is on (ADR-0154). Valkey needs no operator, so there is no add-on.
FEATURE_kv_REQUIRES := application
FEATURE_kv_PROCS := kv-admin
FEATURE_kv_DEV_ENV := PLATFORM_KV_ENABLED=true

# The Orchestrator in `application` runs a Workspace's Pod only when PLATFORM_WORKSPACES_ENABLED is
# on (ADR-0161). The Pod needs gVisor and Cilium.
FEATURE_workspace_REQUIRES := application
FEATURE_workspace_PROCS := workspace-admin
FEATURE_workspace_DEV_ENV := PLATFORM_WORKSPACES_ENABLED=true

# The add-on is the log collector (ADR-0079) for `minerva workloads logs`.
FEATURE_workloadobs_PROCS := workloadobs-admin
FEATURE_workloadobs_ADDON_SCRIPT := deploy/dev/cluster/logs.sh
FEATURE_workloadobs_ADDON_DESC := VictoriaLogs, Fluent Bit

# The add-on is Prometheus with the per-Project usage rules (ADR-0123); what
# e2e/devcluster/usage_rules_test.go queries.
FEATURE_metering_PROCS := metering-admin
FEATURE_metering_ADDON_SCRIPT := deploy/dev/cluster/usage.sh
FEATURE_metering_ADDON_DESC := kube-state-metrics (the usage rules ride on the base Prometheus)

FEATURE_audit_PROCS := audit-writer audit-admin
FEATURE_audit_DEV_UP_FLAG := --audit
FEATURE_audit_DEV_UP_DESC := ClickHouse, audit schema

# pubsub-admin needs the Tenant NATS system creds that `make dev-up FEATURES=pubsub` writes (the
# Tenant NATS needs KUBECONFIG of `make dev-cluster-up`).
FEATURE_pubsub_PROCS := pubsub-admin
FEATURE_pubsub_DEV_ENV := PUBSUB_ADMIN_NATS_SYSTEM_CREDS="$${PUBSUB_ADMIN_NATS_SYSTEM_CREDS:-$(CURDIR)/tmp/nats-tenant/sys.creds}"
FEATURE_pubsub_DEV_UP_FLAG := --pubsub
FEATURE_pubsub_DEV_UP_DESC := Tenant NATS

FEATURE_ai_PROCS := ai-admin

# Secret Service needs only Postgres and IAM, no cluster (ADR-0153).
FEATURE_secret_PROCS := secret-admin

# Applying manifests from the Web Console and MCP (ADR-0179). No database.
FEATURE_manifest_PROCS := manifest-admin

# Jaeger is on :16686 and Prometheus on :9090.
FEATURE_o11y_DEV_UP_FLAG := --observability
FEATURE_o11y_DEV_UP_DESC := otel-collector, Jaeger, Prometheus

# A misspelt variable or a feature missing from ALL_FEATURES would otherwise silently do nothing.
_FEATURE_VAR_SUFFIXES := REQUIRES PROCS DEV_ENV ADDON_SCRIPT ADDON_DESC DEV_UP_FLAG DEV_UP_DESC
_KNOWN_FEATURE_VARS := $(foreach f,$(ALL_FEATURES),$(foreach s,$(_FEATURE_VAR_SUFFIXES),FEATURE_$(f)_$(s)))
$(foreach v,$(filter FEATURE_%,$(.VARIABLES)),$(if $(filter $(v),$(_KNOWN_FEATURE_VARS) FEATURE_PROCS FEATURE_DEV_ENV),,$(error $(v) is not FEATURE_<feature>_<$(_FEATURE_VAR_SUFFIXES)> of a feature in ALL_FEATURES)))
$(foreach f,$(ALL_FEATURES),$(foreach r,$(FEATURE_$(f)_REQUIRES),$(if $(filter $(r),$(ALL_FEATURES)),,$(error FEATURE_$(f)_REQUIRES names unknown feature "$(r)"; known: $(ALL_FEATURES)))))

FEATURES ?=
_REQUESTED_FEATURES := $(if $(filter all,$(FEATURES)),$(ALL_FEATURES),$(FEATURES))
$(foreach f,$(_REQUESTED_FEATURES),$(if $(filter $(f),$(ALL_FEATURES)),,$(error unknown FEATURES entry "$(f)"; known: $(ALL_FEATURES) all)))

# Transitive closure of FEATURE_*_REQUIRES: add each feature's requirements until nothing new appears.
_add-requires = $(sort $(1) $(foreach f,$(1),$(FEATURE_$(f)_REQUIRES)))
_closure = $(if $(filter-out $(sort $(1)),$(call _add-requires,$(1))),$(call _closure,$(call _add-requires,$(1))),$(sort $(1)))
_FEATURES := $(call _closure,$(_REQUESTED_FEATURES))

# $(call feature-on,name) is non-empty when the feature is selected.
feature-on = $(filter $(1),$(_FEATURES))

# What the selected features add to each command (consumed by dev.mk and cluster.mk).
FEATURE_PROCS := $(foreach f,$(_FEATURES),$(FEATURE_$(f)_PROCS))
FEATURE_DEV_ENV := $(foreach f,$(_FEATURES),$(FEATURE_$(f)_DEV_ENV))
DEV_UP_FLAGS := $(foreach f,$(_FEATURES),$(FEATURE_$(f)_DEV_UP_FLAG))
CLUSTER_ADDON_SCRIPTS := $(foreach f,$(ALL_FEATURES),$(if $(call feature-on,$(f)),$(FEATURE_$(f)_ADDON_SCRIPT)))

.PHONY: features
features: ## Show what each FEATURES entry does per command and what it requires (FEATURES=... shows the resolved set)
	@$(foreach f,$(if $(strip $(FEATURES)),$(_FEATURES),$(ALL_FEATURES)),\
		printf '%s\n  requires:         %s\n  dev-cluster-up:   %s\n  dev-up:           %s\n  dev (goreman):    %s\n' \
			'$(f)' '$(or $(FEATURE_$(f)_REQUIRES),-)' '$(or $(FEATURE_$(f)_ADDON_DESC),-)' '$(or $(FEATURE_$(f)_DEV_UP_DESC),-)' '$(or $(FEATURE_$(f)_PROCS),-)';)
