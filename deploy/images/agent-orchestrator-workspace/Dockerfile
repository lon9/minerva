# Workspace image (WORKSPACE_IMAGE) for agent-orchestrator working on this repository, limited to
# the module apps/agent-orchestrator. A workspace has no network, so Go, the modules, a warm build
# cache, a Postgres server for the module's database tests and python3 (one test uses it) are inside. The commands that use
# them are in /.agent-orchestrator.yaml.
#
# Build it with build.sh, which stages the context (the sources of three modules, nothing else).
# Built with Docker: apt-get does not work under the platform's rootless BuildKit.
FROM golang:1.27.5-bookworm AS go

FROM postgres:18-bookworm
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates git python3 \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --uid 65532 --no-create-home --home-dir /workspace workspace
COPY --from=go /usr/local/go /usr/local/go
# CGO is off because there is no C compiler.
ENV PATH=/usr/local/go/bin:/usr/lib/postgresql/18/bin:$PATH \
    CGO_ENABLED=0 \
    GOTOOLCHAIN=local \
    GOMODCACHE=/opt/go/mod \
    GOCACHE=/opt/go-cache
COPY . /opt/src
# Fetch the modules and fill the build cache, then drop the sources: a run works on its own clone.
RUN cd /opt/src/apps/agent-orchestrator \
 && GOWORK=off go mod download \
 && GOWORK=off go vet ./... \
 && GOWORK=off go test -p 2 -c -o /dev/null ./... \
 && rm -rf /opt/src \
 && chown -R 65532:65532 /opt/go-cache
ENV GOPROXY=off GOSUMDB=off
USER 65532
ENTRYPOINT []
CMD ["bash"]
