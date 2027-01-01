# ADR-0185: リリースの版をリポジトリ全体で1つにし、最初のタグを v0.1.0 にする

**Date**: 2026-12-25
**Status**: accepted
**Deciders**: lon9, Claude

## Context

最初のリリースの前に、gitのタグ、CLI、イメージ、chartの版の付け方を決める必要がある。chartは65個すべてが `0.1.0` で、開発スタックのイメージのタグも `0.1.0` である。

## Decision

1. **版はリポジトリ全体で1つにする。** gitのタグ、CLI、自前のイメージ、全chartの `version`、自前のサービスの `appVersion` を、同じ版にする。上流の版を書いているchartの `appVersion` は、上流のままにする。
2. **最初のタグは `v0.1.0` にする。**
3. **イメージのタグは、gitのタグと同じで `v` を付ける**（`v0.1.0`）。本番ではdigestも付ける。chartの版には `v` を付けない。

対象ごとの作業は [production-deployment-units.md](../guides/production-deployment-units.md) の2.1にある。chartの版が揃っていることは `deploy/helm/chart_version_test.go` が固定する。

## Alternatives Considered

### Alternative 1: サービスごとに版を付ける
- **Pros**: 変えたサービスだけ版が上がる。
- **Cons**: 試していない版の組み合わせができる。
- **Why not**: 全chartは同じリビジョンから入り、組み合わせはhelmfileが決める。版を分ける利点が無い。

### Alternative 2: 最初のタグを v1.0.0 にする
- **Pros**: 安定していることが伝わる。
- **Cons**: 複数クラスタは試験的で、収容数は測っておらず、CRDも `v1beta1` である。
- **Why not**: 実態より強い約束になる。

## Consequences

- 変えていないchartの版も、リリースのたびに上がる。
- `v0` でも、リリース後に変えられない形（production-deployment-units.mdの4章）は壊さない。`buf breaking` とテストで守る。
- リリースのイメージ（`v0.1.0`）と、開発スタックのイメージ（`0.1.0`）を、名前で区別できる。
- SDKのnpmとPyPIへの公開は、ここでは決めない。
