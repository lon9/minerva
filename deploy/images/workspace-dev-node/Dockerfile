# Node/pnpm development image for a minerva workspace (agent-platform Phase 5b), the counterpart of
# deploy/images/workspace-dev for web/ and sdk/typescript. Run by a workspace: gVisor, uid 65532,
# HOME=/workspace, no network unless the workspace was created with --internet.
#
# The pnpm store for pnpm-lock.yaml is baked in (`pnpm fetch`), so `pnpm install --offline` works
# without a network. Build and register it with scripts/workspace-dev/build-image.sh --node, which
# stages the context this file expects (package.json files, the lockfile, no sources).
#
# Layers are capped at LAYER_BYTES because a registry on a small cluster holds a whole blob in
# memory (see the Go image).

FROM node:26-bookworm AS fetch
ARG PNPM_VERSION=12.30.1
ARG LAYER_BYTES=150000000
RUN npm i -g pnpm@${PNPM_VERSION}
WORKDIR /src
COPY . .
RUN pnpm fetch --store-dir /opt/pnpm-store-full \
 && cd /opt/pnpm-store-full \
 && find . -type f -printf '%s %p\n' | sort -k2 \
    | awk -v n="$LAYER_BYTES" '{s+=$1; print int(s/n)" "$2}' > /tmp/plan \
 && mkdir -p /parts/0 /parts/1 /parts/2 /parts/3 /parts/4 /parts/5 \
 && [ "$(cut -d' ' -f1 /tmp/plan | sort -un | tail -1)" -le 5 ] \
 && for p in $(cut -d' ' -f1 /tmp/plan | sort -un); do \
      grep "^$p " /tmp/plan | cut -d' ' -f2- | tar -cf - -T - | tar -xf - -C "/parts/$p"; \
    done \
 && chmod -R a+rX /parts

FROM node:26-bookworm
ARG PNPM_VERSION=12.30.1
RUN npm i -g pnpm@${PNPM_VERSION} && chmod -R a+rX /usr/local/lib/node_modules
COPY --from=fetch /parts/0 /opt/pnpm-store
COPY --from=fetch /parts/1 /opt/pnpm-store
COPY --from=fetch /parts/2 /opt/pnpm-store
COPY --from=fetch /parts/3 /opt/pnpm-store
COPY --from=fetch /parts/4 /opt/pnpm-store
COPY --from=fetch /parts/5 /opt/pnpm-store
# The baked store is read-only for uid 65532; pnpm keeps its own state under HOME.
ENV HOME=/workspace \
    npm_config_store_dir=/opt/pnpm-store \
    npm_config_update_notifier=false
WORKDIR /workspace
