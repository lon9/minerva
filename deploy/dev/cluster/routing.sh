#!/usr/bin/env bash
# Opt-in: make the dev cluster made by up.sh able to issue custom-domain
# certificates (ADR-0105) without the internet: Pebble (a test ACME CA), a
# CoreDNS rewrite that sends every *.custom-e2e.test name to the tenant
# Traefik, and the custom-domains-acme-http01 ClusterIssuer pointed at Pebble.
# Kept out of up.sh because Pebble is a test-only component. Needed by
# e2e/devcluster/custom_domain_*_test.go; the tests skip without it.
#
# Everything else the HTTP-01 path needs (cert-manager's gVisor solver flag,
# Traefik's acme-solver provider, the low-priority redirect router, the
# CustomDomain CRD) is installed by `make dev-cluster-up`, so run that first.
# Uses up.sh's dedicated kubeconfig.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../../.." && pwd)
# shellcheck source=versions.env
source "$ROOT/deploy/dev/cluster/versions.env"

CLUSTER=${DEV_CLUSTER_NAME:-minerva-dev}
STATE_DIR=${DEV_CLUSTER_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/minerva/dev-cluster}
export KUBECONFIG=${DEV_CLUSTER_KUBECONFIG:-$STATE_DIR/kubeconfig}

for tool in kind kubectl python3; do
  command -v "$tool" >/dev/null || { echo "missing required tool: $tool" >&2; exit 1; }
done
kind get clusters 2>/dev/null | grep -qx "$CLUSTER" ||
  { echo "cluster $CLUSTER is not up; run \`make dev-cluster-up\` first" >&2; exit 1; }
kubectl get crd customdomains.paas.dev >/dev/null 2>&1 ||
  { echo "the CustomDomain CRD is missing; rerun \`make dev-cluster-up\` to converge the cluster" >&2; exit 1; }

APPS_DOMAIN=${APPS_DOMAIN:-apps.localtest.me}
DNS_ZONE=custom-e2e.test
DEVDNS_IP=10.96.0.53 # pinned: routing-admin's ROUTING_DNS_RESOLVERS (stack-values/routing-admin.yaml)

TRAEFIK_IP() { kubectl -n traefik get svc traefik -o jsonpath='{.spec.clusterIP}'; }

# dev_dns_zone: render the zone files from the stored records and apply them. The serial is
# the clock, so the file plugin's reload picks every change up.
dev_dns_zone() {
  local ip records serial
  ip=$(TRAEFIK_IP)
  records=$(kubectl -n routing get cm dev-dns-records -o jsonpath='{.data.records}' 2>/dev/null || true)
  serial=$(date +%s)
  kubectl -n routing create configmap dev-dns --dry-run=client -o yaml \
    --from-literal=Corefile="$(cat <<COREFILE
.:53 {
    errors
    file /zones/db.$DNS_ZONE $DNS_ZONE {
        reload 2s
    }
    file /zones/db.probe routing-probe.$APPS_DOMAIN {
        reload 2s
    }
}
COREFILE
)" \
    --from-literal=db.$DNS_ZONE="\$ORIGIN $DNS_ZONE.
@ 60 IN SOA ns.$DNS_ZONE. admin.$DNS_ZONE. $serial 60 60 3600 5
@ 60 IN NS ns.$DNS_ZONE.
ns 60 IN A $ip
* 60 IN A $ip
$records" \
    --from-literal=db.probe="\$ORIGIN routing-probe.$APPS_DOMAIN.
@ 60 IN SOA ns.routing-probe.$APPS_DOMAIN. admin.routing-probe.$APPS_DOMAIN. $serial 60 60 3600 5
@ 60 IN NS ns.routing-probe.$APPS_DOMAIN.
ns 60 IN A $ip
@ 60 IN A $ip" | kubectl apply -f - >/dev/null
}

# `routing.sh dns-txt HOST TOKEN`: stand in for the owner of HOST (a name under custom-e2e.test)
# publishing the ownership TXT (ADR-0104) and pointing the name at the cluster. Wildcards do
# not cover a name that has a sibling record, so the A is written explicitly.
if [ "${1:-}" = dns-txt ]; then
  host=${2:?usage: routing.sh dns-txt HOST TOKEN}; token=${3:?usage: routing.sh dns-txt HOST TOKEN}
  case "$host" in *."$DNS_ZONE") ;; *) echo "HOST must end with .$DNS_ZONE" >&2; exit 1 ;; esac
  label=${host%".$DNS_ZONE"}
  records=$(kubectl -n routing get cm dev-dns-records -o jsonpath='{.data.records}' 2>/dev/null || true)
  records=$(grep -vE "^(_minerva-challenge\.)?${label//./\\.} " <<<"$records" || true)
  records+=$'\n'"$label 60 IN A $(TRAEFIK_IP)"$'\n'"_minerva-challenge.$label 60 IN TXT \"minerva-verification=$token\""
  kubectl -n routing create configmap dev-dns-records --from-literal=records="$records" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
  dev_dns_zone
  echo "published $host (TXT + A -> $(TRAEFIK_IP)); dev-dns reloads within seconds"
  exit 0
fi

