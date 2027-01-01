# shellcheck shell=bash
# Pure renderers for wire.sh: text in, text out, no cluster or network access, so Go tests can run
# them (wire_test.go). Production counterparts of what deploy/dev/cluster/{oidc-trust,kube-clusters}.sh
# and stack-values/clusters/wl2/ do on Kind. The cluster id is the tofu node key (w1, w2).

MC_TOKEN_DIR=/var/run/secrets/minerva-workload # kubeClusters.tokenAudiencePrefix mounts <id>/token under it
MC_WORKLOAD_RPC_PORT=8002                              # Traefik workload entryPoint
MC_PLATFORM_CA=platform-ca                             # ConfigMap, workload clusters
MC_CLUSTER_CA=cluster-ca                               # ConfigMap, the Platform's iam namespace
# Namespaces of the releases that mount platform-ca (releases-workload.tsv).
MC_PLATFORM_CA_NAMESPACES="paas-system build database function"
# Releases that have an overlay (mc_workload_values / mc_platform_values print something for them).
MC_WORKLOAD_OVERLAYS="workload-rbac workload-auth iam-nodeagent orchestrator build-controller database-backup-credentials function traefik prometheus"
MC_PLATFORM_OVERLAYS="traefik iam-admin workload-rbac"
# Namespaces workload-rbac writes Roles into that no earlier workload release creates.
MC_WORKLOAD_RBAC_NAMESPACES="monitoring"

# One audience and one token per workload cluster (ADR-0147): a token the Platform sends to one
# cluster is not accepted by another. The charts render the same two names.
# mc_workload_audience PREFIX ID
mc_workload_audience() { printf '%s-%s\n' "$1" "$2"; }
# mc_token_file ID
mc_token_file() { printf '%s/%s/token\n' "$MC_TOKEN_DIR" "$1"; }

# mc_auth_config ISSUER DISCOVERY_URL CA_PEM AUDIENCE: the AuthenticationConfiguration that makes a
# workload kube-apiserver trust the Platform's ServiceAccount tokens (oidc-trust.sh). The user is
# "platform:" + sub, which workload-rbac (platformIdentity.mode=oidcUser) binds.
mc_auth_config() {
  local issuer=$1 discovery=$2 ca=$3 audience=$4
  cat <<YAML
apiVersion: apiserver.config.k8s.io/v1
kind: AuthenticationConfiguration
jwt:
- issuer:
    url: $issuer
    discoveryURL: $discovery
    certificateAuthority: |
$(printf '%s\n' "$ca" | sed 's/^/      /')
    audiences:
    - $audience
  claimMappings:
    username:
      claim: sub
      prefix: "platform:"
YAML
}

# mc_kubeconfig SERVER CA_DATA_B64 TOKEN_FILE: a kubeconfig whose credential is a file.
mc_kubeconfig() {
  cat <<YAML
apiVersion: v1
kind: Config
clusters:
  - name: c
    cluster:
      server: $1
      certificate-authority-data: $2
users:
  - name: u
    user:
      tokenFile: $3
contexts:
  - name: c
    context: {cluster: c, user: u}
current-context: c
YAML
}

# mc_kube_clusters_values SECRET AUDIENCE_PREFIX ID...: the `kubeClusters` chart value of one Platform
# service. No "default" entry: a pure Platform runs no workloads itself.
mc_kube_clusters_values() {
  local secret=$1 prefix=$2 id
  shift 2
  printf 'kubeClusters:\n  secretName: %s\n  tokenAudiencePrefix: %s\n  tokenClusterIDs:\n' "$secret" "$prefix"
  for id in "$@"; do printf '    - %s\n' "$id"; done
}

