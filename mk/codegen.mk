##@ Generated code, docs and CLI

CONTROLLER_GEN ?= go run sigs.k8s.io/controller-tools/cmd/controller-gen@v0.22.0

.PHONY: generate-crds sync-crd-chart build-cli docs docs-check

# Dev-time only tool. The controller-gen version matches the controller-runtime version in go.mod.
generate-crds: ## Regenerate CRD deepcopy (apis/) and CRD YAML (config/crd/bases) via controller-gen
	$(CONTROLLER_GEN) object paths=./apis/...
	$(CONTROLLER_GEN) crd paths=./apis/... output:crd:artifacts:config=config/crd/bases
	$(MAKE) sync-crd-chart

sync-crd-chart: ## Copy config/crd/bases into deploy/helm/paas-crds/templates, adding helm.sh/resource-policy: keep
	rm -f deploy/helm/paas-crds/templates/*.yaml
	for f in config/crd/bases/*.yaml; do \
		awk '{print} /^  annotations:$$/ {print "    helm.sh/resource-policy: keep"}' $$f > deploy/helm/paas-crds/templates/$$(basename $$f); \
	done

build-cli: ## Cross-compile the minerva CLI into dist/
	./scripts/build-cli.sh

# Output goes to web/packages/docs-content/generated (docs/design/docs-portal-design.md).
docs: ## Regenerate API/CLI/MCP/SDK reference docs
	buf generate
	./scripts/generate-api-docs.sh
	go run ./cli/cmd/minerva-docgen
	go run ./cli-operator/cmd/minerva-operator-docgen
	go run ./services/mcp-adapter/cmd/mcp-docgen
	./scripts/generate-sdk-docs.sh

# Read-only and Go-free (python3 only): safe to run anywhere. CI runs the same target (docs-drift job).
# Baseline of known violations: scripts/docs-links-baseline.txt (see the script header).
docs-check: ## Detect broken Markdown links/anchors, missing inline-code repo paths, docs absent from docs/README.md, and ADRs out of step with docs/adr/README.md
	python3 -I scripts/check-docs-links.py
