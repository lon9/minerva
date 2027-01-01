#!/usr/bin/env bash
# Installs the Storage Service's SeaweedFS backend (deploy/helm/seaweedfs, ADR-0061)
# on the dev cluster and registers it as the default StorageCell (with its
# credentials Secret) for storage-admin and storage-controller. Run by `make dev-cluster-up`; safe to
# rerun. The admin keys and the STS signing key are generated once and kept in
# the state dir, because a changed signing key invalidates outstanding
# credentials (deploy/helm/seaweedfs/README.md).
#
# The Go services run on the host, so the S3 gateway is reached through
# `kubectl port-forward` (Procfile: seaweedfs-s3-forward) on localhost:8333.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../../.." && pwd)
STATE_DIR=${DEV_CLUSTER_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/minerva/dev-cluster}
export KUBECONFIG=${DEV_CLUSTER_KUBECONFIG:-$STATE_DIR/kubeconfig}
SECRETS=$STATE_DIR/seaweedfs.env
ROLE_ARN=arn:aws:iam::role/TenantAccess
S3_ENDPOINT=http://localhost:8333
# What GetStorageCredentials hands to browsers/CLI/SDK: Traefik's local S3 ingress
# (deploy/dev/traefik/local/storage-s3-ingress-routers.yml) in front of the port-forward.
PUBLIC_S3_ENDPOINT=http://s3.localtest.me:8000
# The Console origins SeaweedFS lets call S3 from a browser (comma separated, no wildcard):
# the Vite dev server (make dev) and the Kind stack's Console behind Traefik's :8000 forward.
CONSOLE_ORIGIN=${CONSOLE_ORIGIN:-http://localhost:5173,http://localhost:8000}

mkdir -p "$STATE_DIR"
if [ ! -f "$SECRETS" ]; then
  umask 077
  {
    echo "S3_ACCESS_KEY=$(openssl rand -hex 10)"
    echo "S3_SECRET_KEY=$(openssl rand -hex 20)"
    echo "STS_SIGNING_KEY=$(openssl rand -base64 32)"
  } >"$SECRETS"
fi
# The platform Postgres archives to its own bucket with a static key that reaches nothing else
# (deploy/helm/postgres `backup`). Added to a state file written before this existed.
POSTGRES_BACKUP_BUCKET=postgres-backups
if ! grep -q '^POSTGRES_BACKUP_ACCESS_KEY=' "$SECRETS"; then
  {
    echo "POSTGRES_BACKUP_ACCESS_KEY=$(openssl rand -hex 10)"
    echo "POSTGRES_BACKUP_SECRET_KEY=$(openssl rand -hex 20)"
  } >>"$SECRETS"
fi
# A read-only key for backup-replicator, for an installation with an off-cluster replica
# (deploy/infra/vultr/wire/offcluster.sh). Once made it stays in the identity list.
if [ -n "${SEAWEEDFS_REPLICA_KEY:-}" ] && ! grep -q '^BACKUP_REPLICA_ACCESS_KEY=' "$SECRETS"; then
  {
    echo "BACKUP_REPLICA_ACCESS_KEY=$(openssl rand -hex 10)"
    echo "BACKUP_REPLICA_SECRET_KEY=$(openssl rand -hex 20)"
  } >>"$SECRETS"
fi
# shellcheck source=/dev/null
source "$SECRETS"

kubectl create namespace paas-storage --dry-run=client -o yaml | kubectl apply -f -
kubectl label namespace paas-storage app.kubernetes.io/part-of=minerva \
  pod-security.kubernetes.io/enforce=baseline --overwrite

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
python3 - "$tmp" "$S3_ACCESS_KEY" "$S3_SECRET_KEY" "$STS_SIGNING_KEY" "$ROOT/deploy/helm/seaweedfs/iam.example.json" \
  "$POSTGRES_BACKUP_ACCESS_KEY" "$POSTGRES_BACKUP_SECRET_KEY" "$POSTGRES_BACKUP_BUCKET" \
  "${BACKUP_REPLICA_ACCESS_KEY:-}" "${BACKUP_REPLICA_SECRET_KEY:-}" <<'PY'
import json, sys
out, ak, sk, signing, example, pg_ak, pg_sk, pg_bucket, replica_ak, replica_sk = sys.argv[1:]
identities = [
              {"name": "admin",
               "credentials": [{"accessKey": ak, "secretKey": sk}],
               "actions": ["Admin", "Read", "List", "Tagging", "Write"]},
              {"name": "postgres-backup",
               "credentials": [{"accessKey": pg_ak, "secretKey": pg_sk}],
               "actions": [f"{a}:{pg_bucket}" for a in ("Read", "List", "Tagging", "Write")]}]
if replica_ak:
    identities.append({"name": "backup-replicator",
                       "credentials": [{"accessKey": replica_ak, "secretKey": replica_sk}],
                       "actions": [f"{a}:{b}" for b in ("sys-database-backups", pg_bucket) for a in ("Read", "List")]})
json.dump({"identities": identities}, open(f"{out}/s3.json", "w"))
iam = json.load(open(example))
iam["sts"]["signingKey"] = signing
json.dump(iam, open(f"{out}/iam.json", "w"))
PY
# A filer reads s3.json only at start, so a running one must restart to learn a changed identity list.
s3_before=$(kubectl -n paas-storage get secret seaweedfs-s3 -o jsonpath='{.data.s3\.json}' 2>/dev/null || true)
kubectl -n paas-storage create secret generic seaweedfs-s3 \
  --from-file=s3.json="$tmp/s3.json" --from-file=iam.json="$tmp/iam.json" \
  --dry-run=client -o yaml | kubectl apply -f -
s3_after=$(kubectl -n paas-storage get secret seaweedfs-s3 -o jsonpath='{.data.s3\.json}')

# The filer needs the seaweedfs-s3 Secret to start, so the chart goes in after it.
# Node address ranges that reach the S3 port directly: on Kind, workload clusters through a
# NodePort. Set it empty where they come through Traefik (deploy/infra/vultr).
S3_CLIENT_CIDRS=${SEAWEEDFS_S3_CLIENT_CIDRS-172.16.0.0/12}
# Not --set key={}: Helm reads that as a list holding one empty string.
cidr_args=()
[ -z "$S3_CLIENT_CIDRS" ] || cidr_args=(--set "networkPolicy.s3ClientCIDRs={$S3_CLIENT_CIDRS}")
# A values file of the installation's own (a dedicated Storage cluster: deploy/cluster/storage-cluster/
# seaweedfs-values.yaml), applied before the flags above.
values_args=()
[ -z "${SEAWEEDFS_VALUES_FILE:-}" ] || values_args=(-f "$SEAWEEDFS_VALUES_FILE")
helm upgrade --install seaweedfs "$ROOT/deploy/helm/seaweedfs" --namespace paas-storage \
  ${values_args[@]+"${values_args[@]}"} \
  --set-string allowedOrigin="${CONSOLE_ORIGIN//,/\\,}" \
  ${cidr_args[@]+"${cidr_args[@]}"}

# Up to three of each start one after another, and the first start pulls the image.
kubectl -n paas-storage rollout status statefulset/seaweedfs-master --timeout=600s
kubectl -n paas-storage rollout status statefulset/seaweedfs-volume --timeout=600s
if [ -n "$s3_before" ] && [ "$s3_before" != "$s3_after" ]; then
  kubectl -n paas-storage rollout restart statefulset/seaweedfs-filer
fi
kubectl -n paas-storage rollout status statefulset/seaweedfs-filer --timeout=600s

# The platform Postgres' bucket (created with the admin identity; its key may touch only this one).
# Idempotent: an existing bucket is left as it is.
if ! kubectl -n paas-storage exec seaweedfs-filer-0 -- sh -c \
  'echo s3.bucket.list | weed shell -master=seaweedfs-master:9333 -filer=localhost:8888' | grep -q "$POSTGRES_BACKUP_BUCKET"; then
  kubectl -n paas-storage exec seaweedfs-filer-0 -- sh -c \
    "echo 's3.bucket.create -name $POSTGRES_BACKUP_BUCKET' | weed shell -master=seaweedfs-master:9333 -filer=localhost:8888"
fi

# Set where the `storage-cell` release, not this script, registers the cell: a Storage cluster apart
# from the Platform (stack.sh storage), and a Platform installed by helmfile (deploy/infra/vultr), which
# has no StorageCell CRD yet when this runs.
if [ -n "${SKIP_STORAGE_CELL:-}" ]; then
  echo "SeaweedFS ready on this cluster; no StorageCell registered here (a separate Storage cluster: set DEV_STORAGE_CLUSTER on the Platform)"
  exit 0
fi

# The host-run storage-admin/storage-controller read the default StorageCell and its Secret from the
# cluster (ADR-0148), like the in-cluster ones. Here the cell points at the port-forward; stack.sh's
# `storage-cell` release replaces it (pre_install_storage_cell) with the in-cluster endpoints.
kubectl create namespace storage --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl -n storage create secret generic storage-cell-default \
  --from-literal=s3-access-key="$S3_ACCESS_KEY" --from-literal=s3-secret-key="$S3_SECRET_KEY" \
  --from-literal=sts-access-key="$S3_ACCESS_KEY" --from-literal=sts-secret-key="$S3_SECRET_KEY" \
  --from-literal=sts-role-arn="$ROLE_ARN" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
if ! kubectl get storagecell default -o jsonpath='{.metadata.labels.app\.kubernetes\.io/managed-by}' 2>/dev/null | grep -q Helm; then
  kubectl apply -f - >/dev/null <<CELL
apiVersion: paas.dev/v1beta1
kind: StorageCell
metadata:
  name: default
spec:
  s3Endpoint: $S3_ENDPOINT
  stsEndpoint: $S3_ENDPOINT
  publicS3Endpoint: $PUBLIC_S3_ENDPOINT
  credentialsSecretRef: {name: storage-cell-default, namespace: storage}
CELL
fi
echo "SeaweedFS ready; the default StorageCell and its Secret are in the cluster (restart make dev FEATURES=application to pick them up)"
