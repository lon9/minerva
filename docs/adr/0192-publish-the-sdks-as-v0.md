# ADR-0192: Go・TypeScript・PythonのSDKをv0.xとして公開する

**Date**: 2027-01-01
**Status**: accepted
**Deciders**: lon9

## Context

[ADR-0152](./0152-sdk-languages-typescript-and-python-first-aligned-with-function-runtimes.md) Decision 8は、
SDKのレジストリ公開を別に決めるとしていた。リポジトリはPublicになり、Apache-2.0のLICENSEも各SDKにある。
公開前の状態では、どのSDKも利用者がインストールして使えなかった。

- Goは、`proto/paas`をダミーのバージョンと`replace`で参照していた。`replace`は利用する側では効かないため、`go get`が失敗した。
- TypeScriptはビルドが無く`.ts`のままだった。
- Pythonは、wheelに生成コードが入らなかった。PyPIの`minerva-sdk`は別の組織が使っている。

## Decision

1. 3言語ともv0.xとして公開し、互換性を保証しない。「破壊的変更を許す」という現在の方針は変えない。
2. Goは、`proto/paas`と`sdk/go`の同じコミットに、`proto/paas/vX.Y.Z`・`sdk/go/vX.Y.Z`のタグを打つ。タグの前に`scripts/check-sdk-go-consumer.sh`で確認する。
3. npmとPyPIの配布名は`minerva-paas-sdk`、Pythonのimport名は`minerva_paas`とする。
4. TypeScriptは、`tsc`でビルドしたJavaScriptと型定義を配る。生成コードは`minerva-paas-sdk/gen/...`で公開する。
5. Pythonの生成コードは`minerva_paas.gen`の下に置く。protocはprotoのパッケージ名からimportを作るため、`sdk/python/scripts`のラッパーで、import行とprotobufに渡すモジュール名だけを書き換える。
6. 公開は手動で行う。手順は[CONTRIBUTING.md](../CONTRIBUTING.md)の"Releasing the SDKs"。

## Alternatives Considered

### Alternative 1: Pythonの生成コードをトップレベルの`paas`のまま配る
- **Pros**: 生成後の書き換えが要らない。
- **Cons**: 一般的な名前で、他のパッケージと衝突しうる。公開後に変えると利用者のコードが壊れる。
- **Why not**: 公開前の今が、変えるコストが一番低い。

### Alternative 2: `proto/paas`を`sdk/go`のモジュールに取り込む
- **Pros**: タグが1つで済む。
- **Cons**: 生成コードの配置とすべてのimportを変える必要がある。
- **Why not**: サーバー側も`proto/paas`を使うため、分けたままのほうが変更が小さい。

## Consequences

### Positive
- 利用者が、各言語の標準の方法でSDKをインストールできる。

### Negative
- リリースのたびに、3つの`go.mod`と2つのパッケージのバージョンを上げる。
- 公開したバージョンは取り消して作り直せない。

### Risks
- **バージョンの上げ忘れ（Go）**: リポジトリ内のビルドとテストは通るが、利用者は古い`proto/paas`を取得する。確認スクリプトで検出する。
- **生成コードの書き換え漏れ（Python）**: `tests/test_importconstraint.py`が、トップレベルの`paas`のimportを検出する。
