#!/usr/bin/env bash
# Stops docker-compose.yml's local dev infra. Data volumes are kept by
# default (Postgres/Hydra state survives); pass -v to also wipe them.
#
# Always includes the observability/audit/pubsub profiles so this tears down
# whatever dev-up.sh started (--observability, --audit, --pubsub, or none) instead
# of leaving profiled containers running and pinning the shared network.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

docker compose --profile observability --profile audit --profile pubsub down "$@"
