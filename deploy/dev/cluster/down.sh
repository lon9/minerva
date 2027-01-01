#!/usr/bin/env bash
# Delete the dev cluster created by up.sh. Only touches the dev cluster's own
# kubeconfig, never the default one.
set -euo pipefail

CLUSTER=${DEV_CLUSTER_NAME:-minerva-dev}
STATE_DIR=${DEV_CLUSTER_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/minerva/dev-cluster}
KUBECONFIG_FILE=${DEV_CLUSTER_KUBECONFIG:-$STATE_DIR/kubeconfig}

kind delete cluster --name "$CLUSTER" --kubeconfig "$KUBECONFIG_FILE"
rm -f "$KUBECONFIG_FILE"

# The Tenant NATS operator/system keys live in the cluster's Secrets, so they are
# gone with it. Leaving tmp/nats-tenant/ and the nats-tenant volume behind makes
# scripts/pubsub-dev-nats treat the setup as complete and never recreate the
# Secrets (pubsub-admin then fails with "key not found"). Remove them together.
ROOT=$(cd "$(dirname "$0")/../../.." && pwd)
(cd "$ROOT" && docker compose --profile pubsub rm -sf nats-tenant) >/dev/null 2>&1 || true
docker volume rm "$(basename "$ROOT")_minerva-nats-tenant-data" >/dev/null 2>&1 || true
rm -rf "$ROOT/tmp/nats-tenant"
