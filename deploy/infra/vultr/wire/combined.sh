# shellcheck shell=bash
# The values of the combined layout: one cluster that is Platform and workloads together, the first
# release's production setup (docs/guides/production-install.md). Sourced by wire.sh after lib.sh;
# pure renderers, like lib.sh.
#
# The layers, in the order the helmfile applies them (platform/ is the cluster's id):
#   base/                the dev stack's values without its single replicas (the charts' own counts)
#   shared/              deploy/infra/vultr/values, what differs from Kind
#   platform/generated/  deploy/examples/platform, the production settings
#   platform/values/     what follows from the layout, below
#
# Reads MC_LB_MANAGEMENT and MC_LB_TENANT (the addresses the load balancers connect from),
# MC_NODE_PUBLIC_IPS, MC_NODE_PRIVATE_IPS, MC_BACKUP_ENDPOINT, MC_BACKUP_REGION and MC_POSTGRES_BACKUP_BUCKET.
# MINERVA_TRACING (set or not) decides whether the services export traces.

MC_LOCAL_CLASS=local-path      # stores that keep their own replicas
MC_REPLICATED_CLASS=longhorn   # stores with one copy: the volume outlives its node
MC_K3S_RANGES="10.42.0.0/16 10.43.0.0/16"

# mc_check_load_balancers "CIDR..." "NODE_IP...": what Traefik may believe about the client's address.
# Tenant Pods connect to it too, so a range that holds a Pod or a node lets a tenant choose the
# address it is counted by.
mc_check_load_balancers() {
  python3 -I - "$1" "$2 $MC_K3S_RANGES" <<'PY'
import ipaddress, sys
trusted, ours = sys.argv[1].split(), [ipaddress.ip_network(n) for n in sys.argv[2].split()]
if not trusted:
    sys.exit("no address of the load balancer")
for cidr in trusted:
    try:
        net = ipaddress.ip_network(cidr)
    except ValueError as err:
        sys.exit(f"load balancer address: {err}")
    for own in ours:
        if net.overlaps(own):
            sys.exit(f"load balancer address {cidr} holds {own}, which is the cluster's own")
PY
}

# mc_example FILE OUT PLATFORM_DOMAIN STORAGE_CLASS: a production example with its blanks filled in.
mc_example() {
  local examples
  examples=$(cd "$(dirname "${BASH_SOURCE[0]}")/../../../examples" && pwd)
  sed -e "s#https://s3\.backup\.minerva\.example#$MC_BACKUP_ENDPOINT#g" -e "s#minerva\.example#$3#g" \
    -e "s#storageClassName: REPLACE_ME#storageClassName: $4#g" \
    -e "s#^  region: \"\"#  region: \"${MC_BACKUP_REGION:-}\"#" \
    -e "s#bucket: minerva-postgres-backups#bucket: ${MC_POSTGRES_BACKUP_BUCKET:-minerva-postgres-backups}#" \
    "$examples/$1" >"$2"
}

# mc_yaml_list ITEM...: a flow list.
mc_yaml_list() { local IFS=,; printf '[%s]' "$*"; }

# mc_combined_values NAME PLATFORM_DOMAIN ARCH: one release's values that follow from the layout.
mc_combined_values() {
  local name=$1 pd=$2 arch=$3 ip limits=()
  case $name in
    traefik)
      mc_traefik_node_common "$pd"
      # Each load balancer connects to the nodes' ports; one Traefik per node, so the old Pod stops
      # before the new one takes its ports.
      cat <<YAML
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
      hostPort: 8000
      forwardedHeaders:
        trustedIPs: $(mc_yaml_list $MC_LB_MANAGEMENT)
    # TLS passes through the tenant load balancer, so only the PROXY protocol can say who the client is.
    apps:
      hostPort: 443
      proxyProtocol:
        trustedIPs: $(mc_yaml_list $MC_LB_TENANT)
    appshttp:
      hostPort: 80
      proxyProtocol:
        trustedIPs: $(mc_yaml_list $MC_LB_TENANT)
YAML
      [ -n "${MINERVA_TRACING:-}" ] || printf '  tracing:\n    otlp:\n      enabled: false\n'
      ;;
    orchestrator)
      # Nodes answer on their public addresses, which are in no private range: only the ports the
      # tenant entrance uses (SEC-018).
      for ip in ${MC_NODE_PUBLIC_IPS:-}; do limits+=("{cidr: $ip/32, ports: [80, 443]}"); done
      cat <<YAML
config:
  appsBaseDomain: apps.$pd
  gatewayURL: https://api.$pd
  egressDenyCIDRs: [10.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.168.0.0/16]
  # The example runs the S3 gateway apart from the filer.
  storagePodLabels: {app.kubernetes.io/name: seaweedfs-s3-gateway}
  egressPortLimits: $(mc_yaml_list ${limits[@]+"${limits[@]}"})
database:
  requireAntiAffinity: true
YAML
      ;;
    build-controller)
      cat <<YAML
config:
  arch: $arch
  registryHost: registry.$pd
  registryToken:
    url: https://registry.$pd/token