# mc_project_admin_clusters PLATFORM_DOMAIN PLATFORM_ARCH ID=ARCH=ISSUER...: project-admin's
# `clusters` (ADR-0097, ADR-0144). "default" is the seeded row of the migration; this Platform has
# no workloads of its own, so defaultClusterUnused keeps it DRAINING from before the first request.
# The workload clusters register as STANDBY and take Projects only once activated (README). jwks_url
# is the workload apiserver itself (anonymous discovery is bound by cloud-init, the NSG admits only
# the Platform, and iam-admin trusts the cluster's CA through cluster-ca).
mc_project_admin_clusters() {
  local pd=$1 platform_arch=$2 entry id rest arch issuer
  shift 2
  printf 'defaultClusterUnused: true\nclusters:\n  - id: default\n    arch: %s\n' "$platform_arch"
  for entry in "$@"; do
    id=${entry%%=*}
    rest=${entry#*=}
    arch=${rest%%=*}
    issuer=${rest#*=}
    printf '  - id: %s\n    arch: %s\n    api_server_url: https://api-%s.%s:6443\n    oidc_issuer: %s\n    jwks_url: https://api-%s.%s:6443/openid/v1/jwks\n' \
      "$id" "$arch" "$id" "$pd" "$issuer" "$id" "$pd"
  done
}

# k3s runs without servicelb, so Traefik binds the node's ports itself: no LoadBalancer Service (it
# would stay pending), and the old Pod must stop before the new one can take a host port.
mc_traefik_node_common() {
  cat <<YAML
publicDomain: $1
# The web entryPoint is plain HTTP. On the Platform Caddy on the node terminates TLS in front of it;
# on a workload cluster nothing publishes it.
webTLS:
  terminatedUpstream: true
YAML
}

# mc_platform_values NAME PLATFORM_DOMAIN: the Platform's cluster overlay for one release.
# Prints nothing for a release that needs no overlay.
mc_platform_values() {
  local name=$1 pd=$2
  case $name in
    traefik)
      mc_traefik_node_common "$pd"
      cat <<YAML
# No tenant apps run here, so there is no wildcard Secret. Naming it would cost the workload
# entryPoint its certificate as well (the chart's templates/apps.yaml).
apps:
  defaultCertificateSecret: ""
# Caddy is the one proxy in front of web, and appends the client's address.
webClientIPDepth: 1
traefik:
  service:
    spec:
      type: ClusterIP
  updateStrategy:
    type: RollingUpdate
    rollingUpdate:
      maxSurge: 0
      maxUnavailable: 1
  ports:
    web:
      hostPort: 8000 # Caddy forwards to it; the NSG does not open it
      forwardedHeaders:
        # Caddy's X-Forwarded-Proto/For must survive: Hydra requires https, and the rate limits
        # count X-Forwarded-For (webClientIPDepth). An address missing here puts every client in
        # one bucket. For Caddy's loopback connection through Cilium's hostPort, Traefik sees the
        # node's cilium_host address, inside k3s' Pod CIDR (seen on an arm64 node); loopback and
        # the node subnet are listed as well.
        trustedIPs: [127.0.0.1/32, 10.42.0.0/16, 10.0.0.0/24]
    workload:
      hostPort: 8002
$(mc_platform_tenantnats_port)
YAML
      ;;
    workload-rbac)
      # On the Platform's own apiserver only storage-admin and storage-controller (Bucket
      # resources) and the GitHub App's installation links act. The service charts create the
      # ServiceAccounts, so this one must not.
      cat <<YAML
serviceAccounts:
  create: false
components:
  application: false
  build: false
  config: false
  orchestrator: false
  release: false
  routing: false
  storage: true
  webhook: false
  database: false
  function: false
  functionDispatcher: false
  workloadobs: false
  githubInstallations: true
YAML
      ;;
    iam-admin)
      cat <<YAML
clusterCA:
  configMapName: $MC_CLUSTER_CA
YAML
      ;;
  esac
}

# mc_egress_port_limits PLATFORM_IP [WORKLOAD_IP...]: the orchestrator's config.egressPortLimits
# for the nodes' public addresses (SEC-018). Tenant traffic leaves with its node's address, which
# the Platform's firewall admits to 6443 and 8002, so tenants get only the public ports of each node:
# HTTP and HTTPS, and the tenant NATS on the Platform. With dedicated clusters (MC_STORAGE_IP,
# MC_NATS_IP), S3 on 443 and the tenant NATS on 4222 are theirs instead. Pass it as MC_EGRESS_PORT_LIMITS.
mc_egress_port_limits() {
  local platform_ports="80, 443, 4222" out ip
  [ -z "${MC_NATS_IP:-}" ] || platform_ports="80, 443"
  out="{cidr: $1/32, ports: [$platform_ports]}"
  shift
  for ip in "$@"; do
    out+=", {cidr: $ip/32, ports: [80, 443]}"
  done
  [ -z "${MC_STORAGE_IP:-}" ] || out+=", {cidr: $MC_STORAGE_IP/32, ports: [443]}"
  [ -z "${MC_NATS_IP:-}" ] || out+=", {cidr: $MC_NATS_IP/32, ports: [$MC_NATS_CLIENT_PORT]}"
  printf '[%s]\n' "$out"
}

