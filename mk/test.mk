##@ Build and test

# Matches the controller-runtime version in go.mod.
SETUP_ENVTEST_VERSION ?= v0.25.1
# Downloads kube-apiserver/etcd via setup-envtest on first use; no Docker needed.
ENVTEST_ASSETS = $$(go run sigs.k8s.io/controller-runtime/tools/setup-envtest@$(SETUP_ENVTEST_VERSION) use -p path)

.PHONY: build vet lint lint-changed lint-web fmt-web fmt-check test test-all test-unit test-integration test-e2e test-go \
	test-web test-web-console test-operator-console test-web-e2e test-ui-mock \
	envtest-assets test-crds test-admission test-orchestrator test-routing-controller test-dev-cluster

# `build`, `vet` and `test-go` compile the whole module (~25 services) and peak at several GB, which
# destabilises WSL2. Agents are blocked from running them (AGENTS.md); scope to the packages you changed.
build: ## Compile all Go packages (whole module; heavy)
	go build ./...

vet: ## Run go vet (whole module; heavy)
	go vet ./...

# golangci-lint type-checks every package it is given, so it is scoped like the commands above:
# `make lint PKG=./services/organization/...`. CI lints the whole module and fails on any finding;
# gofmt/goimports run as part of `golangci-lint run`.
lint: ## golangci-lint on PKG (required, e.g. PKG=./services/organization/...)
	@test -n "$(PKG)" || { echo "usage: make lint PKG=./services/<svc>/..."; exit 2; }
	golangci-lint run $(PKG)

# Packages with .go changes vs main: committed, staged, unstaged and untracked files all count.
lint-changed: ## golangci-lint on the Go packages changed vs main
	@base=$$(git merge-base HEAD main) && \
	pkgs=$$( { git diff --name-only --diff-filter=d "$$base" -- '*.go'; git ls-files -o --exclude-standard -- '*.go'; } \
		| xargs -r -n1 dirname | sort -u | while read -r d; do [ -d "$$d" ] && echo "./$$d"; done || true ) && \
	if [ -z "$$pkgs" ]; then echo "no changed Go packages vs main"; else echo "linting: $$pkgs"; golangci-lint run $$pkgs; fi

lint-web: ## Biome lint + format check for web/console, web/operator-console and web/packages (needs `make deps`)
	pnpm lint:web

fmt-web: ## Biome auto-fix (format + safe lint fixes) for the web workspaces (needs `make deps`)
	pnpm fmt:web

fmt-check: ## gofmt/goimports diff for PKG (required); prints nothing when clean
	@test -n "$(PKG)" || { echo "usage: make fmt-check PKG=./services/<svc>/..."; exit 2; }
	golangci-lint fmt --diff $(PKG)

test: vet test-unit test-web ## Fast default: no Docker required

test-all: vet test-go test-web test-web-e2e ## Everything, including Docker-dependent tiers

test-unit: ## Go unit tests (pkg/..., no external deps)
	go test ./pkg/...

test-integration: ## Go integration tests against real Postgres/Redis (db/..., requires Docker)
	go test ./db/...

test-e2e: ## Go cross-service E2E tests (e2e/..., requires Docker)
	go test ./e2e/...

test-go: ## All Go tests, every tier (requires Docker)
	go test ./...

test-web-console: ## Vitest for web/console
	pnpm --filter @minerva/web-console test

test-operator-console: ## Vitest for web/operator-console
	pnpm --filter @minerva/operator-console test

test-web: test-web-console test-operator-console ## Vitest for both web consoles

# Run `npm install` and `npx playwright install chromium` once in web/e2e first (web/e2e/README.md).
test-web-e2e: ## Playwright browser E2E for web/console (requires Docker)
	cd web/e2e && npm test

test-ui-mock: ## Playwright smoke tests against the mock-backed consoles (no Docker)
	pnpm test:ui-mock

envtest-assets: ## Print the KUBEBUILDER_ASSETS path
	@go run sigs.k8s.io/controller-runtime/tools/setup-envtest@$(SETUP_ENVTEST_VERSION) use -p path

test-crds: ## CRD schema validation suite against a real kube-apiserver (envtest)
	KUBEBUILDER_ASSETS="$(ENVTEST_ASSETS)" go test ./apis/...

test-admission: ## Admission policy suite against a real kube-apiserver (envtest)
	KUBEBUILDER_ASSETS="$(ENVTEST_ASSETS)" go test ./deploy/cluster/admission/...

test-orchestrator: ## Orchestrator envtest suite
	KUBEBUILDER_ASSETS="$(ENVTEST_ASSETS)" go test ./services/orchestrator/...

# Certificate/IngressRoute are stand-in CRDs here.
test-routing-controller: ## routing-controller envtest suite
	KUBEBUILDER_ASSETS="$(ENVTEST_ASSETS)" go test ./services/routing/ -run CustomDomainReconciler

# Skips if the cluster is not up (ADR-0081). The real-operator Database tests alone take about
# 5 minutes and CustomDomain about 5 more, so go test's default 10m timeout cuts the suite short.
test-dev-cluster: ## Post-deploy tenant isolation check against the running kind dev cluster
	go test ./e2e/devcluster/... -count=1 -v -timeout 45m
