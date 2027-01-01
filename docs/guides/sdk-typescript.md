# TypeScript SDK 開発者向けメモ

利用者向けのガイドは[docs-contentのsdk-typescript](../../web/packages/docs-content/content/sdk-typescript.md)（docs-portalに表示される）。共通の挙動は[sdk-common-behavior.md](../design/sdk-common-behavior.md)、方針は[ADR-0152](../adr/0152-sdk-languages-typescript-and-python-first-aligned-with-function-runtimes.md)。

## Kind stackでの結合テスト

`deploy/dev/cluster/stack.sh forward`（8000・4444）と `minerva auth login --profile kind` が済んでいるとき:

```sh
MINERVA_SDK_IT=1 pnpm --filter minerva-paas-sdk test src/integration
```

`MINERVA_SDK_IT` が無いときはスキップされる。プロファイルは `MINERVA_SDK_IT_PROFILE`（既定 `kind`）で切り替える。
