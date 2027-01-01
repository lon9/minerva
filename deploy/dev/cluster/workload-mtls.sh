#!/usr/bin/env bash
# Certificates for the Traefik workload entryPoint's mutual-TLS gRPC route to IAM Authz
# (deploy/helm/traefik/dynamic/workload-platform-routers.yml, docs/todo/multi-cluster-helm-implementation-todo.md
# Phase 4). Two independent CAs, so a client certificate can never pass as a server certificate:
#   server  -> server-ca.crt, server.crt, server.key   (SAN iam-authz.minerva.example, otlp.minerva.example)
#   client <cluster-id> -> client-ca.crt, client-<id>.crt, client-<id>.key
# Idempotent: existing CAs and certificates are kept, so earlier client certificates stay valid.
# Files land in $WORKLOAD_MTLS_DIR (stack.sh points it into the gitignored state directory).
set -euo pipefail
umask 077

DIR=${WORKLOAD_MTLS_DIR:?WORKLOAD_MTLS_DIR is required}
SERVER_NAME=${WORKLOAD_MTLS_SERVER_NAME:-iam-authz.minerva.example}
OTLP_NAME=${WORKLOAD_MTLS_OTLP_NAME:-otlp.minerva.example}
DAYS=${WORKLOAD_MTLS_DAYS:-825}
mkdir -p "$DIR"

ensure_ca() { # NAME CN
  [ -s "$DIR/$1.key" ] && [ -s "$DIR/$1.crt" ] && return
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 3650 \
    -subj "/CN=$2" -addext "basicConstraints=critical,CA:TRUE,pathlen:0" \
    -addext "keyUsage=critical,keyCertSign,cRLSign" -keyout "$DIR/$1.key" -out "$DIR/$1.crt" 2>/dev/null
}

issue() { # CA OUT CN EKU [SAN]
  local ca=$1 out=$2 cn=$3 eku=$4 san=${5:-} ext
  [ -s "$DIR/$out.crt" ] && [ -s "$DIR/$out.key" ] && return
  ext=$(mktemp)
  {
    echo "basicConstraints=critical,CA:FALSE"
    echo "keyUsage=critical,digitalSignature"
    echo "extendedKeyUsage=$eku"
    [ -z "$san" ] || echo "subjectAltName=$san"
  } >"$ext"
  openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj "/CN=$cn" \
    -keyout "$DIR/$out.key" -out "$DIR/$out.csr" 2>/dev/null
  openssl x509 -req -in "$DIR/$out.csr" -CA "$DIR/$ca.crt" -CAkey "$DIR/$ca.key" -CAcreateserial \
    -days "$DAYS" -extfile "$ext" -out "$DIR/$out.crt" 2>/dev/null
  rm -f "$ext" "$DIR/$out.csr"
}

case "${1:-}" in
  server)
    ensure_ca server-ca "minerva-dev workload server CA"
    ensure_ca client-ca "minerva-dev workload client CA"
    # Traefik presents server.crt and trusts client-ca.crt; node agents trust server-ca.crt.
    issue server-ca server "$SERVER_NAME" serverAuth "DNS:$SERVER_NAME,DNS:$OTLP_NAME"
    ;;
  client)
    id=${2:-}
    [[ "$id" =~ ^[a-z0-9][a-z0-9-]*$ ]] || { echo "workload-mtls.sh client: cluster id must be a plain name, got '$id'" >&2; exit 2; }
    ensure_ca client-ca "minerva-dev workload client CA"
    issue client-ca "client-$id" "iam-nodeagent-$id" clientAuth
    ;;
  *) echo "usage: $0 server | client <cluster-id>" >&2; exit 2 ;;
esac