# Test DNS: every name under custom-e2e.test resolves to the tenant Traefik.
# Both cert-manager's self-check and Pebble's validation resolve through here.
kubectl -n kube-system get cm coredns -o json | python3 -c '
import json, sys
d = json.load(sys.stdin)
c = d["data"]["Corefile"]
add = """    rewrite stop {
        name regex (.*)\\.custom-e2e\\.test\\.$ traefik.traefik.svc.cluster.local.
        answer auto
    }
"""
if "custom-e2e" not in c:
    c = c.replace("    kubernetes cluster.local", add + "    kubernetes cluster.local", 1)
d["data"]["Corefile"] = c
json.dump(d, sys.stdout)' | kubectl apply -f - >/dev/null
kubectl -n kube-system rollout restart deploy/coredns
kubectl -n kube-system rollout status deploy/coredns --timeout=90s

# Pebble: HTTP-01 validation goes to port 80 (its default is 5002) and DNS to the cluster's CoreDNS.
DNSIP=$(kubectl -n kube-system get svc kube-dns -o jsonpath='{.spec.clusterIP}')
kubectl apply -f - <<YAML
apiVersion: v1
kind: Namespace
metadata: {name: pebble}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: pebble-config, namespace: pebble}
data:
  pebble-config.json: |
    {"pebble":{"listenAddress":"0.0.0.0:14000","managementListenAddress":"0.0.0.0:15000",
     "certificate":"test/certs/localhost/cert.pem","privateKey":"test/certs/localhost/key.pem",
     "httpPort":80,"tlsPort":443,"ocspResponderURL":"","externalAccountBindingRequired":false}}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: pebble, namespace: pebble}
spec:
  replicas: 1
  selector: {matchLabels: {app: pebble}}
  template:
    metadata: {labels: {app: pebble}}
    spec:
      containers:
      - name: pebble
        image: ghcr.io/letsencrypt/pebble:$PEBBLE_VERSION
        args: ["-config","/cfg/pebble-config.json","-dnsserver","$DNSIP:53"]
        env: [{name: PEBBLE_VA_NOSLEEP, value: "1"}]
        ports: [{containerPort: 14000}, {containerPort: 15000}]
        volumeMounts: [{name: cfg, mountPath: /cfg}]
      volumes: [{name: cfg, configMap: {name: pebble-config}}]
---
apiVersion: v1
kind: Service
metadata: {name: pebble, namespace: pebble}
spec:
  selector: {app: pebble}
  ports: [{name: acme, port: 14000}, {name: mgmt, port: 15000}]
YAML
kubectl -n pebble rollout status deploy/pebble --timeout=120s

# The production issuer's shape (deploy/cluster/cert-manager/custom-domains-clusterissuer.yaml)
# with Pebble as the CA, so the Certificates routing-controller creates are issued for real.
kubectl apply -f - <<'YAML'
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata: {name: custom-domains-acme-http01}
spec:
  acme:
    server: https://pebble.pebble.svc.cluster.local:14000/dir
    skipTLSVerify: true
    privateKeySecretRef: {name: custom-domains-acme-account-key}
    solvers:
    - http01:
        ingress:
          ingressClassName: acme-solver
          serviceType: ClusterIP
          ingressTemplate:
            metadata:
              annotations:
                traefik.ingress.kubernetes.io/router.entrypoints: appshttp
YAML
kubectl wait --for=condition=Ready clusterissuer/custom-domains-acme-http01 --timeout=60s

# dev-dns: the "authoritative DNS of the domain owner" routing-admin asks (ADR-0104). It serves
# the custom-e2e.test zone (TXT/A written by `dns-txt`) and routing-probe.<apps domain> at the
# tenant Traefik; nothing else, so a Kubernetes name never answers from here.
kubectl create namespace routing --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl -n routing get cm dev-dns-records >/dev/null 2>&1 ||
  kubectl -n routing create configmap dev-dns-records --from-literal=records="" >/dev/null
dev_dns_zone
COREDNS_IMAGE=$(kubectl -n kube-system get deploy coredns -o jsonpath='{.spec.template.spec.containers[0].image}')
kubectl apply -f - <<YAML
apiVersion: apps/v1
kind: Deployment
metadata: {name: dev-dns, namespace: routing}
spec:
  replicas: 1
  selector: {matchLabels: {app: dev-dns}}
  template:
    metadata: {labels: {app: dev-dns}}
    spec:
      containers:
      - name: coredns
        image: $COREDNS_IMAGE
        imagePullPolicy: IfNotPresent
        args: ["-conf", "/etc/coredns/Corefile"]
        ports: [{containerPort: 53, protocol: UDP}, {containerPort: 53, protocol: TCP}]
        volumeMounts:
        - {name: conf, mountPath: /etc/coredns}
        - {name: conf, mountPath: /zones}
      volumes: [{name: conf, configMap: {name: dev-dns}}]
---
apiVersion: v1
kind: Service
metadata: {name: dev-dns, namespace: routing}
spec:
  clusterIP: $DEVDNS_IP
  selector: {app: dev-dns}
  ports: [{name: udp, port: 53, protocol: UDP}, {name: tcp, port: 53, protocol: TCP}]
YAML
kubectl -n routing rollout status deploy/dev-dns --timeout=90s

cat <<EOF2

custom-domain certificate issuance ready (Pebble).
  test names: *.custom-e2e.test  ->  Traefik
  owner DNS:  routing.sh dns-txt <name>.custom-e2e.test <verification token>  (dev-dns, $DEVDNS_IP)
  run: go test ./e2e/devcluster/ -run CustomDomain
EOF2
