##@ Vultr multi-cluster test environment (deploy/infra/vultr/README.md)

VULTR_INFRA := deploy/infra/vultr
# The first release's production layout: three nodes, two load balancers.
VULTR_HA := deploy/infra/vultr-ha

.PHONY: cloud-test-check cloud-test-plan cloud-test-up cloud-test-down ha-test-plan ha-test-up ha-test-down

# Runs from inside the directory: mise picks OpenTofu's version from its mise.toml.
cloud-test-check: ## Offline checks of the Vultr test environment (no credentials, no cost)
	cd $(VULTR_INFRA) && tofu init -backend=false -input=false >/dev/null && tofu fmt -check -recursive && tofu validate && tofu test
	cd $(VULTR_HA) && tofu init -backend=false -input=false >/dev/null && tofu fmt -check -recursive && tofu validate && tofu test
	flock tmp/air-build.lock go test -count=1 -p 1 ./deploy/helmfile/ ./deploy/infra/vultr/wire/ ./deploy/infra/vultr/values/ ./deploy/infra/vultr/autoscaling/ ./deploy/infra/vultr/phase1c/ ./deploy/infra/vultr-ha/

cloud-test-plan: ## Show what cloud-test-up would create (needs Vultr and Cloudflare credentials)
	cd $(VULTR_INFRA) && tofu init -input=false >/dev/null && tofu plan

cloud-test-up: ## Create the Vultr test VMs: STARTS BILLING (tofu asks before applying)
	cd $(VULTR_INFRA) && tofu init -input=false >/dev/null && tofu apply

cloud-test-down: ## Destroy everything cloud-test-up created (tofu asks first)
	cd $(VULTR_INFRA) && tofu destroy

ha-test-plan: ## Show what ha-test-up would create (needs Vultr and Cloudflare credentials)
	cd $(VULTR_HA) && tofu init -input=false >/dev/null && tofu plan

ha-test-up: ## Create the three nodes and two load balancers: STARTS BILLING (tofu asks before applying)
	cd $(VULTR_HA) && tofu init -input=false >/dev/null && tofu apply

ha-test-down: ## Destroy everything ha-test-up created (tofu asks first)
	cd $(VULTR_HA) && tofu destroy