# mc_isolation_values PLATFORM_DOMAIN PLATFORM_IP PLATFORM_PRIVATE_IP NODE_IP NODE_PRIVATE_IP
#   NAMESPACE SAME_NS_HOST:PORT OTHER_ENV_HOST:PORT OWN_FUNCTION OTHER_NAMESPACE/OTHER_FUNCTION:
# the values of deploy/helm/tenant-isolation-check for one workload cluster (ADR-0081, SEC-018).
# NODE_* are that cluster's node. A closed probe also passes when nothing listens, so show from
# outside a tenant Namespace that the closed targets answer (README).
mc_isolation_values() {
  local pd=$1 pip=$2 ppriv=$3 nip=$4 npriv=$5 ns=$6 same=$7 other=$8 own=$9 foreign=${10} port
  local gateway=http://traefik-fn-internal.traefik.svc.cluster.local:80/
  printf 'tenantNamespace: %s\n' "$ns"
  # A Function that scaled to zero answers only after its cold start.
  printf 'probeTimeoutSeconds: 10\nprobes:\n'
  mc_probe same-namespace "${same%:*}" "${same##*:}" open
  mc_probe internet 1.1.1.1 443 open
  mc_probe api "api.$pd" 443 open
  mc_probe s3 "s3.$pd" 443 open
  mc_probe other-environment "${other%:*}" "${other##*:}" closed
  mc_probe kubernetes-api kubernetes.default.svc.cluster.local 443 closed
  mc_probe traefik-internal traefik-internal.traefik.svc.cluster.local 8001 closed
  mc_probe prometheus prometheus.monitoring.svc.cluster.local 9090 closed
  mc_probe victorialogs victorialogs.monitoring.svc.cluster.local 9428 closed
  mc_probe alertmanager alertmanager.monitoring.svc.cluster.local 9093 closed
  mc_probe workload-auth workload-auth.paas-system.svc.cluster.local 8117 closed
  # Of Traefik, tenants are admitted to the gateway (8000) only. iam-nodeagent has no Service.
  mc_probe traefik-metrics traefik-metrics.traefik.svc.cluster.local 9100 closed
  mc_probe traefik-workload traefik.traefik.svc.cluster.local 8002 closed
  if [ -n "${MC_NATS_IP:-}" ]; then
    # The tenant NATS is the NATS cluster's (ADR-0150): reached by name, never on the Platform.
    mc_probe nats "nats.$pd" "$MC_NATS_CLIENT_PORT" open
    for port in 80 443; do mc_probe "platform-public-$port" "$pip" "$port" open; done
    for port in 4222 6443 8002; do mc_probe "platform-public-$port" "$pip" "$port" closed; done
    mc_probe "nats-public-$MC_NATS_CLIENT_PORT" "$MC_NATS_IP" "$MC_NATS_CLIENT_PORT" open
    # 443 there is the /federate entrance, for the Platform alone.
    for port in 443 6443; do mc_probe "nats-public-$port" "$MC_NATS_IP" "$port" closed; done
  else
    for port in 80 443 4222; do mc_probe "platform-public-$port" "$pip" "$port" open; done
    for port in 6443 8002; do mc_probe "platform-public-$port" "$pip" "$port" closed; done
  fi
  if [ -n "${MC_STORAGE_IP:-}" ]; then
    mc_probe storage-public-443 "$MC_STORAGE_IP" 443 open
    mc_probe storage-public-6443 "$MC_STORAGE_IP" 6443 closed
  fi
  # An empty VPC address (possible, Phase 1c) gets no probe: a closed one of no host tests nothing.
  if [ -n "$ppriv" ]; then
    for port in 80 443 4222 6443 8002; do mc_probe "platform-private-$port" "$ppriv" "$port" closed; done
  fi
  # 10250 is the kubelet.
  for port in 6443 10250; do
    mc_probe "node-public-$port" "$nip" "$port" closed
    [ -z "$npriv" ] || mc_probe "node-private-$port" "$npriv" "$port" closed
  done
  printf 'httpProbes:\n'
  mc_http_probe own-function "$gateway" "$own.$ns.svc" 200
  mc_http_probe other-function "$gateway" "${foreign#*/}.${foreign%%/*}.svc" 403
}

