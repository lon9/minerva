# ADR-0192: Go SDKを先に、v0.xとして公開する

**Date**: 2027-01-01
**Status**: proposed
**Deciders**: lon9

## Context

[ADR-0152](./0152-sdk-languages-typescript-and-python-first-aligned-with-function-runtimes.md) Decision 8は、
SDKのレジストリ公開を別に決めるとしていた。リポジトリはPublicになり、Apache-2.0のLICENSEも各SDKにある。

- Go SDKは、`proto/paas`をダミーのバージョンと`replace`で参照していた。`replace`は利用する側では効かないため、`go get`が失敗した。
- TypeScript SDKはビルドが無く`.ts`のまま。Python SDKは、wheelに生成コードが入らない。どちらも配布名が決まっていない。

## Decision

1. Go SDKを先に公開する。TypeScriptとPythonは、配布名を決めてパッケージを直してから別に決める。
2. `proto/paas`と`sdk/go`を、同じバージョンで同じコミットに`proto/paas/vX.Y.Z`・`sdk/go/vX.Y.Z`のタグを打って公開する。
3. バージョンはv0.xとし、互換性を保証しない。「破壊的変更を許す」という現在の方針は変えない。
4. タグを打つ前に、`scripts/check-sdk-go-consumer.sh`で利用する側からのインストールを確認する。手順は[CONTRIBUTING.md](../CONTRIBUTING.md)の"Releasing the Go SDK"。

## Alternatives Considered

### Alternative 1: `proto/paas`を`sdk/go`のモジュールに取り込む
- **Pros**: タグが1つで済む。
- **Cons**: 生成コードの配置とすべてのimportを変える必要がある。
- **Why not**: サーバー側も`proto/paas`を使うため、分けたままのほうが変更が小さい。

## Consequences

### Positive
- 利用者が`go get`でSDKを使える。

### Negative
- リリースのたびに、3つの`go.mod`のバージョンを上げる。
- 公開したバージョンは取り消して作り直せない。

### Risks
- **バージョンの上げ忘れ**: リポジトリ内のビルドとテストは通るが、利用者は古い`proto/paas`を取得する。タグ前の確認スクリプトで検出する。
