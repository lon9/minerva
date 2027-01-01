# Development image for a minerva workspace (agent-platform Phase 5b). It is run by a workspace,
# not deployed as a service: gVisor, uid 65532, HOME=/workspace, and no network unless the
# workspace was created with --internet. Everything a scoped `go vet` / `go test` / `buf lint`
# needs is baked in so the workspace can run offline.
#
# Build and register it with scripts/workspace-dev/build-image.sh, which stages the small context
# this file expects (the go.mod/go.sum files only, not the repository).
#
# git, curl, tar and gzip come with the golang image. There is no apt step: it fails under the
# rootless BuildKit the platform builds with (dpkg cannot replace libzstd1).

# Stage 1: fetch everything, then cut the module zips into layers of at most LAYER_BYTES. A
# registry on a small cluster (the Kind dev stack's SeaweedFS filer has a 1 GiB limit) holds a
# whole blob in memory, so one 0.8 GB layer is killed mid-push.
FROM golang:1.27.5-bookworm AS fetch
ARG BUF_VERSION=1.72.0
ARG SETUP_ENVTEST_VERSION=v0.25.1
ARG LAYER_BYTES=180000000
ENV GOPATH=/opt/go GOTOOLCHAIN=local GOFLAGS=-modcacherw
RUN case "$(uname -m)" in x86_64) a=x86_64;; aarch64) a=aarch64;; esac \
 && curl -fsSL "https://github.com/bufbuild/buf/releases/download/v${BUF_VERSION}/buf-Linux-${a}" -o /usr/local/bin/buf \
 && chmod 755 /usr/local/bin/buf
COPY go.work go.work.sum go.mod go.sum /src/
COPY proto/paas/go.mod proto/paas/go.sum /src/proto/paas/
COPY sdk/go/go.mod sdk/go/go.sum /src/sdk/go/
COPY apps/agent-orchestrator/go.mod apps/agent-orchestrator/go.sum /src/apps/agent-orchestrator/
RUN cd /src && GOPROXY=https://proxy.golang.org go install sigs.k8s.io/controller-runtime/tools/setup-envtest@${SETUP_ENVTEST_VERSION} \
 && /opt/go/bin/setup-envtest use -p path --bin-dir /opt/envtest > /opt/envtest.path \
 && GOPROXY=https://proxy.golang.org go mod download
# Only the module zips are kept, as a file:// module proxy: the extracted cache is five times
# larger and is rebuilt per workspace, for the modules the checked packages need.
RUN cd /opt/go/pkg/mod/cache/download \
 && find . -type f -printf '%s %p\n' | sort -k2 \
    | awk -v n="$LAYER_BYTES" '{s+=$1; print int(s/n)" "$2}' > /tmp/plan \
 && mkdir -p /parts/0 /parts/1 /parts/2 /parts/3 /parts/4 /parts/5 \
 && [ "$(cut -d' ' -f1 /tmp/plan | sort -un | tail -1)" -le 5 ] \
 && for p in $(cut -d' ' -f1 /tmp/plan | sort -un); do \
      grep "^$p " /tmp/plan | cut -d' ' -f2- | tar -cf - -T - | tar -xf - -C "/parts/$p"; \
    done \
 && chmod -R a+rX /parts /opt/envtest /opt/envtest.path /usr/local/bin/buf

# Stage 2: the image the workspace runs.
FROM golang:1.27.5-bookworm
COPY --from=fetch /usr/local/bin/buf /usr/local/bin/buf
COPY --from=fetch /opt/envtest /opt/envtest
COPY --from=fetch /opt/envtest.path /opt/envtest.path
# One COPY per part so each is its own layer. Stage 1 always creates parts 0 to 5 (empty ones
# make empty layers) and fails if the modules ever need more than 6 parts.
COPY --from=fetch /parts/0 /opt/goproxy
COPY --from=fetch /parts/1 /opt/goproxy
COPY --from=fetch /parts/2 /opt/goproxy
COPY --from=fetch /parts/3 /opt/goproxy
COPY --from=fetch /parts/4 /opt/goproxy
COPY --from=fetch /parts/5 /opt/goproxy

# /workspace is the emptyDir the platform mounts; the build and module caches go there. GOPROXY
# is the baked proxy, so the workspace needs no network.
ENV GOTOOLCHAIN=local GOFLAGS=-modcacherw \
    GOPROXY=file:///opt/goproxy \
    GOSUMDB=off \
    GOMODCACHE=/workspace/.cache/gomod \
    HOME=/workspace \
    GOCACHE=/workspace/.cache/go-build
WORKDIR /workspace
