# Convenience wrapper around this repo's existing scripts/tooling
# (scripts/*.sh, goreman's Procfile, docker-compose.yml, go test, pnpm).
# Run `make help` for a list of targets. See docs/CONTRIBUTING.md for the full
# explanation and caveats behind each step (Docker/WSL2, seeding, etc.).
#
# The targets live in mk/, one file per concern:
#   features.mk  FEATURES: which opt-in services/add-ons `make dev-up|dev|dev-cluster-up` bring up
#   dev.mk       host-run stack: docker-compose infra + goreman (`make dev`)
#   cluster.mk   kind dev cluster, its add-ons, and the in-cluster Helm stack (`dev-stack-*`)
#   codegen.mk   generated code and docs, CLI build
#   image.mk     container images
#   cloud.mk     Vultr multi-cluster test environment (deploy/infra/vultr)
#   test.mk      build, vet and tests

SHELL := /usr/bin/env bash
.DEFAULT_GOAL := help

include mk/features.mk
include mk/dev.mk
include mk/cluster.mk
include mk/codegen.mk
include mk/image.mk
include mk/test.mk
include mk/cloud.mk

.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*?## "} \
		/^##@/ {printf "\n\033[1m%s\033[0m\n", substr($$0, 5)} \
		/^[a-zA-Z0-9_%-]+:.*?## / {printf "  \033[36m%-24s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)
