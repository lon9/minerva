# The image of the workspace the agent works in. A workspace has no network, so add here
# whatever the repository needs to build and test.
FROM alpine:3.22
RUN apk add --no-cache bash coreutils git
USER 65532
