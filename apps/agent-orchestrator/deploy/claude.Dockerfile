# The orchestrator Application with the claude program, for AGENT_ENGINE=claude. It is for working
# on your own repositories with your own account: do not publish it. Its build context is staged by
# deploy/build-images.sh --claude.
FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY . .
RUN cd apps/agent-orchestrator && GOWORK=off CGO_ENABLED=0 go build -trimpath -o /agent-orchestrator ./cmd/agent-orchestrator

# After changing the version, run the tests of README.md ("claude" section) in the new image: what
# keeps the program from reading the Application's files is not documented and may change.
FROM alpine:3.22 AS claude
ARG CLAUDE_VERSION=2.1.327
ARG CLAUDE_SHA512_X64=1a1c6f68ac5948d4853b218fdc3c26f90a07cf68794cc98e34df865dbe311f8b5b593e409efa024fa3fadabdf8d9f4dd1a8a275448a0107d5b9e47002cdccb3b
ARG CLAUDE_SHA512_ARM64=cd544a67521d30ebe6ecce18d0522e258d60dc15a7a465543aff05bbc9061d893459b9044b5064b891b43bfe89cddf8b86469d126072a73d2875b1aabe8a83fb
RUN case "$(uname -m)" in \
      x86_64) arch=x64 sum=$CLAUDE_SHA512_X64 ;; \
      aarch64) arch=arm64 sum=$CLAUDE_SHA512_ARM64 ;; \
      *) echo "no claude for $(uname -m)" >&2; exit 1 ;; \
    esac \
 && name="claude-code-linux-$arch-musl" \
 && wget -q -O /claude.tgz "https://registry.npmjs.org/@anthropic-ai/$name/-/$name-$CLAUDE_VERSION.tgz" \
 && echo "$sum  /claude.tgz" | sha512sum -c - \
 && tar -xzf /claude.tgz -C / package/claude \
 && chown root:root /package/claude && chmod 755 /package/claude

FROM alpine:3.22
# tini collects the processes that git and claude leave behind when their parent has ended.
RUN apk add --no-cache ca-certificates git tini
COPY --from=claude /package/claude /usr/local/bin/claude
COPY --from=build /agent-orchestrator /usr/local/bin/agent-orchestrator
# The same uid as a workspace, so both can use the repositories on the shared Volume.
USER 65532
ENV HOME=/tmp
ENTRYPOINT ["/sbin/tini", "--", "/usr/local/bin/agent-orchestrator"]