YAML
      ;;
    # Build Pods push to the public name, through the load balancer.
    zot) printf 'networkPolicy:\n  admitTenantBuildPods: false\n' ;;
    function) printf 'dispatcher:\n  enabled: true\n' ;;
    workload-rbac) printf 'components:\n  githubInstallations: true\n' ;;
    nats-tenant)
      # nats.<domain> is the Service itself inside the cluster (mc_platform_coredns).
      cat <<YAML
networkPolicy:
  clientFrom:
    - namespaceSelector: {matchExpressions: [{key: paas.dev/project-id, operator: Exists}]}
    - namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: traefik}}
    - namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: function}}
      podSelector: {matchLabels: {app: function-trigger-dispatcher}}
YAML
      ;;
    project-admin)
      # The cluster the migration seeds; its Pods reach the apiserver by the in-cluster name.
      cat <<YAML
clusters:
  - id: default
    arch: $arch
    api_server_url: https://kubernetes.default.svc.cluster.local
    oidc_issuer: https://kubernetes.default.svc.cluster.local
    jwks_url: http://k8s-oidc-proxy.iam.svc.cluster.local:8118/openid/v1/jwks
YAML
      ;;
    # The operator promotes a standby, and stops where its plugin does not answer. With one Pod, a node
    # that takes it and a primary leaves the database down until the Pod has started elsewhere.
    cloudnative-pg | plugin-barman-cloud)
      cat <<YAML
$name:
  replicaCount: 2
  affinity:
    podAntiAffinity:
      preferredDuringSchedulingIgnoredDuringExecution:
        - weight: 100
          podAffinityTerm:
            topologyKey: kubernetes.io/hostname
            labelSelector: {matchLabels: {app.kubernetes.io/name: $name}}
YAML
      ;;
    # Just under the helmfile's 600 seconds: a first install also pulls images and creates volumes.
    postgres) printf 'revokePublicConnect:\n  timeoutSeconds: 580\n' ;;
    prometheus) printf 'backupJobAlerts:\n  etcdSnapshot: true\n  replicator: true\n' ;;
    # Longhorn enforces the size, unlike the dev stack's local-path: its 1 and 2 GiB fill up, and Jaeger then crashes.
    victorialogs) printf 'persistence:\n  storageClassName: %s\n  size: 20Gi\n' "$MC_REPLICATED_CLASS" ;;
    jaeger) printf 'persistence:\n  storageClassName: %s\n  size: 10Gi\n' "$MC_REPLICATED_CLASS" ;;
    web-console) printf 'replicaCount: 2\n' ;;
    mcp-adapter) printf 'replicas: 2\n' ;;
  esac
}
MC_COMBINED_OVERLAYS="cloudnative-pg plugin-barman-cloud postgres traefik orchestrator build-controller zot function workload-rbac nats-tenant project-admin prometheus victorialogs jaeger web-console mcp-adapter"

