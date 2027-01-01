##@ Container images

IMAGE_REGISTRY ?= ghcr.io/minerva
IMAGE_TAG ?= 0.1.0
REGISTRY_S3_CREDENTIALS_IMAGE ?= $(IMAGE_REGISTRY)/registry-s3-credentials:$(IMAGE_TAG)

# The services whose images the Helm charts deploy (deploy/helm/<service>; function-admin,
# function-invoker and function-trigger-dispatcher are all in deploy/helm/function), and
# cluster-verify-probe, which `minerva-operator clusters verify --probe-image` runs in Pods.
IMAGE_SERVICES := iam-admin iam-authz iam-nodeagent project-admin organization-admin mcp-adapter audit-admin audit-writer notification-admin notification-worker storage-admin storage-controller registry-admin orchestrator database-admin database-backup-credentials kv-admin workspace-admin alertmanager-bridge build-controller application-webhook application-admin config-admin build-admin release-admin function-admin workload-auth function-invoker function-trigger-dispatcher workloadobs-admin routing-admin routing-controller metering-admin pubsub-admin ai-admin secret-admin manifest-admin cluster-verify-probe

# Platforms to build (ADR-0144). The default is the host's architecture alone, loaded into
# the local Docker image store, which is what kind and redeploy.sh use. Naming several
# (PLATFORMS=linux/amd64,linux/arm64) writes an OCI archive to tmp/oci/<name>.tar, because
# a manifest list is meant for a registry: add IMAGE_OUTPUT=--push to publish it.
PLATFORMS ?= linux/$(shell go env GOHOSTARCH)

comma := ,
image_platforms = $(subst $(comma), ,$(PLATFORMS))
image_arches = $(patsubst linux/%,%,$(image_platforms))
IMAGE_OUTPUT ?=
# $(call image_output,<name>)
image_output = $(or $(IMAGE_OUTPUT),$(if $(filter 1,$(words $(image_platforms))),--load,--output type=oci$(comma)dest=tmp/oci/$(1).tar))
# No provenance attestation: it adds an unknown/unknown entry to the manifest list.
docker_build = docker buildx build --platform $(PLATFORMS) --provenance=false

# $(call go_cross_build,<cmd name>): Go cross-compiles on the host for each platform, so the
# Dockerfiles only COPY and no build step is emulated.
go_cross_build = set -e; for arch in $(image_arches); do \
	CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -o tmp/image-$(1)/linux_$$arch/$(1) ./cmd/$(1); \
	done

.PHONY: image-registry-s3-credentials image-web-console images

# To use an image in the kind cluster: `kind load docker-image <image> --name minerva-dev`.
image-registry-s3-credentials: ## Build zot's S3 credential sidecar image (ADR-0093)
	mkdir -p tmp/oci
	$(call go_cross_build,registry-s3-credentials)
	$(docker_build) $(call image_output,registry-s3-credentials) -t $(REGISTRY_S3_CREDENTIALS_IMAGE) \
		-f cmd/registry-s3-credentials/Dockerfile tmp/image-registry-s3-credentials

# Tagged $(IMAGE_REGISTRY)/<service>:$(IMAGE_TAG); <service> is one of IMAGE_SERVICES.
image-%: ## Build one service's image: make image-<service> [PLATFORMS=linux/amd64,linux/arm64]
	@test -d cmd/$* || { echo "no such service: cmd/$*"; exit 1; }
	mkdir -p tmp/oci
	$(call go_cross_build,$*)
	$(docker_build) $(call image_output,$*) --build-arg SERVICE=$* -t $(IMAGE_REGISTRY)/$*:$(IMAGE_TAG) \
		-f deploy/images/service/Dockerfile tmp/image-$*

image-web-console: ## Build the Web Console delivery image (static SPA + nginx; no Go binary)
	mkdir -p tmp/oci
	$(docker_build) $(call image_output,web-console) -t $(IMAGE_REGISTRY)/web-console:$(IMAGE_TAG) \
		-f deploy/images/web-console/Dockerfile .

images: $(addprefix image-,$(IMAGE_SERVICES)) image-web-console ## Build every IMAGE_SERVICES image and the Web Console image
