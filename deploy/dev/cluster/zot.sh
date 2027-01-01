#!/usr/bin/env bash
# For the host-run stack (`make dev FEATURES=application`) only; the Kind Helm stack (stack.sh) installs the zot
# chart instead, and the two must not share a cluster (same object names).
# Installs zot (the OCI registry behind registry-admin) on the dev cluster and
# writes the REGISTRY_ADMIN_* / BUILD_CONTROLLER_REGISTRY_* settings into .env,
# so `make dev FEATURES=application` can run registry-admin and build-controller pushes go
# through registry-admin's token endpoint into a real zot. Run by
# scripts/dev-bootstrap.sh; safe to rerun.
#
# The token signing key is generated once and kept in the state dir (a changed
# key invalidates outstanding tokens and needs a zot restart). zot keeps blobs
# in the SeaweedFS bucket below, using the SeaweedFS admin key (see zot.yaml for
# why the production credential sidecar is not used here). The bucket is created
# directly: registry-admin runs without a Storage address in dev, so nothing
# else provisions it.
#
# Kubelet pulls: each node gets a plain-HTTP hosts.toml for zot's ClusterIP. The pull
# credential is the Pod's own token via credential-provider.sh (ADR-0132).
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../../.." && pwd)
HERE=$ROOT/deploy/dev/cluster
# shellcheck source=versions.env
source "$HERE/versions.env"
STATE_DIR=${DEV_CLUSTER_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/minerva/dev-cluster}
export KUBECONFIG=${DEV_CLUSTER_KUBECONFIG:-$STATE_DIR/kubeconfig}
ENV_FILE=${ENV_FILE:-$ROOT/.env}
BUCKET=sys-registry-blobs
# Token `service` claim: registry-admin signs it, zot and build-controller must
# present the same string. Any fixed name works; it is not resolved as a host.
TOKEN_SERVICE=minerva-dev-registry
TOKEN_REALM=http://localhost:8103/token
# zot advertises this realm in its 401 challenge and containerd on the kind nodes follows it
# for kubelet pulls. "localhost" there is the node itself, so use Docker Desktop's name for
# the host (the WSL side cannot resolve it, hence a separate value from TOKEN_REALM).
NODE_TOKEN_REALM=http://host.docker.internal:8103/token
ZOT_FORWARD_PORT=5050

kubectl get namespace registry >/dev/null 2>&1 || kubectl create namespace registry
[ -f "$STATE_DIR/seaweedfs.env" ] || { echo "run deploy/dev/cluster/storage.sh first ($STATE_DIR/seaweedfs.env is missing)" >&2; exit 1; }
# shellcheck source=/dev/null
source "$STATE_DIR/seaweedfs.env"

KEY=$STATE_DIR/registry-token-key.pem
CERT=$STATE_DIR/registry-token-cert.pem
if [ ! -f "$KEY" ] || [ ! -f "$CERT" ]; then
  umask 077
  openssl ecparam -name prime256v1 -genkey -noout -out "$KEY"
  openssl req -new -x509 -key "$KEY" -out "$CERT" -days 3650 -subj "/CN=minerva-dev-registry"
fi

# Create the blob bucket in the filer (the S3 gateway rejected curl's SigV4
# signature, and weed shell needs no host port-forward). Idempotent.
out=$(kubectl -n paas-storage exec seaweedfs-filer-0 -- sh -c \
  "echo 's3.bucket.create -name $BUCKET' | weed shell -master=seaweedfs-master.paas-storage.svc:9333" 2>&1 || true)
case "$out" in
  *"created bucket"*|*"already exists"*) ;;
  *) echo "creating bucket $BUCKET failed: $out" >&2; exit 1 ;;
esac

kubectl -n registry create secret generic zot-token-cert --from-file=tls.crt="$CERT" \
  --dry-run=client -o yaml | kubectl apply -f -