mc_probe() { printf '  - {name: %s, host: "%s", port: %s, expect: %s}\n' "$@"; }
mc_http_probe() { printf '  - {name: %s, url: "%s", host: "%s", expectStatus: %s}\n' "$@"; }

# mc_workload_values NAME PLATFORM_DOMAIN ID ARCH: the per-cluster overlay for one workload release
# (a $MINERVA_CLUSTER_VALUES_DIR file), the production form of deploy/dev/cluster/stack-values/
# clusters/wl2/. Prints nothing for a release that needs no overlay. The Platform is reached on its
# workload entryPoint (workload./hydra./s3./iam-authz./otlp.<domain>:8002), whose certificate comes
# from the installation's private server CA (platform-ca).
mc_workload_values() {
  local name=$1 pd=$2 id=$3 arch=$4
  local rpc="workload.$pd:$MC_WORKLOAD_RPC_PORT" hydra="https://hydra.$pd:$MC_WORKLOAD_RPC_PORT"
  local platform_ca="platformCA:
  configMapName: $MC_PLATFORM_CA"
  case $name in
    workload-rbac)
      cat <<YAML
platformIdentity:
  mode: oidcUser
# The Platform's services are Users here, so no ServiceAccount is needed (and the admin services'
# Namespaces do not exist). Every component the chart leaves off is turned on. Not storage: Buckets and
# StorageCells are the Platform's, and its Storage processes get no credential for this cluster.
serviceAccounts:
  create: false
components:
  application: true
  build: true
  config: true
  orchestrator: true
  release: true
  routing: true
  storage: false
  webhook: true
  database: true
  kv: true
  workspace: true
  function: true
  functionDispatcher: true
  workloadobs: true
YAML
      ;;
    workload-auth)
      cat <<YAML
config:
  jwksURL: $hydra/.well-known/jwks.json
$platform_ca
YAML
      ;;
    iam-nodeagent)
      cat <<YAML
backendAddr: iam-authz.$pd:$MC_WORKLOAD_RPC_PORT
backendTLS:
  secretName: iam-nodeagent-backend-tls
  serverName: iam-authz.$pd
YAML
      ;;
    orchestrator)
      cat <<YAML
config:
  appsBaseDomain: $id.apps.$pd
  gatewayURL: https://api.$pd
  # Tenant Pods must not reach private ranges or the cloud metadata service (169.254.169.254).
  egressDenyCIDRs: [10.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.168.0.0/16]
  # The nodes' public addresses are in none of them (mc_egress_port_limits).
  egressPortLimits: ${MC_EGRESS_PORT_LIMITS:-[]}
  secretReaders:
    config-admin: {kind: User, namespace: null, name: "platform:system:serviceaccount:config:config-admin"}
    database-admin: {kind: User, namespace: null, name: "platform:system:serviceaccount:database:database-admin"}
    kv-admin: {kind: User, namespace: null, name: "platform:system:serviceaccount:kv:kv-admin"}
notification:
  workerAddr: $rpc
  hydraTokenURL: $hydra/oauth2/token
  hydraClientID: bootstrap-pending
  hydraClientSecretRef:
    name: orchestrator-notification-hydra-client
    key: secret
# The same client as the notifications: a trusted system ServiceAccount gets every ingest audience.
audit:
  writerAddr: $rpc
database:
  backup:
    # Read by the Barman Cloud plugin, which cannot be handed the private CA: the public S3 host
    # (port 443, publicly certified) instead of the workload entryPoint.
    endpointURL: https://s3.$pd
$platform_ca
YAML
      ;;
    build-controller)
      cat <<YAML
config:
  arch: $arch
  registryHost: registry.$pd
  registryToken:
    url: https://registry.$pd/token
hydra:
  tokenURL: $hydra/oauth2/token
tagCleanup:
  registryAdminAddr: $rpc
logArchive:
  storagePlatformAdminAddr: $rpc
  s3Endpoint: $(mc_workload_s3_endpoint "$pd")
notification:
  workerAddr: $rpc
githubApp:
  applicationPlatformAddr: $rpc
$platform_ca
YAML
      ;;
    function)
      # The trigger dispatcher alone (ADR-0110); function-admin is the Platform's. NATS is the URL
      # pubsub-admin hands out: through the Platform's Traefik by SNI, or straight to the dedicated
      # NATS cluster (MC_NATS_ID).
      cat <<YAML
