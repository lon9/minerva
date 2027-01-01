#!/usr/bin/env bash
# ルーティングサービス 実機スパイクS1・S2・S3 の検証環境（docs/spikes/routing-service-spike-plan.md）。
# 前提: scripts/spike/setup-cluster.sh で作った kind + Cilium + gVisor のクラスタ
#   CLUSTER=minerva-spike-routing WORKDIR=<dir> KUBECONFIG=<file> scripts/spike/setup-cluster.sh
# に、KUBECONFIG を向けて実行する。冪等（helm upgrade / kubectl apply）。
#
# 入れるもの: 本番のAdmissionPolicy、cert-manager、Traefik（apps entryPoint + acme-solver限定の
# kubernetesIngress provider、80番はルーターレベルの低優先度リダイレクト）、Pebble（テスト用ACME CA）、
# CoreDNSの書き換え（*.spike.test → Traefik）、ClusterIssuer custom-domains-acme-http01、Flagger、Prometheus、
# 制約つきEnvironment Namespace env-s1（ADR-0081相当）と、その中のアプリ app-s1。
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../../.." && pwd)
HERE=$ROOT/scripts/spike/routing
# shellcheck source=../../../deploy/dev/cluster/versions.env
source "$ROOT/deploy/dev/cluster/versions.env"
PEBBLE_VERSION=${PEBBLE_VERSION:-2.10.0}
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

# The admission policies are part of the workload-rbac chart (OPS-05).
for f in require-gvisor-runtimeclass require-restricted-pod-security; do
  helm template workload-rbac "$ROOT/deploy/helm/workload-rbac" --show-only "templates/admission-$f.yaml" | kubectl apply -f -
done

helm repo add jetstack https://charts.jetstack.io >/dev/null 2>&1 || true
helm repo add traefik https://traefik.github.io/charts >/dev/null 2>&1 || true
helm repo add flagger https://flagger.app >/dev/null 2>&1 || true
helm repo update jetstack traefik flagger >/dev/null

# cert-manager: solver Pod は podTemplate で runtimeClassName を設定できない。コントローラーのフラグで
# 全solver Podにgvisorを付ける（ADR-0081のrequire-gvisor-runtimeclassを通すため。S1の結果）。
helm upgrade --install cert-manager jetstack/cert-manager --version "$CERT_MANAGER_VERSION" \
  -n cert-manager --create-namespace --set crds.enabled=true \
  --set 'extraArgs={--acme-http01-solver-runtime-class-name=gvisor}' --wait --timeout 240s

# Traefik: 80番(appshttp)のentryPointレベルのリダイレクトを外す。entryPointレベルのリダイレクトは
# ルーターより先に効き、HTTP-01のチャレンジ経路(/.well-known/acme-challenge/)もHTTPSへ飛ばして404になる。
# 代わりに最低優先度のルーターでリダイレクトする（下のIngressRoute）。
python3 - "$ROOT/deploy/dev/traefik/apps/values.yaml" >"$TMP/apps-values.yaml" <<'PY'
import re, sys
t = open(sys.argv[1]).read()
print(re.sub(r"    http:\n      redirections:\n        entryPoint:\n          to: apps\n          scheme: https\n          permanent: true\n", "", t))
PY
cat >"$TMP/ingress-values.yaml" <<'YAML'
providers:
  kubernetesIngress:
    enabled: true
    ingressClass: acme-solver
    allowExternalNameServices: false
    publishedService:
      enabled: false
YAML
helm upgrade --install traefik traefik/traefik --version "$TRAEFIK_CHART_VERSION" -n traefik --create-namespace \
  -f "$TMP/apps-values.yaml" -f "$TMP/ingress-values.yaml" \
  --set service.spec.type=ClusterIP --set ports.web.exposedPort=8000 --set ports.websecure.expose.default=false \
  --set metrics.prometheus.addServicesLabels=true --wait --timeout 240s
kubectl apply -f "$ROOT/deploy/dev/traefik/apps/middlewares.yaml" -f "$ROOT/deploy/dev/cluster/apps-selfsigned-issuer.yaml"
sed -e "s#__APPS_DOMAIN__#apps.localtest.me#" -e "s#name: apps-acme-dns01#name: apps-selfsigned#" \
  "$ROOT/deploy/cluster/cert-manager/apps-wildcard-certificate.yaml" | kubectl apply -f -
kubectl -n traefik wait --for=condition=Ready certificate/apps-wildcard --timeout=120s
kubectl apply -f "$ROOT/deploy/dev/traefik/apps/tlsstore.yaml"

# kubernetesIngress provider は、spec.ingressClassName が指すIngressClassリソースが無いと無視する（S1で確認）。
kubectl apply -f - <<'YAML'
apiVersion: networking.k8s.io/v1
kind: IngressClass
metadata: {name: acme-solver}
spec: {controller: traefik.io/ingress-controller}
---
apiVersion: traefik.io/v1alpha1
kind: Middleware
metadata: {name: redirect-https, namespace: traefik}
spec:
  redirectScheme: {scheme: https, permanent: true}
