# shellcheck shell=bash
# Pure renderers for the dedicated Storage cluster (ADR-0149: SeaweedFS behind Traefik, server TLS
# with a public certificate) and the dedicated Tenant NATS cluster (ADR-0150: NATS takes the client
# port itself; here a hostPort, as there is no load balancer). Sourced by lib.sh; text in, text out.
#
# Which layout an installation has is read from the tofu outputs (nodes[*].role) by wire.sh, which
# sets MC_STORAGE_ID / MC_NATS_ID (the clusters' ids) and MC_STORAGE_IP / MC_NATS_IP (their public
# addresses). Unset, every renderer prints what the co-located layout (Storage and the Tenant NATS
# on the Platform) needs, as before.

# The client port the NATS node publishes (the tofu variable nats_client_port's default). pubsub-admin
# hands out tls://nats.<domain>:4222 (values/pubsub-admin.yaml), so the two must not differ.
MC_NATS_CLIENT_PORT=4222
# Where the data clusters' Prometheus runs: SeaweedFS's NetworkPolicy admits scrapes from there
# (deploy/helm/seaweedfs networkPolicy.prometheusNamespace), and /federate is routed to it.
MC_DATA_MONITORING_NAMESPACE=monitoring
# Releases of the data clusters' helmfiles that get an overlay (mc_data_values).
MC_STORAGE_OVERLAYS="prometheus"
MC_NATS_OVERLAYS="nats-tenant prometheus"
MC_DNS01_ISSUER=apps-acme-dns01
MC_NATS_EXPORTER_TAG=0.17.3

# mc_rename_kubeconfig NAME: k3s.yaml on stdin, with its cluster, user and context (all `default`)
# named NAME. Two of them in one KUBECONFIG would otherwise merge into one context, and
# scripts/pubsub-dev-nats needs the Platform and the NATS cluster side by side.
mc_rename_kubeconfig() {
  sed -E "s/^([[:space:]-]*)(name|cluster|user|current-context): default\$/\\1\\2: $1/"
}

# mc_platform_tenantnats_port: the Platform Traefik's tenantnats entryPoint, or its removal when the
# NATS cluster takes the Tenant NATS (the chart then drops its router as well).
mc_platform_tenantnats_port() {
  if [ -n "${MC_NATS_ID:-}" ]; then
    printf '    tenantnats:\n      enabled: false # the NATS cluster takes the Tenant NATS (ADR-0150)\n'
  else
    printf '    tenantnats:\n      hostPort: 4222\n'
  fi
}

# mc_workload_s3_endpoint PLATFORM_DOMAIN: where a workload cluster's build-controller archives build
# logs. The Platform's workload entryPoint (private CA) while the Platform serves S3; the Storage
# cluster's public entrance otherwise (the system roots stay trusted, pkg/platformtls).
mc_workload_s3_endpoint() {
  if [ -n "${MC_STORAGE_ID:-}" ]; then echo "https://s3.$1"; else echo "https://s3.$1:$MC_WORKLOAD_RPC_PORT"; fi
}

# mc_platform_dedicated_values DIR PLATFORM_DOMAIN: the Platform layer's files for the dedicated
# clusters. _global.yaml points every Platform S3 consumer (and the default StorageCell, and
# Traefik's S3 upstream) at the Storage cluster's entrance; prometheus.yaml pulls their series over
# /federate. Neither is written for the co-located layout.
mc_platform_dedicated_values() {
  local dir=$1 pd=$2 id
  rm -f "$dir/_global.yaml" "$dir/prometheus.yaml"
  if [ -n "${MC_STORAGE_ID:-}" ]; then
    printf 'global:\n  storage:\n    internalS3Endpoint: https://s3.%s\n' "$pd" >"$dir/_global.yaml"
  fi
  [ -n "${MC_STORAGE_ID:-}${MC_NATS_ID:-}" ] || return 0
  printf 'federations:\n' >"$dir/prometheus.yaml"
  for id in ${MC_STORAGE_ID:-} ${MC_NATS_ID:-}; do
    printf '  - job: federate-%s\n    target: federate-%s.%s:443\n    scheme: https\n    match:\n' "$id" "$id" "$pd"
    # By name: the annotated-pods job labels its series with each Pod's `app`, not with its own name.
    if [ "$id" = "${MC_STORAGE_ID:-}" ]; then
      # SeaweedFS's own series.
      printf "      - '{__name__=~\"SeaweedFS_.*\"}'\n"
    else
      # The exporter beside nats-server (deploy/cluster/nats-cluster/README.md, D5).
      printf "      - '{__name__=~\"gnatsd_.*|jetstream_.*\"}'\n"
    fi
    # Whether each of that cluster's own targets is up.
    printf "      - '{__name__=\"up\"}'\n"
  done >>"$dir/prometheus.yaml"
}

# mc_data_values NAME ROLE ID [CLIENT_CIDR...]: the overlay of one release of a data cluster (ROLE
# storage or nats). CLIENT_CIDR are who may connect to the NATS client port: the Platform's and the
# workload nodes' addresses, which the firewall admits as well (the NetworkPolicy is a second fence).
mc_data_values() {
  local name=$1 role=$2 id=$3 here cidr
  shift 3
  here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
  case $name in
    prometheus)
      # deploy/cluster/<role>-cluster's values, named after this cluster, and off what the base layer
      # (the Kind Platform's Prometheus) turns on but nothing here serves.
      sed -E "s/^clusterID: .*/clusterID: $id/" "$here/../../../cluster/$role-cluster/prometheus-values.yaml"
      cat <<YAML