admin:
  enabled: false
dispatcher:
  enabled: true
  config:
    pubsubAddr: $rpc
    natsTLSFirst: true
  hydra:
    tokenURL: $hydra/oauth2/token
$platform_ca
YAML
      ;;
    prometheus)
      # The Alertmanager bridge runs on the Platform only, and so do the capacity rules
      # (project-admin exports what they read). Alerts name the cluster (ADR-0146).
      cat <<YAML
clusterID: $id
platformAlerts:
  enabled: false
# k3s here keeps its state in SQLite, so the etcd-snapshot chart does not apply.
backupJobAlerts:
  etcdSnapshot: false
alertmanager:
  bridge:
    enabled: false
YAML
      ;;
    database-backup-credentials)
      cat <<YAML
storagePlatformAdminAddr: $rpc
hydra:
  tokenURL: $hydra/oauth2/token
$platform_ca
YAML
      ;;
    traefik)
      mc_traefik_node_common "$pd"
      cat <<YAML
traefik:
  service:
    spec:
      type: ClusterIP
  updateStrategy:
    type: RollingUpdate
    rollingUpdate:
      maxSurge: 0
      maxUnavailable: 1
  ports:
    apps:
      hostPort: 443
    appshttp:
      hostPort: 80
  tracing:
    resourceAttributes:
      minerva.cluster.id: $id
    otlp:
      enabled: true
      grpc:
        enabled: true
        endpoint: otlp.$pd:$MC_WORKLOAD_RPC_PORT
        insecure: false
        tls:
          ca: /etc/minerva/otlp-tls/ca.crt
          cert: /etc/minerva/otlp-tls/tls.crt
          key: /etc/minerva/otlp-tls/tls.key
  volumes:
    - name: minerva-traefik-dynamic
      mountPath: /etc/traefik/dynamic
      type: configMap
    - name: otlp-client-tls
      mountPath: /etc/minerva/otlp-tls
      type: secret
YAML
      ;;
  esac
}

# mc_render_shared OUT_DIR PLATFORM_DOMAIN IMAGE_REGISTRY IMAGE_TAG: the two values layers every
# cluster shares. OUT_DIR/base is the dev stack's values with two things rewritten wherever they
# appear (our image names with their release tag, and Hydra's issuer, which the dev stack names by
# its in-cluster or port-forward address), so a setting added there reaches this installation too.
# OUT_DIR/shared is deploy/infra/vultr/values/*.yaml, what else differs from Kind. Helm applies shared
# over base.
MC_DEV_IMAGE_REGISTRY=ghcr.io/minerva
MC_DEV_IMAGE_TAG=0.1.0
mc_render_shared() {
  local out=$1 pd=$2 registry=$3 tag=$4 here repo file
  here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
  repo=$(cd "$here/../../../.." && pwd)
  mkdir -p "$out/base" "$out/shared"
  for file in "$repo"/deploy/dev/cluster/stack-values/*.yaml; do
    sed -E -e "s#$MC_DEV_IMAGE_REGISTRY/([a-z0-9-]+):$MC_DEV_IMAGE_TAG#$registry/\1:$tag#g" \
      -e "s#$MC_DEV_IMAGE_REGISTRY/#$registry/#g" \
      -e "s#^([[:space:]]+tag:[[:space:]]+)$MC_DEV_IMAGE_TAG[[:space:]]*\$#\1$tag#" \
      -e "s#https://hydra-public\.hydra\.svc\.cluster\.local:4444/#https://hydra.$pd/#g" \
      -e "s#http://localhost:4444/oauth2/token#https://hydra.$pd/oauth2/token#g" \
      "$file" >"$out/base/${file##*/}"
  done
  for file in "$here"/../values/*.yaml; do
    sed -e "s#__PLATFORM_DOMAIN__#$pd#g" -e "s#__IMAGE_REGISTRY__#$registry#g" -e "s#__IMAGE_TAG__#$tag#g" \
      "$file" >"$out/shared/${file##*/}"
  done
}

