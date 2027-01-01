# ADR-0041: 統一可視化レイヤーは導入せず、Jaeger UI/Prometheus標準UIをそのまま使う

**Date**: 2026-09-15
**Status**: accepted
**Deciders**: lon9

## Context

[ADR-0040](0040-jaeger-as-self-hosted-trace-backend.md)でトレースバックエンドにJaeger、[observability-design.md](../design/observability-design.md) 1章でメトリクスバックエンドにPrometheus（architecture doc 7章で既定）をそれぞれ確定した。トレースとメトリクスを横断して見る「可視化層」をどうするかは、この2つの決定からは独立した論点として残っていた。

業界標準の選択肢はGrafanaだが、ADR-0040の調査で確認した通り**Grafana自体も2021年にAGPLv3へ再ライセンス済み**である。つまりADR-0040でGrafana Tempoを見送った理由（[ADR-0016](0016-oss-public-cloud-positioning-web-console.md)のOSS配布方針とAGPLの緊張関係）が、可視化層を選ぶ際にもそのまま当てはまる。

## Decision

統一ダッシュボードは導入せず、各バックエンドが標準で提供するUIをそのまま使う: トレースはJaeger UI（Jaeger本体に同梱、Apache 2.0）、メトリクスはPrometheusのexpression browser（Prometheus本体に同梱、Apache 2.0）。追加コンポーネントを増やさない。

## Alternatives Considered

### Alternative 1: Grafana
- **Pros**: トレース⇄メトリクスの相関ダッシュボードが組める。エコシステム最大手でドキュメント・実績が豊富
- **Cons**: AGPLv3（ADR-0040 Alternative 1と同じ懸念がそのまま当てはまる）。追加コンポーネントとしてデプロイ・運用コストが乗る
- **Why not**: 本番デプロイ未着手（RUNBOOK.md）の現段階では、複数サービスを横断した相関ダッシュボードを常設する必要性がまだ薄い。必要性がAGPL受容のコストを上回った時点で再検討する

### Alternative 2: Perses（CNCF Sandbox、Apache 2.0）
- **Pros**: ライセンスはApache 2.0でADR-0016と矛盾しない。Grafanaダッシュボード形式とある程度互換
- **Cons**: CNCF Sandboxのプロジェクトでエコシステム・実績がGrafanaに比べ薄く、Grafana Explore相当のアドホッククエリUIがまだ弱い
- **Why not**: 現時点で「Apache 2.0だから」という理由だけで未成熟なツールを追加導入するのはコンポーネント数を増やすだけで、使用リソース最小化の方針（[project_minerva_tech_selection_criteria]）にも反する。可視化層自体が今は不要という結論のため、ライセンス面で優位でも採用しない

## Consequences

### Positive
- 追加コンポーネントがゼロ（AGPL成分の混入も回避）で、ADR-0016のOSS配布方針と完全に整合する
- Jaeger UI・PrometheusのUIはいずれもバックエンド本体に同梱されており、デプロイ・運用コストの増分がない

### Negative
- トレースとメトリクスを1画面で相関させる操作性はない（Jaeger UIとPrometheus UIを別々に開いて見比べる必要がある）
- アラートの可視化・管理UIがない（PrometheusのAlertmanagerは設定ベースで別途構築可能だが、UI上の一元管理は対象外）

### Risks
- **再評価のトリガー**: 複数サービスを横断した相関ダッシュボードや常設のアラート管理UIが運用上必要になった時点で、Grafana（AGPL受容前提）またはPerses（成熟度次第）を再検討する
