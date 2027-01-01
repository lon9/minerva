#!/usr/bin/env bash
# FaaS 実機スパイクS1〜の検証環境（docs/spikes/function-spike-plan.md）。
# 前提: scripts/spike/setup-cluster.sh で作った kind + Cilium + gVisor のクラスタ
#   CLUSTER=minerva-spike-faas WORKDIR=<dir> KUBECONFIG=<file> scripts/spike/setup-cluster.sh
# に KUBECONFIG を向けて実行する。冪等。
#
# 入れるもの: 本番のAdmissionPolicy、cert-manager、Traefik（apps entryPoint + Knative provider）、
# *.apps.localtest.me のワイルドカード証明書（自己署名）、Knative Serving(serving-core)、
# 制約つきEnvironment Namespace env-s1（ADR-0081相当）。
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../../.." && pwd)
HERE=$ROOT/scripts/spike/faas
# shellcheck source=../../../deploy/dev/cluster/versions.env
source "$ROOT/deploy/dev/cluster/versions.env"
KNATIVE_VERSION=${KNATIVE_VERSION:-knative-v1.23.0}
APPS_DOMAIN=${APPS_DOMAIN:-apps.localtest.me}

# The admission policies are part of the workload-rbac chart (OPS-05).
for f in require-gvisor-runtimeclass require-restricted-pod-security; do
  helm template workload-rbac "$ROOT/deploy/helm/workload-rbac" --show-only "templates/admission-$f.yaml" | kubectl apply -f -
done

helm repo add jetstack https://charts.jetstack.io >/dev/null 2>&1 || true
helm repo add traefik https://traefik.github.io/charts >/dev/null 2>&1 || true
helm repo update jetstack traefik >/dev/null

helm upgrade --install cert-manager jetstack/cert-manager --version "$CERT_MANAGER_VERSION" \
  -n cert-manager --create-namespace --set crds.enabled=true --wait --timeout 240s

# Knative CRDs first: Traefik's Knative provider needs ingresses.networking.internal.knative.dev.
kubectl apply -f "https://github.com/knative/serving/releases/download/$KNATIVE_VERSION/serving-crds.yaml"
kubectl wait --for=condition=Established crd/ingresses.networking.internal.knative.dev --timeout=60s

# 本番(deploy/dev/traefik/apps/values.yaml)に Knative provider を足したTraefik。
# - publicentrypoints: providerは既定で全entryPoint(web/websecure/metrics含む)にrouterを作るので、必ず絞る（S1）。
#   FUNCTION_PUBLIC_ENTRYPOINT=apps: providerのrouterを公開(apps)に出す（S1〜S7）。
#   FUNCTION_PUBLIC_ENTRYPOINT=fninternal: 公開はFunctionReconcilerが自前生成するIngressRoute(ForwardAuth付き)に任せる（S8）。
# - privateentrypoints/privateservice: クラスタ内URL(<name>.<ns>.svc)の解決先。内部専用entryPoint fninternal(9082)を
#   traefik-fn-internal Service(80→9082)で受ける（S7）。
# KNATIVE_PROVIDER=off（S9）: Knative providerを入れない。fninternal entryPointだけ作り、IngressRouteを自前生成する。
FUNCTION_PUBLIC_ENTRYPOINT=${FUNCTION_PUBLIC_ENTRYPOINT:-apps}
KNATIVE_PROVIDER=${KNATIVE_PROVIDER:-on}
if [ "$KNATIVE_PROVIDER" = on ]; then
  TRAEFIK_ARGS="--providers.knative.publicentrypoints=$FUNCTION_PUBLIC_ENTRYPOINT,--providers.knative.privateentrypoints=fninternal,--entrypoints.fninternal.address=:9082,--providers.knative.publicservice.name=traefik,--providers.knative.publicservice.namespace=traefik,--providers.knative.privateservice.name=traefik-fn-internal,--providers.knative.privateservice.namespace=traefik"
  TRAEFIK_KNATIVE_SETS=(--set experimental.knative=true --set providers.knative.enabled=true)
else
  TRAEFIK_ARGS="--entrypoints.fninternal.address=:9082"
  TRAEFIK_KNATIVE_SETS=()
fi
helm upgrade --install traefik traefik/traefik --version "$TRAEFIK_CHART_VERSION" -n traefik --create-namespace \
  -f "$ROOT/deploy/dev/traefik/apps/values.yaml" \
  "${TRAEFIK_KNATIVE_SETS[@]}" --set api.insecure=true \
  --set "additionalArguments={$TRAEFIK_ARGS}" \
  --set service.spec.type=ClusterIP --set ports.web.exposedPort=8000 --set ports.websecure.expose.default=false \
  --wait --timeout 240s
kubectl apply -f - <<'YAML'
apiVersion: v1
kind: Service
metadata: {name: traefik-fn-internal, namespace: traefik}
spec:
  selector: {app.kubernetes.io/instance: traefik-traefik, app.kubernetes.io/name: traefik}
  ports: [{name: fninternal, port: 80, targetPort: 9082}]
YAML
kubectl apply -f "$ROOT/deploy/dev/traefik/apps/http-redirect.yaml"
kubectl apply -f "$ROOT/deploy/dev/traefik/apps/middlewares.yaml" -f "$ROOT/deploy/dev/cluster/apps-selfsigned-issuer.yaml"
sed -e "s#__APPS_DOMAIN__#$APPS_DOMAIN#" -e "s#name: apps-acme-dns01#name: apps-selfsigned#" \
  "$ROOT/deploy/cluster/cert-manager/apps-wildcard-certificate.yaml" | kubectl apply -f -
kubectl -n traefik wait --for=condition=Ready certificate/apps-wildcard --timeout=120s
kubectl apply -f "$ROOT/deploy/dev/traefik/apps/tlsstore.yaml"

# Knative Serving core（ネットワーク層はTraefik自身）
kubectl apply -f "https://github.com/knative/serving/releases/download/$KNATIVE_VERSION/serving-core.yaml"
if [ "$KNATIVE_PROVIDER" = on ]; then
  kubectl -n knative-serving patch cm config-network --type merge \
    -p '{"data":{"ingress-class":"traefik.ingress.networking.knative.dev","domain-template":"{{.Name}}.{{.Domain}}"}}'
fi
kubectl -n knative-serving patch cm config-domain --type merge -p "{\"data\":{\"$APPS_DOMAIN\":\"\"}}"
# S2: gVisor・securityContextを使うための機能フラグ（secure-pod-defaultsでseccomp/capabilities/runAsNonRootは自動）
kubectl -n knative-serving patch cm config-features --type merge \
  -p '{"data":{"kubernetes.podspec-runtimeclassname":"enabled","kubernetes.podspec-securitycontext":"enabled","secure-pod-defaults":"enabled"}}'
# S3/S4: scale-to-zeroを短く、初期スケール0を許可。メトリクスはPrometheus形式（既定はnone）
kubectl -n knative-serving patch cm config-autoscaler --type merge \
  -p '{"data":{"scale-to-zero-grace-period":"5s","stable-window":"6s","allow-zero-initial-scale":"true"}}'
kubectl -n knative-serving patch cm config-observability --type merge \
  -p '{"data":{"request-metrics-protocol":"prometheus","metrics-protocol":"prometheus"}}'
kubectl -n knative-serving rollout status deploy --timeout=240s 2>&1 | tail -5

kubectl apply -f "$ROOT/scripts/spike/routing/env-ns.yaml"
kubectl apply -f "$HERE/knative-netpol.yaml"
echo "setup done"