# mc_render_cluster CLUSTER OUT_DIR PLATFORM_DOMAIN ARCH [ID=ARCH=ISSUER...]: the layers of one
# cluster. For `platform`, ARCH is the Platform's and the rest lists the workload clusters; for a
# workload cluster, ARCH is its own. OUT_DIR is the cluster's own layer. What `clusters join`
# generates as well goes to MC_GENERATED_DIR (default OUT_DIR/generated), which join rewrites and
# refuses to see set in any other layer; a non-empty MC_SKIP_GENERATED leaves it as it is.
mc_render_cluster() {
  local cluster=$1 dir=$2 pd=$3 arch=$4 name release entry ids=() releases=()
  local generated=${MC_GENERATED_DIR:-$2/generated}
  shift 4
  mkdir -p "$dir"
  [ -n "${MC_SKIP_GENERATED:-}" ] || mkdir -p "$generated"
  if [ "$cluster" != platform ]; then
    for name in $MC_WORKLOAD_OVERLAYS; do
      if [ "$name" = orchestrator ]; then
        mc_workload_values "$name" "$pd" "$cluster" "$arch" | grep -v '^  egressPortLimits:' >"$dir/$name.yaml"
      else
        mc_workload_values "$name" "$pd" "$cluster" "$arch" >"$dir/$name.yaml"
      fi
    done
    [ -n "${MC_SKIP_GENERATED:-}" ] ||
      printf 'config:\n  egressPortLimits: %s\n' "${MC_EGRESS_PORT_LIMITS:-[]}" >"$generated/orchestrator.yaml"
    return
  fi
  for entry in "$@"; do ids+=("${entry%%=*}"); done
  for name in $MC_PLATFORM_OVERLAYS; do
    [ "$name" = iam-admin ] || mc_platform_values "$name" "$pd" >"$dir/$name.yaml"
  done
  mc_platform_dedicated_values "$dir" "$pd"
  while read -r release _ _; do
    releases+=("$release")
  done < <(grep -vE '^\s*(#|$)' "$(dirname "${BASH_SOURCE[0]}")/../../../dev/cluster/stack-values/kube-clusters.tsv")
  # Emptied first: what follows only appends to these.
  for release in project-admin iam-admin "${releases[@]}"; do : >"$dir/$release.yaml"; done
  if [ -z "${MC_SKIP_GENERATED:-}" ]; then
    mc_project_admin_clusters "$pd" "$arch" "$@" >"$generated/project-admin.yaml"
    mc_platform_values iam-admin "$pd" >"$generated/iam-admin.yaml"
    for release in "${releases[@]}"; do
      mc_kube_clusters_values "$MC_KUBE_CLUSTERS_SECRET" "${MC_AUDIENCE_PREFIX:-minerva-workload-api}" "${ids[@]}" >"$generated/$release.yaml"
    done
  fi
  mc_append_otlp_endpoint "$dir"
}

# mc_append_otlp_endpoint DIR [MANIFEST]: Platform releases export traces to the Collector next to them
# (stack.sh passes the same with --set). DIR is the Platform's layer, so a release that workload
# clusters install too (function) gets it here and not there.
MC_OTLP_ENDPOINT=http://otel-collector.monitoring.svc.cluster.local:4317
mc_append_otlp_endpoint() {
  local dir=$1 manifest=${2:-releases-platform.tsv} repo manifests release chart
  repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../../../.." && pwd)
  manifests=$repo/deploy/dev/cluster/stack-values
  while read -r release chart _; do
    if grep -q '^otlpEndpoint:' "$repo/deploy/helm/$chart/values.yaml" 2>/dev/null; then
      printf 'otlpEndpoint: %s\n' "$MC_OTLP_ENDPOINT" >>"$dir/$release.yaml"
    fi
  done < <(grep -vE '^\s*(#|$)' "$manifests/$manifest")
}
MC_KUBE_CLUSTERS_SECRET=kube-clusters

# mc_platform_coredns PLATFORM_DOMAIN: k3s' coredns-custom ConfigMap. Inside the Platform,
# nats.<domain> is the nats-tenant Service itself, so pubsub-admin verifies the public certificate,
# connects INFO-first, and needs no way back in through the node's public IP (whose 4222 the NSG
# opens to the workload nodes only).
mc_platform_coredns() {
  cat <<YAML
apiVersion: v1
kind: ConfigMap
metadata:
  name: coredns-custom
  namespace: kube-system
data:
  minerva-nats.override: |
    rewrite stop {
      name exact nats.$1. nats-tenant.nats-tenant.svc.cluster.local.
      answer auto
    }
YAML
}

