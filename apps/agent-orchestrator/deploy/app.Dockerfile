# The orchestrator Application. Its build context is staged by deploy/build-images.sh.
FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY . .
RUN cd apps/agent-orchestrator && GOWORK=off CGO_ENABLED=0 go build -trimpath -o /agent-orchestrator ./cmd/agent-orchestrator

FROM alpine:3.22
# tini collects the processes that git and claude leave behind when their parent has ended.
RUN apk add --no-cache ca-certificates git tini
COPY --from=build /agent-orchestrator /usr/local/bin/agent-orchestrator
# The same uid as a workspace, so both can use the repositories on the shared Volume.
USER 65532
ENV HOME=/tmp
ENTRYPOINT ["/sbin/tini", "--", "/usr/local/bin/agent-orchestrator"]
