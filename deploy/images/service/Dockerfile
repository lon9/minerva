# Shared runtime image for the execution platform's Go services (orchestrator,
# build-controller, application-webhook and the *-admin services). The binary
# is built outside (make image-<service>) so the image is just that one static
# file on distroless/static, which carries CA certificates (Hydra, S3 and
# registry endpoints may be TLS) and a non-root user but no shell. For a multi-arch image
# the context holds one binary per platform under linux_<arch>/; there is no RUN
# step, so nothing is emulated (ADR-0144).
#
#   make image-orchestrator
FROM gcr.io/distroless/static-debian12:nonroot
ARG SERVICE
# Set by BuildKit to the architecture of the platform being built.
ARG TARGETARCH
# --chmod: the build host's umask (e.g. 077) must not leave the binary unreadable to the nonroot user.
COPY --chmod=755 linux_${TARGETARCH}/${SERVICE} /service
USER 65532:65532
ENTRYPOINT ["/service"]
