# Python SDK 開発者向けメモ

利用者向けのガイドは[docs-contentのsdk-python](../../web/packages/docs-content/content/sdk-python.md)（docs-portalに表示される）。共通の挙動は[sdk-common-behavior.md](../design/sdk-common-behavior.md)、方針は[ADR-0152](../adr/0152-sdk-languages-typescript-and-python-first-aligned-with-function-runtimes.md)。ビルド・lint・型検査・テストのコマンドは[sdk/python/README.md](../../sdk/python/README.md)。

## Kind stackでの結合テスト

`deploy/dev/cluster/stack.sh forward`（8000・4444）と `minerva auth login --profile kind` が済んでいるとき:

```sh
cd sdk/python
MINERVA_SDK_IT=1 uv run pytest tests/integration
```

- `test_kind.py`: 保存済みrefresh_tokenからのトークン解決、Gateway経由のProject/Environment/Application一覧とページング、不正・欠落トークンの`UNAUTHENTICATED`写像。
- `test_kind_workloadidentity.py`: Node Functionをデプロイし、そのServiceAccountにBindingと読み取りRoleを付与、Podのprojected tokenを`kubectl exec`で取り出してホストのSDK `WorkloadIdentity`で実IAMと交換する。Projectを作るので10分前後かかる。`kubectl`のコンテキストは `MINERVA_SDK_IT_KUBE_CONTEXT`（既定 `kind-minerva-dev`）。

`MINERVA_SDK_IT` が無いときはスキップされる。プロファイルは `MINERVA_SDK_IT_PROFILE`（既定 `kind`）で切り替える。SDKをFunctionの中では動かしていない（inlineソースは64KBまで、SDKは未公開のため。TypeScriptと同じ）。
