##@ Kind dev cluster and in-cluster Helm stack

# The add-on installers `make dev-cluster-up FEATURES=...` runs (CLUSTER_ADDON_SCRIPTS, defined with
# each feature in features.mk), in ALL_FEATURES order. All are idempotent.
# They are for the host-run path (`make dev`). `make dev-stack-up` installs the database, logs and
# usage components itself as Helm releases: do not run both on one cluster.

.PHONY: dev-cluster-up dev-cluster-down dev-stack-up dev-stack-down dev-stack-forward dev-stack-bootstrap dev-stack-redeploy dev-multicluster-up dev-multicluster-bootstrap dev-multicluster-down

# The base: kind + Cilium + gVisor + admission policies + cert-manager + SeaweedFS (ADR-0089).
# Traefik, CRDs, Prometheus, Flagger and zot are Helm releases of `make dev-stack-up`.
dev-cluster-up: ## Create/converge the kind dev cluster, then its add-ons (FEATURES: function routing database workloadobs metering)
	./deploy/dev/cluster/up.sh
	@set -e; \
	export KUBECONFIG=$${DEV_CLUSTER_KUBECONFIG:-$${DEV_CLUSTER_STATE_DIR:-$${XDG_STATE_HOME:-$$HOME/.local/state}/minerva/dev-cluster}/kubeconfig}; \
	for script in $(CLUSTER_ADDON_SCRIPTS); do echo "==> $$script"; ./$$script; done

dev-cluster-down: ## Delete the kind dev cluster
	./deploy/dev/cluster/down.sh

# The in-cluster alternative to the host-run goreman path: do not mix them.
dev-stack-up: ## Install the whole control plane, execution platform included, into the kind cluster with Helm only (DEV_TRACING=1 adds Jaeger)
	deploy/dev/cluster/stack.sh up

dev-stack-down: ## Uninstall the Helm stack and delete its namespaces and generated Secrets (the cluster stays)
	deploy/dev/cluster/stack.sh down

dev-stack-forward: ## Port-forward Traefik (:8000), Hydra (:4444), the Operator entryPoint (:8001) and Jaeger (:16686, if installed), foreground
	deploy/dev/cluster/stack.sh forward

# Needs a logged-in Operator on the `kind` CLI profile.
dev-stack-bootstrap: ## Create and trust the stack's ServiceAccounts and pull their catalogs into IAM
	deploy/dev/cluster/bootstrap.sh

# Chart/values changes need `make dev-stack-up` instead.
dev-stack-redeploy: ## Rebuild, kind-load and restart stack Pods after a code change: SVC="iam-admin project-admin"
	@test -n "$(SVC)" || { echo "usage: make dev-stack-redeploy SVC=<release>..."; exit 2; }
	deploy/dev/cluster/redeploy.sh $(SVC)

# Multi-cluster (ADR-0097): the Platform cluster plus workload-only kind clusters. About 9GB for two.
# WORKLOAD_CLUSTERS: space separated kind names (the Platform reaches each one);
# WORKLOAD_FEATURES: comma separated features the workload clusters run (only: database). The
# orchestrator needs the Database CRDs (CNPG, barman), so the default keeps it on.
WORKLOAD_CLUSTERS ?= minerva-dev-wl2
WORKLOAD_FEATURES ?= database

dev-multicluster-up: ## Platform cluster + workload clusters (WORKLOAD_CLUSTERS), then the Helm stack wired to them
	$(MAKE) dev-cluster-up
	@set -e; for c in $(WORKLOAD_CLUSTERS); do \
		echo "==> workload cluster $$c"; \
		DEV_CLUSTER_ROLE=workload DEV_CLUSTER_NAME=$$c ./deploy/dev/cluster/up.sh; \
		WORKLOAD_FEATURES=$(WORKLOAD_FEATURES) DEV_CLUSTER_NAME=$$c deploy/dev/cluster/stack.sh workload; \
	done
	WORKLOAD_FEATURES=$(WORKLOAD_FEATURES) DEV_WORKLOAD_CLUSTERS="$(WORKLOAD_CLUSTERS)" DEV_PG_TX_POOLER=1 deploy/dev/cluster/stack.sh up

# Needs a logged-in Operator on the `kind` CLI profile and the port-forwards (`make dev-stack-forward`).
dev-multicluster-bootstrap: ## Like dev-stack-bootstrap, also registering the workload clusters' ServiceAccounts
	DEV_WORKLOAD_CLUSTERS="$(WORKLOAD_CLUSTERS)" deploy/dev/cluster/bootstrap.sh

dev-multicluster-down: ## Delete the workload clusters (WORKLOAD_CLUSTERS); the Platform cluster and its NATS state stay
	@set -e; for c in $(WORKLOAD_CLUSTERS); do kind delete cluster --name $$c; done