# mc_dns01_issuer ACME_EMAIL ACME_SERVER: deploy/cluster/cert-manager/apps-clusterissuer.yaml with
# Cloudflare's solver. The token Secret is created by prereqs.sh and never rendered.
MC_CLOUDFLARE_SECRET=cloudflare-api-token
mc_dns01_issuer() {
  sed -e "s#__ACME_EMAIL__#$1#" -e "s#https://acme-v02.api.letsencrypt.org/directory#$2#" \
    -e "s#__DNS01_SOLVER__#cloudflare: {apiTokenSecretRef: {name: $MC_CLOUDFLARE_SECRET, key: api-token}}#" \
    "$(mc_cert_manager_dir)/apps-clusterissuer.yaml"
}
mc_cert_manager_dir() { echo "$(cd "$(dirname "${BASH_SOURCE[0]}")/../../../cluster/cert-manager" && pwd)"; }

# mc_nats_certificate PLATFORM_DOMAIN: the tenant NATS server certificate. Publicly certified, so a
# tenant application trusts it without configuration; DNS-01 because Caddy holds port 80.
mc_nats_certificate() {
  cat <<YAML
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: nats-tenant
  namespace: nats-tenant
spec:
  secretName: nats-tenant-tls
  dnsNames:
    - "nats.$1"
  issuerRef:
    name: apps-acme-dns01
    kind: ClusterIssuer
  privateKey:
    rotationPolicy: Always
YAML
}

# mc_apps_certificate APPS_DOMAIN: a workload cluster's tenant wildcard (ADR-0080).
mc_apps_certificate() { sed -e "s#__APPS_DOMAIN__#$1#" "$(mc_cert_manager_dir)/apps-wildcard-certificate.yaml"; }

# mc_pull_credential_config PLATFORM_DOMAIN: the kubelet credential provider of a workload node
# (ADR-0132; deploy/dev/cluster/credential-provider.sh is the Kind counterpart). The audience is
# iam-admin's workloadIdentity.pullAudience.
MC_PULL_AUDIENCE=minerva-registry-pull
mc_pull_credential_config() {
  cat <<YAML
apiVersion: kubelet.config.k8s.io/v1
kind: CredentialProviderConfig
providers:
  - name: registry-credential-provider
    apiVersion: credentialprovider.kubelet.k8s.io/v1
    matchImages:
      - "registry.$1"
    defaultCacheDuration: 5m
    tokenAttributes:
      serviceAccountTokenAudience: $MC_PULL_AUDIENCE
      cacheType: Token
      requireServiceAccount: true
YAML
}

# mc_registries_config HOST USER TOKEN: k3s' registries.yaml. Credentials only, no mirror, so
# every other registry is pulled from as before. The caller has checked USER and TOKEN for quoting.
mc_registries_config() {
  cat <<YAML
configs:
  "$1":
    auth:
      username: "$2"
      password: "$3"
YAML
}

# mc_merge_overlays IN OUT: IN/<release>/*.yaml (what the bootstrap writes, several files per
# release with distinct top-level keys) into OUT/<release>.yaml, the one file helmfile reads. IN's
# `clusters` directory holds the workload clusters' own and is merged by a separate call.
mc_merge_overlays() {
  local in=$1 out=$2 dir release file client
  mkdir -p "$out"
  for dir in "$in"/*/; do
    [ -d "$dir" ] || continue
    release=$(basename "$dir")
    [ "$release" != clusters ] || continue
    : >"$out/$release.yaml"
    for file in "$dir"*.yaml; do
      [ -f "$file" ] || continue
      cat "$file" >>"$out/$release.yaml"
      printf '\n' >>"$out/$release.yaml"
    done
    # build-controller presents its Hydra client to the registry's token endpoint too. The dev
    # stack passes that with --set on a workload cluster, so no file holds it there.
    if [ "$release" = build-controller ] && [ ! -f "$dir/registry-token.yaml" ] && [ -f "$dir/hydra-client.yaml" ]; then
      client=$(sed -nE 's/^[[:space:]]+clientID:[[:space:]]+([^[:space:]]+).*/\1/p' "$dir/hydra-client.yaml" | head -1)
      printf 'config:\n  registryToken:\n    clientID: %s\n' "$client" >>"$out/$release.yaml"
    fi
  done
}

# The dedicated Storage and NATS clusters (ADR-0149, ADR-0150).
# shellcheck source=data.sh
. "$(dirname "${BASH_SOURCE[0]}")/data.sh"