---
# priority: 1 は solver のIngress（ルールの長さが優先度になる）より必ず低い
apiVersion: traefik.io/v1alpha1
kind: IngressRoute
metadata: {name: http-to-https, namespace: traefik}
spec:
  entryPoints: [appshttp]
  routes:
  - match: HostRegexp(`.+`)
    kind: Rule
    priority: 1
    middlewares: [{name: redirect-https}]
    services: [{kind: TraefikService, name: noop@internal}]
YAML

# テスト用DNS: *.spike.test をTraefikのServiceへ。cert-manager(自己チェック)もPebble(検証)もここを引く。
kubectl -n kube-system get cm coredns -o json | python3 -c '
import json, sys
d = json.load(sys.stdin)
c = d["data"]["Corefile"]
add = """    rewrite stop {
        name regex (.*)\\.spike\\.test\\.$ traefik.traefik.svc.cluster.local.
        answer auto
    }
"""
if "spike" not in c:
    c = c.replace("    kubernetes cluster.local", add + "    kubernetes cluster.local", 1)
d["data"]["Corefile"] = c
json.dump(d, sys.stdout)' | kubectl apply -f - >/dev/null
kubectl -n kube-system rollout restart deploy/coredns
kubectl -n kube-system rollout status deploy/coredns --timeout=90s

# Pebble: HTTP-01の検証をポート80へ打たせる（既定は5002）。DNSはクラスタのCoreDNS。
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

# ClusterIssuer: 本番のcustom-domains-acme-http01の形。solverのIngressはappshttp(80)だけに付ける
# （annotationが無いと apps(443)・web(8000)にもチャレンジ経路が出る。S1で確認）。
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

# S2用: Prometheus + Flagger + 本番のMetricTemplate
sed "s#__PROMETHEUS_IMAGE__#$PROMETHEUS_IMAGE#" "$ROOT/deploy/dev/cluster/prometheus.yaml" | kubectl apply -f -
kubectl -n traefik rollout status deploy/prometheus --timeout=120s
helm dependency build "$ROOT/deploy/helm/flagger" >/dev/null
helm upgrade --install flagger "$ROOT/deploy/helm/flagger" -n traefik \
  --set flagger.meshProvider=traefik --set flagger.metricsServer=http://prometheus.traefik:9090 \
  --set prometheusAddress=http://prometheus.traefik:9090 --wait --timeout 240s

# 制約つきEnvironment Namespace env-s1 と、その中のアプリ
kubectl apply -f "$HERE/env-ns.yaml"
kubectl apply -f - <<'YAML'
apiVersion: apps/v1
kind: Deployment
metadata: {name: app-s1, namespace: env-s1}
spec:
  replicas: 1
  selector: {matchLabels: {app: app-s1}}
  template:
    metadata: {labels: {app: app-s1}}
    spec:
      runtimeClassName: gvisor
      securityContext: {runAsNonRoot: true, runAsUser: 65532, seccompProfile: {type: RuntimeDefault}}
      containers:
      - name: web
        image: busybox:1.37
        command: [sh, -c, "mkdir -p /tmp/www; echo hello-from-app-s1 > /tmp/www/index.html; httpd -f -p 8080 -h /tmp/www"]
        securityContext: {allowPrivilegeEscalation: false, capabilities: {drop: [ALL]}}
        ports: [{containerPort: 8080}]
---
apiVersion: v1
kind: Service
metadata: {name: app-s1, namespace: env-s1}
spec: {selector: {app: app-s1}, ports: [{port: 8080}]}
YAML
kubectl -n env-s1 rollout status deploy/app-s1 --timeout=120s

# 動作確認（S1）: 証明書が発行され、HTTPSでアプリに届く
kubectl apply -f - <<'YAML'
apiVersion: cert-manager.io/v1
kind: Certificate
metadata: {name: cd-a, namespace: env-s1}
spec:
  secretName: cd-a-tls
  dnsNames: [a.spike.test]
  issuerRef: {kind: ClusterIssuer, name: custom-domains-acme-http01}
  privateKey: {rotationPolicy: Always}
---
apiVersion: traefik.io/v1alpha1
kind: IngressRoute
metadata: {name: cd-a, namespace: env-s1}
spec:
  entryPoints: [apps]
  routes: [{kind: Rule, match: "Host(`a.spike.test`)", services: [{name: app-s1, port: 8080}]}]
  tls: {secretName: cd-a-tls}
YAML
kubectl -n env-s1 wait --for=condition=Ready certificate/cd-a --timeout=180s
echo "setup done. S1 smoke: kubectl run c --rm -i --restart=Never --image=curlimages/curl:8.11.1 -- curl -sk --resolve a.spike.test:443:\$(kubectl -n traefik get svc traefik -o jsonpath='{.spec.clusterIP}') https://a.spike.test/"
