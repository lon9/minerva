#!/usr/bin/env bash
# Applies gateway-bridge.yaml with the current WSL2 address as the host's. Run by
# `make dev-cluster-up` and scripts/dev-bootstrap.sh (the address changes whenever WSL
# restarts); safe to rerun.
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
host_ip=$(hostname -I | awk '{print $1}')
if [ -z "$host_ip" ]; then
  echo "could not determine the host address" >&2
  exit 1
fi
sed "s#__HOST_IP__#$host_ip#" "$HERE/gateway-bridge.yaml" | kubectl apply -f -
echo "gateway bridge: traefik.traefik.svc:8000 -> $host_ip:8000"