# mc_render_combined OUT PLATFORM_DOMAIN IMAGE_REGISTRY IMAGE_TAG ARCH
mc_render_combined() {
  local out=$1 pd=$2 registry=$3 tag=$4 arch=$5 name
  mc_check_load_balancers "$MC_LB_MANAGEMENT" "${MC_NODE_PUBLIC_IPS:-} ${MC_NODE_PRIVATE_IPS:-}" || return 1
  mc_check_load_balancers "$MC_LB_TENANT" "${MC_NODE_PUBLIC_IPS:-} ${MC_NODE_PRIVATE_IPS:-}" || return 1
  mkdir -p "$out/platform/generated" "$out/platform/values"
  mc_render_shared "$out" "$pd" "$registry" "$tag"
  # The dev stack runs one of everything; without these lines the charts' own counts hold.
  sed -i -E '/^[[:space:]]*(replicas|instances|replicaCount): 1[[:space:]]*(#.*)?$/d; /^replicas: \{public: 1, admin: 1\}$/d' "$out"/base/*.yaml

  mc_example platform/postgres.yaml "$out/platform/generated/postgres.yaml" "$pd" "$MC_LOCAL_CLASS"
  mc_example platform/prometheus.yaml "$out/platform/generated/prometheus.yaml" "$pd" "$MC_REPLICATED_CLASS"
  mc_example platform/traefik.yaml "$out/platform/generated/traefik.yaml" "$pd" "$MC_LOCAL_CLASS"
  for name in nats nats-tenant clickhouse; do
    mc_example platform/replicated-stores.yaml "$out/platform/generated/$name.yaml" "$pd" "$MC_LOCAL_CLASS"
  done
  for name in routing-controller storage-controller orchestrator build-controller; do
    mc_example platform/controllers.yaml "$out/platform/generated/$name.yaml" "$pd" "$MC_LOCAL_CLASS"
  done
  # Installed before the helmfile (combined prereqs), so outside its layers.
  for name in seaweedfs seaweedfs-meta; do
    mc_example "platform/$name.yaml" "$out/platform/$name.yaml" "$pd" "$MC_LOCAL_CLASS"
  done

  for name in $MC_COMBINED_OVERLAYS; do
    mc_combined_values "$name" "$pd" "$arch" >"$out/platform/values/$name.yaml"
  done
  # These files outlive a run, with what the operator added to them: only the line of the last run goes.
  sed -i '/^otlpEndpoint:/d' "$out"/platform/values/*.yaml
  # Without the Collector (ADR-0186) nobody listens there, and every exporter would retry forever.
  [ -z "${MINERVA_TRACING:-}" ] || mc_append_otlp_endpoint "$out/platform/values" releases.tsv
}

# mc_longhorn_values: Longhorn (deploy/dev/cluster/versions.env has no version: Kind runs none) for the
# stores with one copy. Without the policy a StatefulSet's Pod on a dead node keeps its volume, and
# never starts elsewhere.
MC_LONGHORN_VERSION=1.13.1
mc_longhorn_values() {
  cat <<YAML
persistence:
  defaultClass: true
  defaultClassReplicaCount: 2
defaultSettings:
  defaultReplicaCount: 2
  nodeDownPodDeletionPolicy: delete-both-statefulset-and-deployment-pod
# The chart closes its other components, but the UI only when it also makes an Ingress for it. The UI
# asks for no login and can delete every volume: a port-forward is the way in.
extraObjects:
  - apiVersion: networking.k8s.io/v1
    kind: NetworkPolicy
    metadata:
      name: longhorn-ui-closed
      namespace: longhorn-system
    spec:
      podSelector: {matchLabels: {app: longhorn-ui}}
      policyTypes: [Ingress]
YAML
}

# mc_combined_isolation_values PLATFORM_DOMAIN "NODE_IP..." NAMESPACE SAME_NS_HOST:PORT
#   OTHER_ENV_HOST:PORT OWN_FUNCTION OTHER_NAMESPACE/OTHER_FUNCTION: the values of
# deploy/helm/tenant-isolation-check. As in mc_isolation_values, a closed probe also passes when
# nothing listens.
mc_combined_isolation_values() {
  local pd=$1 ips=$2 ns=$3 same=$4 other=$5 own=$6 foreign=$7 ip port
  local gateway=http://traefik-fn-internal.traefik.svc.cluster.local:80/
  printf 'tenantNamespace: %s\nprobeTimeoutSeconds: 10\nprobes:\n' "$ns"
  mc_probe same-namespace "${same%:*}" "${same##*:}" open
  mc_probe internet 1.1.1.1 443 open
  mc_probe api "api.$pd" 443 open
  mc_probe s3 "s3.$pd" 443 open
  mc_probe nats "nats.$pd" 4222 open
  mc_probe other-environment "${other%:*}" "${other##*:}" closed
  mc_probe kubernetes-api kubernetes.default.svc.cluster.local 443 closed
  mc_probe traefik-internal traefik-internal.traefik.svc.cluster.local 8001 closed
  mc_probe traefik-metrics traefik-metrics.traefik.svc.cluster.local 9100 closed
  mc_probe prometheus prometheus.monitoring.svc.cluster.local 9090 closed
  mc_probe victorialogs victorialogs.monitoring.svc.cluster.local 9428 closed
  mc_probe alertmanager alertmanager.monitoring.svc.cluster.local 9093 closed
  mc_probe workload-auth workload-auth.paas-system.svc.cluster.local 8117 closed
  mc_probe postgres postgres-rw.postgres.svc.cluster.local 5432 closed
  mc_probe seaweedfs-meta seaweedfs-meta-rw.paas-storage.svc.cluster.local 5432 closed
  # These authenticate nobody, or trust the headers they receive.
  mc_probe longhorn-ui longhorn-frontend.longhorn-system.svc.cluster.local 80 closed
  mc_probe knative-activator activator-service.knative-serving.svc.cluster.local 80 closed
  mc_probe knative-autoscaler autoscaler.knative-serving.svc.cluster.local 8080 closed
  mc_probe kube-state-metrics kube-state-metrics.kube-system.svc.cluster.local 8080 closed
  mc_probe otel-collector otel-collector.monitoring.svc.cluster.local 4317 closed
  mc_probe jaeger-ui jaeger.monitoring.svc.cluster.local 16686 closed
  # etcd, the apiserver, the kubelet. Not 8000, the public API's entryPoint: tenants are admitted to it
  # (ADR-0081), and whether a node's own address leads there depends on the node the check runs on.
  for ip in $ips; do
    for port in 2379 6443 10250; do mc_probe "node-${ip//./-}-$port" "$ip" "$port" closed; done
  done
  printf 'httpProbes:\n'
  # What matters of that entryPoint: it asks for a login there too.
  mc_http_probe public-api-login "http://traefik.traefik.svc.cluster.local:8000/paas.project.v1.ProjectService/ListProjects" "api.$pd" 401
  mc_http_probe own-function "$gateway" "$own.$ns.svc" 200
  mc_http_probe other-function "$gateway" "${foreign#*/}.${foreign%%/*}.svc" 403
}
