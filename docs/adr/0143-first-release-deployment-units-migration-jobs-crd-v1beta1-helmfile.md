# ADR-0143: 初回リリースの構成は、マイグレーション専用Job・CRD `v1beta1`・helmfileに決める

**Date**: 2026-11-21
**Status**: accepted
**Deciders**: lon9

> DES-14（CF-40）。`docs/guides/production-deployment-units.md` 2章の判断1・2・4をユーザーが決めた。判断3・5は文書の推奨に従う。

## Context

マイグレーションの実行方式は3種類が混在し、約55のchartの適用順と版を束ねる仕組みが無く、CRDは `v1alpha1` のまま。初回リリース後は、これらを後から変えるコストが大きくなる。

## Decision

1. **マイグレーションはchart内の専用Job（Helm hook）に統一する。** 起動時実行の方式は廃止する。複数replicaの競合、DDL権限の分離（アプリは通常権限、Jobだけがmigrate用接続）、失敗の可視化のため。
2. **chartの順序と版は helmfile で束ねる。** `releases.tsv` の依存順を `needs` で宣言し、版は `helmfile.yaml` の1か所で固定する。GitOps（Argo CD / Flux）は初回では採らない。
3. **CRDは `v1beta1` へ上げてから初回リリースする。** 変換webhookは初回では持たない（以後の破壊的変更は新しい版を足して変換を書く）。
4. `buf breaking` は初回リリースのタグのコミットで `continue-on-error` を外し、基準を直前のリリースタグにする。
5. 初回リリース以降、マイグレーションは既存ファイルを書き換えず、必ず新しい番号を足す。CIで既存ファイルの変更を検出する。

## 未実装（2026-12-19時点）

決定の1（マイグレーションJob）、2（helmfile）、3（CRD `v1beta1`、変換webhookなし）、5（`check-migrations-append-only.sh`によるCI検査）は実装済み。残りは初回リリースの作業に結び付いている。

- [ ] 決定4: 初回リリースのタグのコミットで`buf breaking`（`.github/workflows/ci.yml`）の`continue-on-error`を外す
- [ ] 決定4: `buf breaking`の基準を`origin/main`から直前のリリースタグにする

## Alternatives Considered

### Alternative 1: 起動時実行に統一
- **Pros**: 構成が単純。
- **Cons**: 複数replicaで競合し、アプリにDDL権限が要る。
- **Why not**: 権限分離と失敗の可視化で劣る。

### Alternative 2: GitOps（App-of-Apps）
- **Pros**: 継続的な差分適用とドリフト検知。
- **Cons**: 運用基盤が増える。小規模運用に見合わない。
- **Why not**: 初回リリースの規模では過剰。必要になれば `helmfile` の定義を移せる。

### Alternative 3: CRDを `v1alpha1` のまま
- **Pros**: 変更コストが無い。
- **Cons**: 利用者向けの安定性を約束できない。
- **Why not**: 初回リリース後に上げるほうが高くつく。

## Consequences

### Positive
- 初回構築が `helmfile` の1コマンドになり、順序と版が文書でなくコードになる。
- マイグレーションの権限と失敗の扱いが全サービスで同じになる。

### Negative
- 既存の起動時実行のサービスをJobへ移す作業と、CRDの版上げ（Go型・chart・マニフェスト・docsの全呼び出し）が残る。実施は `04-todo.md` のIMP-72〜74として採番した。
