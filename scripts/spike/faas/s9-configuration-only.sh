#!/usr/bin/env bash
# S9: Knative ServiceをやめてConfigurationだけを作り、IngressRoute自前生成で公開・内部呼び出しする案（docs/spikes/function-spike-plan.md S9）。
# 前提: KNATIVE_PROVIDER=off で setup.sh を実行済み（Traefikに Knative provider が無い）。
# 使い方:
#   s9-configuration-only.sh basic              # Configuration→Revision Ready、公開(apps)・内部(fninternal)の0→1
#   s9-configuration-only.sh gc                 # Revisionが参照元なしで回収されるか（config-gcを短くして観察）
#   s9-configuration-only.sh create <from> <to> # Configuration＋IngressRoute×2＋Middleware×2＋ExternalName を一括作成（Pod 0）
#   s9-configuration-only.sh create-routes <from> <to> # Traefik側だけの規模確認: IngressRoute×2＋Middleware×2＋ExternalName＋ダミーService（Configurationは作らない）
#   s9-configuration-only.sh measure            # 収束件数・メモリ・Traefik CPU・反映遅延
set -euo pipefail

NS=env-s1
APPS_DOMAIN=${APPS_DOMAIN:-apps.localtest.me}
NAMESPACES=20

# fn_manifest <name> <namespace> <revision> <initial-scale>
fn_manifest() {
  local name=$1 ns=$2 rev=$3 init=${4:-1}
  cat <<YAML
apiVersion: serving.knative.dev/v1
kind: Configuration
metadata: {name: $name, namespace: $ns}
spec:
  template:
    metadata:
      name: $rev
      annotations: {autoscaling.knative.dev/initial-scale: "$init", autoscaling.knative.dev/min-scale: "0"}
    spec:
      runtimeClassName: gvisor
      securityContext: {runAsUser: 65532}
      containerConcurrency: 10
      timeoutSeconds: 60
      containers:
      - image: ghcr.io/knative/helloworld-go:latest
        ports: [{containerPort: 8080}]
        env: [{name: TARGET, value: "$name"}]
        resources: {requests: {cpu: 50m, memory: 64Mi}, limits: {cpu: 250m, memory: 128Mi}}
---
YAML
}

