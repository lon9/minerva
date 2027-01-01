# ADR-0040: トレースバックエンドにJaeger（Badgerストレージ）を採用する

**Date**: 2026-09-15
**Status**: accepted
**Deciders**: lon9

## Context

[observability-design.md](../design/observability-design.md) 14章で、OTel Collector（[ADR-0039](0039-otel-collector-central-deployment-not-daemonset.md)）の後段に置くトレースバックエンドを未確定のまま残していた。メトリクスは architecture doc 7章の時点で既にPrometheusを採用する方針が決まっている（design doc 1章）ため、ここで決めるのはトレース専用のバックエンドに限られる。

決定にあたっての制約は3つ:

1. [project_minerva_tech_selection_criteria]（プロジェクトの技術選定基準）: 使用リソース最小化を前提にコスパを最大化する
2. [ADR-0016](0016-oss-public-cloud-positioning-web-console.md): minerva自体がOSS配布・セルフホスト型の「パブリッククラウド構築基盤」という位置付けであり、同梱・推奨するデフォルト構成のライセンスは自己ホストするユーザー側の採用判断に直接影響する
3. マネージドサービス（Grafana Cloud等）は使わない方針（自前ホストのみを比較対象とする）

RUNBOOK.mdの通り本番デプロイは未着手で、現時点のトレース量は小さい。この規模感で3つの自前OSSバックエンドを比較した。

## Decision

トレースバックエンドに **Jaeger**（ストレージはBadger、単一プロセス構成）を採用する。Collectorから見るとJaegerはOTLPエクスポータの送信先の1つに過ぎず、design doc 10章の通りCollectorという抽象化層があるため、将来バックエンドを差し替える場合もCollector設定の変更のみで各サービスの再デプロイは不要（ADR-0039のConsequencesが引き続き成立する）。

## Alternatives Considered

### Alternative 1: Grafana Tempo
- **Pros**: オブジェクトストレージ（S3互換）バックエンドのためトレース量が増えてもストレージコストが線形に抑えられる。distributor/ingester/compactor/querierを水平スケールできる。TraceQLやexemplars経由でPrometheusメトリクスとのトレース⇄メトリクス相互ジャンプが強い
- **Cons**: 2021年の再ライセンスによりAGPLv3。自ホストして自分たちで使う分にはAGPLの義務（改変してネットワーク越しに提供する場合のソース開示義務）は発生しないが、ADR-0016の「他者が自己ホストする基盤としてこのリポジトリを配布する」という位置付け上、デプロイ推奨構成にAGPL成分を含めると、自己ホストするユーザー側の法務レビューで忌避されるリスクがある（AGPL自体を社内ポリシーで一律排除する組織は珍しくない）。また最小構成でも distributor/ingester/compactor という複数コンポーネントが必要で、Jaeger all-in-oneより運用コンポーネント数が多い
- **Why not**: 現在のトレース量ではTempoの水平スケール性を活かす場面がなく、ライセンス起因の配布上のリスクだけが残る。トレース量が実際にJaegerの単一プロセス限界に達した時点で再評価する対象として、この時点では見送る

### Alternative 2: SigNoz
- **Pros**: ライセンスはコア部分がMIT（`ee/`配下のみ別ライセンス）で、Tempoより明確にADR-0016と相性が良い。ClickHouseベースでトレース・メトリクス・ログを1つのUIに統合できる
- **Cons**: ストレージにClickHouseクラスタが要り、単一ノードでも安定運用にはJaeger all-in-one（Badger）より高いベースラインのメモリ要求がある。さらにquery-service・frontend・alertmanager等、SigNoz自体が複数コンポーネント構成であり、Jaeger all-in-oneと比べて総コンテナ数・リソース使用量が増える。加えてmetricsは既にPrometheus採用済み（design doc 1章）のため、SigNozの「3シグナル統合」という最大の強みを活かせず、統合の恩恵とリソース増のトレードオフが見合わない
- **Why not**: ライセンス面ではJaeger（Apache 2.0）と同格だが、リソース効率で劣り、かつ統合UIの強みは今回のスコープ（メトリクスは別バックエンド）では発揮できない

## Consequences

### Positive
- Apache 2.0（CNCF Graduated）でADR-0016のOSS配布方針と完全に整合する
- Jaeger all-in-one + Badgerは単一バイナリ・単一プロセスで、Phase 7（design doc 12章）のローカルdev用docker-compose `observability` profileで既に採用予定の構成と本番も同一にでき、dev/prod間の構成差分が最小になる
- Jaeger v2はOTel Collectorのコアパイプラインをベースにしており、OTLPを標準で受け付ける（追加のプロトコル変換層が不要）
- 運用コンポーネント数が3案の中で最小（Jaeger本体のみ、外部DBクラスタ不要）

### Negative
- BadgerストレージはJaegerの単一インスタンスに閉じ、水平スケールできない（デフォルトの保持期間も72時間と短め）
- トレース量が増えた場合、Elasticsearch/OpenSearch/CassandraへのストレージバックエンドスイッチかTempoへの移行が別途必要になる

### Risks
- **再評価のトリガー**: (a) 単一Badgerインスタンスのディスク/メモリが逼迫する、(b) 72時間を超える保持期間が運用上必要になる、(c) 複数レプリカでの高可用性が求められる、のいずれかに該当したらTempo（Alternative 1）への移行を再検討する。Collectorが抽象化層になっているため、この移行はCollectorのexporter設定変更のみで各サービス側の変更は不要（ADR-0039 Consequences）
