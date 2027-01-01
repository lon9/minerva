#!/usr/bin/env bash
# Brings the cluster's Traefik CRDs (traefik.io) to the ones of the Traefik chart that
# deploy/helm/traefik vendors. Idempotent. Needs kubectl pointed at the cluster.
#
# Why this exists: Helm installs a chart's crds/ on the first install only and never upgrades
# them. After a Traefik chart bump the cluster keeps the old CRDs, and a field the new Traefik or
# our generated Middlewares use may be pruned silently. Run this BEFORE `helm upgrade` of the
# traefik release whenever deploy/helm/traefik/Chart.yaml moves to a new chart version.
#
#   deploy/cluster/traefik-crds/apply.sh                 # the vendored chart's CRDs
#   DRY_RUN=1 deploy/cluster/traefik-crds/apply.sh       # what the server would change, nothing applied
#   deploy/cluster/traefik-crds/apply.sh path/to/traefik-X.Y.Z.tgz
#
# Only the traefik.io CRDs are applied. The chart also ships hub.traefik.io CRDs for Traefik Hub,
# which nothing here runs. They are applied server-side (the CRDs outgrow the last-applied
# annotation of a client-side apply) with their own field manager, so the next run takes over
# whatever an earlier one owned.
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../../.." && pwd)
CHART=$ROOT/deploy/helm/traefik

archive=${1:-}
if [ -z "$archive" ]; then
  # The upstream chart's version is the one dependency of our wrapper chart.
  version=$(awk '/^dependencies:/ {d=1} d && /^[[:space:]]+version:/ {print $2; exit}' "$CHART/Chart.yaml")
  [ -n "$version" ] || { echo "no dependency version in $CHART/Chart.yaml" >&2; exit 1; }
  archive=$CHART/charts/traefik-$version.tgz
  if [ ! -f "$archive" ]; then
    # charts/ is gitignored: fetch the dependency the way stack.sh does.
    helm repo add traefik https://traefik.github.io/charts >/dev/null 2>&1 || true
    helm repo update traefik >/dev/null
    helm dependency build "$CHART" >/dev/null
  fi
fi
[ -f "$archive" ] || { echo "chart archive not found: $archive" >&2; exit 1; }

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
tar -xzf "$archive" -C "$tmp" traefik/crds

files=()
for f in "$tmp"/traefik/crds/traefik.io_*.yaml; do
  [ -f "$f" ] && files+=(-f "$f")
done
# An archive without them is the wrong archive, not "nothing to update".
[ "${#files[@]}" -gt 0 ] || { echo "no traefik.io CRDs in $archive" >&2; exit 1; }

args=(apply --server-side --force-conflicts --field-manager=minerva-traefik-crds)
[ -z "${DRY_RUN:-}" ] || args+=(--dry-run=server)
echo "==> Traefik CRDs from $(basename "$archive")${DRY_RUN:+ (server dry run)}"
kubectl "${args[@]}" "${files[@]}"
if [ -z "${DRY_RUN:-}" ]; then
  kubectl wait --for=condition=Established --timeout=60s crd/middlewares.traefik.io crd/ingressroutes.traefik.io
fi
