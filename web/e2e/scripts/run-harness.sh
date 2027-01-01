#!/bin/sh
# Playwright's webServer command (see ../playwright.config.ts): builds the
# real web/console production bundle, then runs the Go harness
# (e2e/web_console_test.go's TestServeWebConsoleForPlaywright) that serves
# it same-origin alongside real Postgres/Redis/Hydra + IAM Admin. Requires
# Docker (testcontainers-go) - see ../README.md.
set -eu

cd "$(dirname "$0")/../../.."

pnpm --filter @minerva/web-console build
pnpm --filter @minerva/operator-console build

export MINERVA_E2E_SERVE=1
export MINERVA_E2E_WEB_CONSOLE_DIST="$(pwd)/web/console/dist"
export MINERVA_E2E_OPERATOR_CONSOLE_DIST="$(pwd)/web/operator-console/dist"
export MINERVA_E2E_PORT="${MINERVA_E2E_PORT:-4180}"
export MINERVA_E2E_OPERATOR_PORT="${MINERVA_E2E_OPERATOR_PORT:-4181}"

exec go test ./e2e/... -run '^TestServeWebConsoleForPlaywright$' -v -timeout 30m