sed -e "s#__ZOT_IMAGE__#$ZOT_IMAGE#" -e "s#__BUCKET__#$BUCKET#" \
  -e "s#__S3_ACCESS_KEY__#$S3_ACCESS_KEY#" -e "s#__S3_SECRET_KEY__#$S3_SECRET_KEY#" \
  -e "s#__TOKEN_REALM__#$NODE_TOKEN_REALM#" -e "s#__TOKEN_SERVICE__#$TOKEN_SERVICE#" \
  "$HERE/zot.yaml" | kubectl apply -f -
kubectl -n registry rollout restart deploy/zot >/dev/null
kubectl -n registry rollout status deploy/zot --timeout=180s
zot_ip=$(kubectl -n registry get svc zot -o jsonpath='{.spec.clusterIP}')

# kubelet pulls of Application images: zot serves plain HTTP on its ClusterIP, so
# containerd on each node needs a hosts.toml for it (kind's config has no registry
# config_path by default). containerd restarts only when its config changes.
CLUSTER=${DEV_CLUSTER_NAME:-minerva-dev}
for n in "$CLUSTER-control-plane" "$CLUSTER-worker"; do
  if ! docker exec "$n" grep -q 'config_path' /etc/containerd/config.toml; then
    docker exec "$n" sh -c "printf '%s\n' '[plugins.\"io.containerd.grpc.v1.cri\".registry]' '  config_path = \"/etc/containerd/certs.d\"' >> /etc/containerd/config.toml"
    docker exec "$n" systemctl restart containerd
  fi
  docker exec "$n" mkdir -p "/etc/containerd/certs.d/$zot_ip:5000"
  docker exec "$n" sh -c "printf '%s\n' 'server = \"http://$zot_ip:5000\"' '[host.\"http://$zot_ip:5000\"]' '  capabilities = [\"pull\", \"resolve\"]' > '/etc/containerd/certs.d/$zot_ip:5000/hosts.toml'"
done

set_env_var() {
  local key=$1 value=$2
  if grep -q "^${key}=" "$ENV_FILE"; then
    sed -i.bak "s|^${key}=.*|${key}=${value}|" "$ENV_FILE" && rm -f "$ENV_FILE.bak"
  else
    printf '%s=%s\n' "$key" "$value" >>"$ENV_FILE"
  fi
}
if [ -f "$ENV_FILE" ]; then
  set_env_var REGISTRY_ADMIN_ZOT_URL "http://localhost:$ZOT_FORWARD_PORT"
  set_env_var REGISTRY_ADMIN_TOKEN_SERVICE "$TOKEN_SERVICE"
  set_env_var REGISTRY_ADMIN_TOKEN_REALM "$TOKEN_REALM"
  set_env_var REGISTRY_ADMIN_SIGNING_KEY_PATH "$KEY"
  set_env_var REGISTRY_ADMIN_HYDRA_PUBLIC_URL "http://localhost:4444"
  set_env_var REGISTRY_ADMIN_JWKS_URL "http://localhost:4444/.well-known/jwks.json"
  set_env_var REGISTRY_ADMIN_JWT_ISSUER "http://localhost:4444/"
  set_env_var REGISTRY_ADMIN_JWT_AUDIENCE "minerva-gateway"
  # Build pushes reach zot by ClusterIP (10.0.0.0/8 is treated as insecure by
  # crane, so no node-side registry config); rerun after recreating the Service.
  set_env_var BUILD_CONTROLLER_REGISTRY_HOST "$zot_ip:5000"
  set_env_var BUILD_CONTROLLER_REGISTRY_PLAIN_HTTP true
  set_env_var BUILD_CONTROLLER_REGISTRY_TOKEN_URL "$TOKEN_REALM"
  set_env_var BUILD_CONTROLLER_REGISTRY_TOKEN_SERVICE "$TOKEN_SERVICE"
  set_env_var BUILD_CONTROLLER_REGISTRY_ADMIN_ADDR localhost:8000
  echo "zot ready at $zot_ip:5000; REGISTRY_ADMIN_* and BUILD_CONTROLLER_REGISTRY_* written to $ENV_FILE (restart make dev FEATURES=application to pick them up)"
else
  echo "zot ready at $zot_ip:5000; $ENV_FILE not found, so REGISTRY_ADMIN_* were not written"
fi