cloudnativePG:
  enabled: false
knativeFunctions:
  enabled: false
orchestrator:
  enabled: false
# This cluster's own Alertmanager sends straight to the receiver; the bridge is the Platform's.
alertmanager:
  bridge:
    enabled: false
YAML
      ;;
    nats-tenant)
      cat <<YAML
# The node publishes the client port; no load balancer, so the Service stays ClusterIP.
hostPort: $MC_NATS_CLIENT_PORT
service:
  type: ClusterIP
networkPolicy:
  # pubsub-admin is in the Platform: it connects through the client port like any client.
  adminFrom: []
YAML
      if [ $# -eq 0 ]; then echo '  clientFrom: []'; else echo '  clientFrom:'; fi
      for cidr in "$@"; do printf '    - ipBlock: {cidr: %s}\n' "$cidr"; done
      cat <<YAML
  metricsFrom:
    - namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: $MC_DATA_MONITORING_NAMESPACE}}
metrics:
  enabled: true
  image:
    repository: natsio/prometheus-nats-exporter
    tag: $MC_NATS_EXPORTER_TAG
YAML
      ;;
  esac
}

# mc_render_data_cluster ID ROLE OUT_DIR [CLIENT_CIDR...]: the layers of a Storage or NATS cluster.
# MC_CLUSTER_CIDRS are the public addresses `clusters join` keeps up to date on the NATS cluster:
# they go to MC_GENERATED_DIR (default OUT_DIR/generated) unless MC_SKIP_GENERATED is set, and
# CLIENT_CIDR are the others.
mc_render_data_cluster() {
  local id=$1 role=$2 dir=$3 name list generated=${MC_GENERATED_DIR:-$3/generated} cidrs
  shift 3
  mkdir -p "$dir"
  list=$MC_STORAGE_OVERLAYS
  [ "$role" = storage ] || list=$MC_NATS_OVERLAYS
  for name in $list; do
    mc_data_values "$name" "$role" "$id" "$@" >"$dir/$name.yaml"
  done
  [ "$role" = nats ] && [ -z "${MC_SKIP_GENERATED:-}" ] || return 0
  mkdir -p "$generated"
  cidrs=$(echo ${MC_CLUSTER_CIDRS:-})
  printf 'networkPolicy:\n  clusterClientCIDRs: [%s]\n' "${cidrs// /, }" >"$generated/nats-tenant.yaml"
}

# mc_data_traefik_values: the upstream Traefik chart on a data cluster. Only websecure, on the node's
# 443 (k3s runs without servicelb), with the CRD provider across namespaces (the routes in traefik
# name Services in paas-storage and monitoring). Replaced in place, as the host port allows one Pod.
mc_data_traefik_values() {
  cat <<YAML
deployment:
  replicas: 1
updateStrategy:
  type: RollingUpdate
  rollingUpdate:
    maxSurge: 0
    maxUnavailable: 1
service:
  spec:
    type: ClusterIP
ingressClass:
  enabled: false
providers:
  kubernetesIngress:
    enabled: false
  kubernetesCRD:
    allowCrossNamespace: true
ports:
  web:
    expose:
      default: false
  websecure:
    hostPort: 443
YAML
}

# mc_storage_ingress PLATFORM_DOMAIN: deploy/cluster/storage-cluster/s3-ingress.yaml for s3.<domain>,
# issued by DNS-01, routed to SeaweedFS where storage.sh installs it (paas-storage).
mc_storage_ingress() {
  sed -e "s#__S3_HOST__#s3.$1#g" -e "s#__ISSUER__#$MC_DNS01_ISSUER#" -E -e 's#^([[:space:]]+namespace:) storage$#\1 paas-storage#' \
    "$(dirname "${BASH_SOURCE[0]}")/../../../cluster/storage-cluster/s3-ingress.yaml"
}

# mc_federate_route ID PLATFORM_DOMAIN SOURCE_CIDR...: /federate of this cluster's Prometheus on
# federate-<id>.<domain>, for the Platform's addresses only (ipAllowList: on the Storage node 443 is
# also S3, open to every client the firewall admits). Only the /federate path, which is read-only.
mc_federate_route() {
  local id=$1 pd=$2 cidr
  shift 2
  cat <<YAML
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: federate
  namespace: traefik
spec:
  secretName: federate-tls
  dnsNames:
    - "federate-$id.$pd"
  issuerRef:
    name: $MC_DNS01_ISSUER
    kind: ClusterIssuer
---
apiVersion: traefik.io/v1alpha1
kind: Middleware
metadata:
  name: federate-platform-only
  namespace: traefik
spec:
  ipAllowList:
    sourceRange:
YAML
  for cidr in "$@"; do printf '      - "%s"\n' "$cidr"; done
  cat <<YAML
---
apiVersion: traefik.io/v1alpha1
kind: IngressRoute
metadata:
  name: federate
  namespace: traefik
spec:
  entryPoints:
    - websecure
  routes:
    - match: Host(\`federate-$id.$pd\`) && Path(\`/federate\`)
      kind: Rule
      middlewares:
        - name: federate-platform-only
      services:
        - name: prometheus
          namespace: $MC_DATA_MONITORING_NAMESPACE
          port: 9090
  tls:
    secretName: federate-tls
YAML
}

# mc_cidrs ADDRESS...: each non-empty address as a /32 (a node's VPC address may be empty in the
# tofu outputs, Phase 1c).
mc_cidrs() {
  local ip
  for ip in "$@"; do [ -z "$ip" ] || printf '%s/32\n' "$ip"; done
}
