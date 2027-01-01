# 作業場所のスパイクの再現手順

結果は[agent-workspace-spike-results.md](../../../docs/spikes/agent-workspace-spike-results.md)。`minerva-dev`（Kind、CiliumとgVisorが入った状態）で、このディレクトリから実行する。Pythonは`PyYAML`が要る。

```sh
export KUBECONFIG=$HOME/.local/state/minerva/dev-cluster/kubeconfig
base=https://github.com/kubernetes-sigs/agent-sandbox/releases/download/v1.0.14
kubectl apply --server-side -f $base/sandbox-with-extensions.yaml
kubectl apply -f base.yaml
kubectl -n env-spike-sandbox get netpol ws-network-policy -o yaml   # テンプレートの既定のポリシー
kubectl -n env-spike-sandbox patch sandboxtemplate ws --type=merge -p '{"spec":{"networkPolicyManagement":"Unmanaged"}}'
python3 start.py                       # 起動時間
kubectl -n env-spike-sandbox delete sandboxwarmpool pool
python3 exec.py                        # execとファイル転送。boxというSandboxを残す
kubectl -n env-spike-sandbox exec -i box -- python3 - < egress.py   # ポリシー適用前
kubectl apply -f cnp.yaml
kubectl -n env-spike-sandbox exec -i box -- python3 - < egress.py   # 適用後
kubectl -n env-spike-sandbox exec -i box -- python3 - < front.py    # Hostの書き換え
python3 life.py                        # 停止、再開、期限
kubectl apply -f idle.yaml && ./memory.sh env-spike-sandbox idle-gvisor && ./memory.sh spike-runc idle-runc

kubectl delete ns env-spike-sandbox spike-runc
kubectl delete -f $base/sandbox-with-extensions.yaml
```

`cnp.yaml`は`serverNames`を含む最後の形である。FQDNだけの結果は、この行を外して取った。

## execのadmissionと、Ciliumの拒否ルール

agent-sandboxは要らない。

```sh
# execをPod名で絞る。適用先はspike-execのNamespaceだけ
kubectl apply -f exec-admission.yaml
for p in ws-a other-a; do kubectl -n spike-exec run $p --image=docker.io/library/python:3.13-slim --command -- sleep 300; done
kubectl -n spike-exec wait --for=condition=Ready pod/ws-a pod/other-a
kubectl -n spike-exec exec ws-a -- true                       # 通る
kubectl -n spike-exec exec other-a -- true                    # 拒否される
kubectl -n spike-exec attach other-a                          # 拒否される
kubectl -n spike-exec cp deny-probe.py other-a:/tmp/x         # 拒否される
kubectl delete -f exec-admission.yaml

# 許可のNetworkPolicyより拒否が優先されるか
kubectl apply -f deny.yaml
for p in plain ws; do kubectl -n spike-deny run $p --image=docker.io/library/python:3.13-slim --overrides='{"spec":{"runtimeClassName":"gvisor"}}' --command -- sleep 600; done
kubectl -n spike-deny label pod ws spike/workspace=true
kubectl -n spike-deny wait --for=condition=Ready pod/plain pod/ws
for p in plain ws; do kubectl -n spike-deny exec -i $p -- python3 - < deny-probe.py; done
kubectl -n spike-deny exec ws -- sh -c 'cd /tmp && nohup python3 -m http.server 8000 >/dev/null 2>&1 &'
kubectl -n spike-deny exec plain -- python3 -c "import socket; socket.create_connection(('$(kubectl -n spike-deny get pod ws -o jsonpath='{.status.podIP}')',8000),timeout=4)"   # 時間切れになる
kubectl delete ns spike-deny
```

