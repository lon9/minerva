#!/usr/bin/env bash
# ルーティングサービス 実機スパイクS2: カナリア中のApplicationに対し、既定ホスト名とカスタムドメインの
# 2本のIngressRouteが同じTraefikServiceを指しても、Flaggerの重み付けとロールバックが正しく効くか。
# 前提: setup.sh で作ったクラスタ(KUBECONFIG設定済み)。
#   1) 健全な新バージョン(v2)へのカナリア → 両ホストに25%→50%の重みが掛かり、昇格する
#   2) 5xxを返す新バージョンへのカナリア → 両ホストの失敗が分析に入り、primary=100へロールバックする
# 負荷は両ホストへランダムに打つ（交互に打つと、2本のRouteが共有する1つの重み付けバランサの
# 順番と同期して、片方のホストに偏って見える）。
set -euo pipefail

NS=env-s1
APP=app-s2
DEFAULT_HOST=s2.apps.localtest.me
CUSTOM_HOST=s2.spike.test
SAMPLE_S=${SAMPLE_S:-8}

kubectl apply -f - <<YAML
apiVersion: cert-manager.io/v1
kind: Certificate
metadata: {name: cd-s2, namespace: $NS}
spec:
  secretName: cd-s2-tls
  dnsNames: [$CUSTOM_HOST]
  issuerRef: {kind: ClusterIssuer, name: custom-domains-acme-http01}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: $APP, namespace: $NS}
spec:
  replicas: 1
  selector: {matchLabels: {app: $APP}}
  template:
    metadata: {labels: {app: $APP}}
    spec:
      runtimeClassName: gvisor
      securityContext: {runAsNonRoot: true, runAsUser: 65532, seccompProfile: {type: RuntimeDefault}}
      containers:
      - name: web
        image: busybox:1.37
        env: [{name: VERSION, value: v1}]
        command: [sh, -c, "mkdir -p /tmp/www; echo \$VERSION > /tmp/www/index.html; httpd -f -p 8080 -h /tmp/www"]
        securityContext: {allowPrivilegeEscalation: false, capabilities: {drop: [ALL]}}
        ports: [{containerPort: 8080}]
---
apiVersion: flagger.app/v1beta1
kind: Canary
metadata: {name: $APP, namespace: $NS}
spec:
  provider: traefik
  targetRef: {apiVersion: apps/v1, kind: Deployment, name: $APP}
  progressDeadlineSeconds: 120
  service: {port: 8080, targetPort: 8080}
  analysis:
    interval: 10s
    threshold: 5
    stepWeights: [25, 50]
    metrics:
    - name: error-rate
      thresholdRange: {max: 1}
      interval: 30s
      templateRef: {name: error-rate, namespace: flagger-system}
YAML
kubectl -n "$NS" wait --for=condition=Ready certificate/cd-s2 --timeout=180s
for _ in $(seq 1 40); do
  [ "$(kubectl -n $NS get canary $APP -o jsonpath='{.status.phase}' 2>/dev/null)" = Initialized ] && break
  sleep 4
done

# 既定ホスト名(ワイルドカード)とカスタムドメイン(個別証明書)が、同じTraefikServiceを指す
kubectl apply -f - <<YAML
apiVersion: traefik.io/v1alpha1
kind: IngressRoute
metadata: {name: $APP, namespace: $NS}
spec:
  entryPoints: [apps]
  routes: [{kind: Rule, match: "Host(\`$DEFAULT_HOST\`)", services: [{name: $APP, kind: TraefikService}]}]
  tls: {}
---
apiVersion: traefik.io/v1alpha1
kind: IngressRoute
metadata: {name: cd-s2, namespace: $NS}
spec:
  entryPoints: [apps]
  routes: [{kind: Rule, match: "Host(\`$CUSTOM_HOST\`)", services: [{name: $APP, kind: TraefikService}]}]
  tls: {secretName: cd-s2-tls}
YAML

kubectl delete pod loadgen --ignore-not-found --wait >/dev/null
trap 'kubectl delete pod loadgen --ignore-not-found --wait=false >/dev/null' EXIT
kubectl run loadgen --restart=Never --image=curlimages/curl:8.11.1 -- sh -c "
IP=\$(getent hosts traefik.traefik.svc.cluster.local | cut -d' ' -f1)
while true; do
  if [ \$((RANDOM % 2)) -eq 0 ]; then h=$DEFAULT_HOST; else h=$CUSTOM_HOST; fi
  code=\$(curl -sk -m 3 -o /tmp/b -w '%{http_code}' --resolve \$h:443:\$IP https://\$h/); echo \"\$h \$code \$(head -c 8 /tmp/b | tr -d '\\n')\"
  sleep 0.05
done" >/dev/null
kubectl wait --for=condition=Ready pod/loadgen --timeout=60s >/dev/null
sleep 5

observe() { # 回数
  for _ in $(seq 1 "$1"); do
    phase=$(kubectl -n $NS get canary $APP -o jsonpath='{.status.phase} w={.status.canaryWeight} fails={.status.failedChecks}')
    ts=$(kubectl -n $NS get traefikservice $APP -o jsonpath='{range .spec.weighted.services[*]}{.name}={.weight} {end}')
    dist=$(kubectl logs loadgen --since="${SAMPLE_S}s" | sort | uniq -c | tr -s ' ' | tr '\n' ';')
    echo "$(date +%T) $phase | $ts| $dist"
    sleep "$SAMPLE_S"
  done
}

echo "== 1) 健全な v2 へのカナリア"
kubectl -n $NS set env deploy/$APP VERSION=v2 >/dev/null
observe 12

echo "== 2) 5xx を返す新バージョンへのカナリア（ロールバックされるはず）"
kubectl -n $NS patch deploy $APP --type=json -p='[{"op":"replace","path":"/spec/template/spec/containers/0/command","value":["sh","-c","while true; do printf \"HTTP/1.1 500 Internal Server Error\\r\\nContent-Length: 3\\r\\nConnection: close\\r\\n\\r\\nerr\" | nc -l -p 8080; done"]}]' >/dev/null
observe 14
kubectl -n $NS get canary $APP -o jsonpath='{.status.phase}: {.status.conditions[0].message}{"\n"}'
kubectl -n $NS get traefikservice $APP -o jsonpath='{range .spec.weighted.services[*]}{.name}={.weight} {end}{"\n"}'
