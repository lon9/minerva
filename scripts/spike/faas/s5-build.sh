#!/usr/bin/env bash
# S5: Functions Framework契約のBuildpacks（Google Cloud Buildpacks builder）を、既存のBuild Pod
# (services/build/build_containers.go) と同じ構成（gVisor・非root・PSS restricted・layoutモード）で走らせる。
# 使い方: s5-build.sh <node|python|go> <関数名(GOOGLE_FUNCTION_TARGET)>
# 前提: setup.sh済みのクラスタ。Namespace build-s5 を作り、結果Podのログとexit codeを表示する。
set -euo pipefail
LANG_=$1; TARGET=$2
HERE=$(cd "$(dirname "$0")" && pwd)
BUILDER=${BUILDER:-gcr.io/buildpacks/builder:google-24}
RUN_IMAGE=${RUN_IMAGE:-gcr.io/buildpacks/google-24/run:latest}
CRANE=${CRANE:-gcr.io/go-containerregistry/crane:debug}
UID_=33

kubectl create ns build-s5 --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl label ns build-s5 pod-security.kubernetes.io/enforce=restricted --overwrite >/dev/null
kubectl -n build-s5 delete pod build-"$LANG_" --ignore-not-found >/dev/null
kubectl -n build-s5 delete cm src-"$LANG_" --ignore-not-found >/dev/null
kubectl -n build-s5 create cm src-"$LANG_" --from-file="$HERE/s5/$LANG_/" >/dev/null

SC="{runAsUser: $UID_, runAsGroup: $UID_, runAsNonRoot: true, allowPrivilegeEscalation: false, privileged: false, capabilities: {drop: [ALL]}, seccompProfile: {type: RuntimeDefault}}"
kubectl apply -f - <<YAML
apiVersion: v1
kind: Pod
metadata: {name: build-$LANG_, namespace: build-s5}
spec:
  runtimeClassName: gvisor
  restartPolicy: Never
  securityContext: {fsGroup: $UID_}
  volumes:
  - {name: src-cm, configMap: {name: src-$LANG_}}
  - {name: workspace, emptyDir: {}}
  - {name: out, emptyDir: {}}
  - {name: tmp, emptyDir: {}}
  initContainers:
  - name: stage
    image: $CRANE
    command: [/busybox/sh, -c]
    args:
    - |
      set -e
      mkdir -p /workspace/src /out/image/gcr.io/buildpacks/google-24/run
      cp -rL /src-cm/. /workspace/src/
      crane pull --format=oci --platform=linux/amd64 $RUN_IMAGE /out/image/gcr.io/buildpacks/google-24/run/latest
    securityContext: $SC
    volumeMounts: [{name: src-cm, mountPath: /src-cm}, {name: workspace, mountPath: /workspace}, {name: out, mountPath: /out}]
  - name: build
    image: $BUILDER
    command: [/bin/sh, -c]
    args:
    - |
      set -e
      mkdir -p /tmp/platform/env
      [ -n "${NO_PTY_FIX:-}" ] || printf '%s' true > /tmp/platform/env/BP_DISABLE_PTY
      printf '%s' $TARGET > /tmp/platform/env/GOOGLE_FUNCTION_TARGET
      exec /cnb/lifecycle/creator -app=/workspace/src -layers=/tmp/layers -platform=/tmp/platform -layout -layout-dir=/out/image -run-image=$RUN_IMAGE app
    env: [{name: CNB_PLATFORM_API, value: "0.13"}, {name: CNB_EXPERIMENTAL_MODE, value: warn}]
    securityContext: $SC
    volumeMounts: [{name: workspace, mountPath: /workspace}, {name: out, mountPath: /out}, {name: tmp, mountPath: /tmp}]
    resources: {requests: {cpu: 500m, memory: 1Gi}, limits: {cpu: "2", memory: 4Gi}}
  containers:
  - name: done
    image: $CRANE
    command: [/busybox/sh, -c, "ls /out/image; sleep 3600"]
    securityContext: $SC
    volumeMounts: [{name: out, mountPath: /out}]
YAML
SECONDS=0
until [ "$(kubectl -n build-s5 get pod build-$LANG_ -o jsonpath='{.status.initContainerStatuses[?(@.name=="build")].state.terminated.reason}' 2>/dev/null)" != "" ] || [ "$SECONDS" -gt 900 ]; do sleep 5; done
echo "elapsed=${SECONDS}s"
kubectl -n build-s5 get pod build-"$LANG_" -o jsonpath='{range .status.initContainerStatuses[*]}{.name}{" exit="}{.state.terminated.exitCode}{" "}{.state.terminated.reason}{"\n"}{end}'
kubectl -n build-s5 logs build-"$LANG_" -c build --tail=25
