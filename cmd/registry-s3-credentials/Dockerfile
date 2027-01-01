# The binary is built outside (make image-registry-s3-credentials) so the image
# is just that one static file: no shell or curl, which is why the startup probe
# is `registry-s3-credentials probe` (ADR-0093 Decision 5).
FROM scratch
# Set by BuildKit to the architecture of the platform being built.
ARG TARGETARCH
COPY --chmod=0555 linux_${TARGETARCH}/registry-s3-credentials /registry-s3-credentials
USER 65532:65532
ENTRYPOINT ["/registry-s3-credentials"]
