# Web Console (Tenant Console) delivery image. Build context is the repo
# root (web-console-implementation-todo.md Phase 5): a static build stage
# plus a non-root nginx stage that serves the SPA and injects runtime
# config from env vars at container start (ADR-0016).
#
#   docker build -f deploy/images/web-console/Dockerfile -t web-console .

# The build output is static files, so it runs once on the build host's own
# architecture, whatever platforms the image is for (ADR-0144).
FROM --platform=$BUILDPLATFORM node:26-alpine AS build
WORKDIR /repo

# Copy only the package manifests first so `pnpm install` is cached across
# builds that only change application source, not dependencies. pnpm needs
# every workspace member's package.json present to validate the lockfile,
# even though only @minerva/web-console and its own dependencies get
# installed below.
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
# node 25+ images no longer ship corepack, so install the pnpm that package.json pins.
RUN npm install -g "pnpm@$(node -p "require('./package.json').packageManager.split('@')[1].split('+')[0]")"
COPY web/console/package.json web/console/package.json
COPY web/operator-console/package.json web/operator-console/package.json
COPY web/packages/ui/package.json web/packages/ui/package.json
COPY web/packages/auth/package.json web/packages/auth/package.json
COPY web/packages/i18n/package.json web/packages/i18n/package.json
COPY web/packages/api-client/package.json web/packages/api-client/package.json
COPY web/packages/docs-content/package.json web/packages/docs-content/package.json
COPY web/packages/mocks/package.json web/packages/mocks/package.json
COPY web/packages/shell/package.json web/packages/shell/package.json
RUN pnpm install --frozen-lockfile --filter @minerva/web-console...

COPY web/ web/
RUN pnpm --filter @minerva/web-console build

# Runs as non-root (USER below, port 8080), matching this repo's general
# security posture (e.g. the Node Agent's non-root socket ownership,
# deploy/helm/iam-nodeagent).
# The nginx project's own image: nginxinc/nginx-unprivileged was two months behind it, on an nginx with
# known vulnerabilities (2026-12). slim leaves out curl, libxml2 and libxslt, which static files do not need.
FROM nginx:1.31-alpine-slim
COPY deploy/images/web-console/nginx-main.conf /etc/nginx/nginx.conf
COPY deploy/images/web-console/nginx.conf /etc/nginx/conf.d/default.conf
COPY deploy/images/web-console/docker-entrypoint.d/40-generate-runtime-config.sh /docker-entrypoint.d/40-generate-runtime-config.sh

# The entrypoint writes config.json into the directory at every start as the
# non-root user (uid/gid 101). A plain COPY keeps the owner of a directory the
# base image already has (root); --link puts it in its own layer, so --chown
# covers the directory too, without a RUN step that would be emulated on a
# cross-platform build (ADR-0144).
COPY --link --chown=101:101 --from=build /repo/web/console/dist /usr/share/nginx/html
USER nginx
EXPOSE 8080