# route_manifest <name> <namespace> <revision>: 公開(apps)・内部(fninternal)のIngressRoute。S8と同じヘッダーMiddleware＋ForwardAuth。
route_manifest() {
  local name=$1 ns=$2 rev=$3
  cat <<YAML
apiVersion: traefik.io/v1alpha1
kind: Middleware
metadata: {name: $name-hdr, namespace: $ns}
spec:
  headers:
    customRequestHeaders: {Knative-Serving-Namespace: $ns, Knative-Serving-Revision: $rev}
---
apiVersion: traefik.io/v1alpha1
kind: Middleware
metadata: {name: $name-auth, namespace: $ns}
spec:
  forwardAuth:
    address: http://fauth.fauth.svc.cluster.local/cgi-bin/auth
    authResponseHeaders: [X-Minerva-Principal-Id]
    trustForwardHeader: false
---
apiVersion: traefik.io/v1alpha1
kind: IngressRoute
metadata: {name: $name, namespace: $ns}
spec:
  entryPoints: [apps]
  routes:
  - kind: Rule
    match: Host(\`$name-$ns.$APPS_DOMAIN\`)
    middlewares: [{name: $name-auth}, {name: $name-hdr}]
    services: [{name: $rev, port: 80}]
  tls: {}
---
apiVersion: traefik.io/v1alpha1
kind: IngressRoute
metadata: {name: $name-internal, namespace: $ns}
spec:
  entryPoints: [fninternal]
  routes:
  - kind: Rule
    match: Host(\`$name.$ns.svc\`)
    middlewares: [{name: $name-hdr}]
    services: [{name: $rev, port: 80}]
---
apiVersion: v1
kind: Service
metadata: {name: $name, namespace: $ns}
spec: {type: ExternalName, externalName: traefik-fn-internal.traefik.svc.cluster.local}
---
YAML
}

curlbox() {
  kubectl -n $NS get pod curlbox >/dev/null 2>&1 && return
  kubectl -n $NS apply -f - <<'YAML'
apiVersion: v1
kind: Pod
metadata: {name: curlbox, namespace: env-s1}
spec:
  runtimeClassName: gvisor
  securityContext: {runAsUser: 65532, runAsNonRoot: true, seccompProfile: {type: RuntimeDefault}}
  containers:
  - name: c
    image: curlimages/curl:8.10.1
    command: [sleep, "86400"]
    securityContext: {allowPrivilegeEscalation: false, capabilities: {drop: [ALL]}}
YAML
  kubectl -n $NS wait --for=condition=Ready pod/curlbox --timeout=120s
}

# 公開(apps)・web側の確認用。env-s1のNetworkPolicyは内部entryPoint(9082)以外へのegressを許さないので、
# クラスタ外クライアントの代わりにポリシーの無いdefault Namespaceから叩く。
curlext() {
  kubectl get pod curlext >/dev/null 2>&1 && return
  kubectl run curlext --image=curlimages/curl:8.10.1 --restart=Never --command -- sleep 86400
  kubectl wait --for=condition=Ready pod/curlext --timeout=120s
}

basic() {
  curlbox; curlext
  # 公開側のForwardAuthは認証先が無いので、basicでは付けない（認証の挙動はS8で確認済み）
  { fn_manifest s9a $NS s9a-v1 0; route_manifest s9a $NS s9a-v1; } | sed 's/middlewares: \[{name: s9a-auth}, {name: s9a-hdr}\]/middlewares: [{name: s9a-hdr}]/' | kubectl apply -f -
  echo "--- Configuration/Revision (no Route, no ksvc)"
  kubectl -n $NS wait --for=condition=Ready configuration/s9a --timeout=120s
  kubectl -n $NS get configuration,revision,sks,pa,svc
  kubectl -n $NS get revision s9a-v1 -o jsonpath='routingState={.metadata.labels.serving\.knative\.dev/routingState}{"\n"}'
  local ip; ip=$(kubectl -n traefik get svc traefik -o jsonpath='{.spec.clusterIP}')
  echo "--- public (apps entryPoint, HTTPS) 0->1"
  kubectl exec curlext -- curl -sk -m 30 -o /dev/null -w 'code=%{http_code} total=%{time_total}\n' --resolve "s9a-$NS.$APPS_DOMAIN:443:$ip" "https://s9a-$NS.$APPS_DOMAIN/"
  sleep 15
  echo "pods after idle: $(kubectl -n $NS get pod -l serving.knative.dev/revision=s9a-v1 --no-headers | wc -l)"
  echo "--- internal URL http://s9a.$NS.svc (ExternalName -> traefik-fn-internal:80 -> fninternal)"
  kubectl -n $NS exec curlbox -- curl -s -m 30 -o /dev/null -w 'code=%{http_code} total=%{time_total}\n' "http://s9a.$NS.svc/"
  echo "--- not reachable from the other entryPoint: web (8000) must 404"
  kubectl exec curlext -- curl -s -m 10 -o /dev/null -w 'web code=%{http_code}\n' -H "Host: s9a-$NS.$APPS_DOMAIN" "http://traefik.traefik.svc:8000/"
}

gc() {
  # 参照元(Route)の無いRevisionがGCされるかを観察する。v1→v2と進め、v1・v2のRevisionが残るかを時間を追って見る。
  kubectl -n knative-serving patch cm config-gc --type merge \
    -p '{"data":{"retain-since-create-time":"1m","retain-since-last-active-time":"1m","min-non-active-revisions":"0","max-non-active-revisions":"0"}}'
  { fn_manifest s9gc $NS s9gc-v1 0; route_manifest s9gc $NS s9gc-v1; } | kubectl apply -f -
  kubectl -n $NS wait --for=condition=Ready configuration/s9gc --timeout=120s
  fn_manifest s9gc $NS s9gc-v2 0 | kubectl apply -f -
  kubectl -n $NS wait --for=jsonpath='{.status.latestReadyRevisionName}'=s9gc-v2 configuration/s9gc --timeout=120s
  for t in 0 60 120 240; do
    sleep $(( t == 0 ? 0 : 60 ))
    echo "t+${t}s: $(kubectl -n $NS get revision -l serving.knative.dev/configuration=s9gc -o jsonpath='{range .items[*]}{.metadata.name}[{.metadata.labels.serving\.knative\.dev/routingState}] {end}')"
  done
  echo "--- GCを無効化して再現（retain系=disabled, max-non-active=disabled）"
  kubectl -n knative-serving patch cm config-gc --type merge \
    -p '{"data":{"retain-since-create-time":"disabled","retain-since-last-active-time":"disabled","min-non-active-revisions":"0","max-non-active-revisions":"disabled"}}'
  fn_manifest s9gc $NS s9gc-v3 0 | kubectl apply -f -
  kubectl -n $NS wait --for=jsonpath='{.status.latestReadyRevisionName}'=s9gc-v3 configuration/s9gc --timeout=120s
  sleep 240
  echo "after 240s (GC disabled): $(kubectl -n $NS get revision -l serving.knative.dev/configuration=s9gc -o jsonpath='{range .items[*]}{.metadata.name} {end}')"
  echo "--- rollback: templateの名前をv2へ戻す（v2のRevisionが残っていれば再利用できるか）"
  fn_manifest s9gc $NS s9gc-v2 0 | kubectl apply -f -
  sleep 10
  kubectl -n $NS get configuration s9gc -o jsonpath='latestCreated={.status.latestCreatedRevisionName} latestReady={.status.latestReadyRevisionName}{"\n"}'
  kubectl -n $NS get configuration s9gc -o jsonpath='{.status.conditions}{"\n"}'
}

create() {
  local from=$2 to=$3
  for n in $(seq 0 $((NAMESPACES - 1))); do kubectl create ns "cap-$(printf '%02d' "$n")" --dry-run=client -o yaml | kubectl apply -f - >/dev/null; done
  export -f fn_manifest route_manifest; export NAMESPACES APPS_DOMAIN
  seq $((from + 1)) "$to" | xargs -P 8 -n 25 bash -c '
    for i in "$@"; do ns=cap-$(printf "%02d" $((i % NAMESPACES))); fn_manifest fn-$i $ns fn-$i-v1 0; route_manifest fn-$i $ns fn-$i-v1; done | kubectl apply -f - >/dev/null' _
}

# Knativeの実体（Revision・Deployment・SKS・PA…）を作らずに、Traefikに載るIngressRoute等だけを増やす。
create_routes() {
  local from=$2 to=$3
  for n in $(seq 0 $((NAMESPACES - 1))); do kubectl create ns "cap-$(printf '%02d' "$n")" --dry-run=client -o yaml | kubectl apply -f - >/dev/null; done
  export -f route_manifest; export NAMESPACES APPS_DOMAIN
  seq $((from + 1)) "$to" | xargs -P 8 -n 25 bash -c '
    for i in "$@"; do ns=cap-$(printf "%02d" $((i % NAMESPACES)))
      route_manifest rt-$i $ns rt-$i-v1
      printf "apiVersion: v1\nkind: Service\nmetadata: {name: rt-%s-v1, namespace: %s}\nspec: {ports: [{port: 80}]}\n---\n" $i $ns
    done | kubectl apply -f - >/dev/null' _
}

measure() {
  echo "configurations=$(kubectl get configuration -A --no-headers | wc -l) ready=$(kubectl get configuration -A --no-headers | grep -c ' True ')"
  echo "ingressroutes=$(kubectl get ingressroute -A --no-headers | wc -l)"
  free -m | awk 'NR==2{print "host used="$3"MB avail="$7"MB"}'
  kubectl -n traefik top pod --no-headers 2>/dev/null || true
  kubectl -n knative-serving top pod --no-headers 2>/dev/null || true
  kubectl -n kube-system top pod --no-headers 2>/dev/null | grep -E 'kube-apiserver|etcd|controller-manager' || true
  # 反映遅延: ping@internalを返すIngressRouteを1本足して、200になるまでの時間
  curlext
  local ip name="probe-$RANDOM" start end code
  ip=$(kubectl -n traefik get svc traefik -o jsonpath='{.spec.clusterIP}')
  kubectl -n $NS apply -f - >/dev/null <<YAML
apiVersion: traefik.io/v1alpha1
kind: IngressRoute
metadata: {name: $name, namespace: $NS}
spec:
  entryPoints: [apps]
  routes:
  - {kind: Rule, match: "Host(\`$name.$APPS_DOMAIN\`)", services: [{name: ping@internal, kind: TraefikService}]}
  tls: {}
YAML
  start=$(date +%s.%N)
  for _ in $(seq 1 200); do
    code=$(kubectl exec curlext -- curl -sk -m 3 -o /dev/null -w '%{http_code}' --resolve "$name.$APPS_DOMAIN:443:$ip" "https://$name.$APPS_DOMAIN/" || true)
    [ "$code" = 200 ] && break
    sleep 0.2
  done
  end=$(date +%s.%N)
  echo "route reflect: code=$code after $(echo "$end - $start" | bc)s (kubectl exec overhead included)"
  kubectl -n $NS delete ingressroute "$name" >/dev/null
}

case ${1:-} in
  basic) basic ;;
  gc) gc ;;
  create) create "$@" ;;
  create-routes) create_routes "$@" ;;
  measure) measure ;;
  *) echo "usage: $0 basic|gc|create <from> <to>|measure" >&2; exit 2 ;;
esac
