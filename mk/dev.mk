##@ Local dev (host-run services, goreman)

# goreman process names started by `make dev`; FEATURES only ever appends to it. notification-worker/notification-admin and organization-admin are in this
# list (not opt-in like audit-writer/audit-admin): Project Service's CreateProject calls
# notification-worker unconditionally and rolls back the new project if that call fails (Procfile's
# notification-worker entry), and since Phase 5 (docs/todo/organization-service-implementation-todo.md)
# CreateProject/ListProjects also call organization-admin's OrganizationPlatformAdminService
# unconditionally (fail-closed, ADR-0058), so both must always be running alongside project-admin.
DEV_PROCS := iam-authz iam-nodeagent iam-admin project-admin notification-worker notification-admin organization-admin mcp-adapter web-console operator-console traefik

.PHONY: hooks doctor debug-ui deps dev-up dev-down dev-down-v seed dev-bootstrap dev dev-stop

hooks: ## Enable the repo's git hooks (.githooks): auto sign-off for DCO, gofmt check on staged Go files
	git config core.hooksPath .githooks

doctor: ## Check tools, Docker, .env drift and (if present) the kind stack's port-forwards
	@./scripts/doctor.sh

deps: ## Install Go module deps and JS workspace deps (pnpm)
	go mod download
	pnpm install

# FEATURES=audit starts ClickHouse and applies the Audit Log schema; pubsub starts the Tenant NATS
# (needs KUBECONFIG of `make dev-cluster-up`); o11y starts otel-collector, Jaeger (:16686) and
# Prometheus (:9090).
dev-up: ## Start Postgres/Valkey/NATS/Hydra and apply migrations (FEATURES: audit pubsub o11y)
	./scripts/dev-up.sh $(DEV_UP_FLAGS)

dev-down: ## Stop local dev infra (keeps data volumes)
	./scripts/dev-down.sh

dev-down-v: ## Stop local dev infra and wipe data volumes
	./scripts/dev-down.sh -v

# Rerun only if AllPermissionKeys changes. Needs `minerva-operator auth login`
# (docs/CONTRIBUTING.md's Full stack walkthrough).
seed: ## Register IAM's permission_keys and seed the Admin basic role (one-time)
	go run ./cli-operator/cmd/minerva-operator bootstrap seed-iam-permissions

# Idempotent. Seeds and trusts the ServiceAccounts of IAM Admin, Project, Notification, Organization
# and every opt-in service that is up (Audit Log, registry, the execution platform admins, Routing,
# PubSub, Metering, AI), writes their Hydra creds into .env, pauses once for a `make dev` restart if
# any credential changed, then pulls their catalogs (scripts/dev-bootstrap.sh). Notification
# Service's step is not optional: CreateProject fails until it has run. Needs `make dev` running in
# another terminal and `minerva-operator auth login`.
dev-bootstrap: ## Create and trust the running services' ServiceAccounts, write creds to .env, pull catalogs
	./scripts/dev-bootstrap.sh

# FEATURES adds opt-in services (hot-reloaded via air); each needs its `make dev-up` /
# `make dev-cluster-up` prerequisite (features.mk), then rerun `make dev-bootstrap` once up.
dev: ## Run the core services + both web consoles under goreman, foreground (FEATURES: see mk/features.mk)
	$(FEATURE_DEV_ENV) goreman start $(DEV_PROCS) $(FEATURE_PROCS)

# A no-op when `make dev` isn't running. Leaves the goreman supervisor itself alive.
dev-stop: ## Stop all goreman-managed dev servers started by `make dev`
	@goreman run stop-all || echo "No dev servers running (goreman isn't listening on :8555 - was 'make dev' started?)"

# MSW + a mock IdP in the Vite dev servers (web/packages/mocks); no Postgres/Hydra. Use `localhost`,
# not 127.0.0.1: the mock IdP's iss comes from the Host header. See web/e2e/README.md.
debug-ui: ## Web Console (:5173) + Operator Console (:5174) on mock data, no backend
	pnpm debug:ui
