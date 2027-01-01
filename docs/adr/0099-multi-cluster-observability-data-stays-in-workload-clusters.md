# ADR-0099: マルチクラスタの観測データはワークロードクラスタ内に置き、Platformはapiserverのservice proxy経由で参照する

**Date**: 2026-10-06
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0097](./0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)で、実行基盤はワークロードクラスタを複数持つことにした。観測性に関わる設計は、次のとおりどれも「クラスタ内部に1つ」の前提だった。

- [ADR-0079](./0079-workload-observability-service-victorialogs-and-fixed-metrics.md)のテナントのログ（VictoriaLogs）とメトリクス（Prometheus）は、クラスタ内部に置き、参照経路を`workloadobs-admin`だけにする。`workloadobs-admin`は未実装（設計のみ）
- [ADR-0071](./0071-flagger-for-release-rollout-with-traefik-ingressroute.md)のFlagger MetricTemplateは、Prometheusのアドレスをデプロイ時に置換する（`__PROMETHEUS_ADDRESS__`）
- [observability-design.md](../design/observability-design.md)の全サービスのテレメトリは、`OTEL_EXPORTER_OTLP_ENDPOINT`のCollectorへ送る。orchestrator・build-controllerをワークロードクラスタに置くと、Platformに送り先が無い（`workload` entryPointはStorageとNotification ingestの2面だけ）

規模は1クラスタあたり約50,000 Applicationを目標にしている。Prometheusのシリーズ数は、Traefikのサービス別メトリクス（サービス・ステータスコード・メソッド・バケットごと）とcAdvisorのコンテナ別メトリクスで大きくなる。

## Decision

観測データは、生成されたワークロードクラスタの中に置く。Platformへ集約しない。障害をクラスタ内に閉じ、クラスタをまたぐ転送の帯域とストレージを持たないという、ADR-0097と同じ理由による。

| 対象 | 置き場所 | 参照経路 |
|---|---|---|
| テナントワークロードのログ | 各ワークロードクラスタのVictoriaLogs（DaemonSetの収集エージェントが送る。既定7日保持） | `workloadobs-admin`がクラスタごとに引く |
| テナントワークロードのメトリクス | 各クラスタのPrometheus（Traefik・cAdvisor・Podの状態を収集） | 同上。Flaggerも自クラスタのPrometheusを使う |
| controller自身（orchestrator・build-controller）のメトリクス・トレース | 各クラスタのPrometheus・Collector | 運用者がクラスタごとに見る（Grafanaに複数のデータソース） |

### 1. Platformからの参照は、apiserverのservice proxyで行う

`workloadobs-admin`は、各クラスタのapiserverの`/api/v1/namespaces/<ns>/services/<name>:<port>/proxy/...`経由で、そのクラスタのVictoriaLogsとPrometheusへクエリを発行する。クラスタへの公開エンドポイントや、新しい認証・ポートは作らない。

- クラスタへの接続には、admin系が既に使っているクラスタごとのkubeconfig（`PLATFORM_KUBE_CLUSTERS`、ServiceAccountの`tokenFile`）を再利用する。クラスタの引き方（Projectの`cluster_id`→クラスタ）も既存の`ClusterInterceptor`・`EnvironmentClusterLookup`を使う
- RBACは、VictoriaLogsとPrometheusの2つのServiceに対する`services/proxy`の`get`だけを、`resourceNames`で絞って許可する。それ以外のServiceやPodへは到達できない
- VictoriaLogsとPrometheusは認証を持たない。到達できる経路がこのproxyだけになるので、ADR-0079の「テナントから到達不能」と整合する。テナントのNamespaceからは、NetworkPolicyで引き続き遮断する
- 分離の強制点は、ADR-0079のとおり`workloadobs-admin`の1箇所のままとする。テナントのNamespaceと`paas.dev/workload-*`ラベルを、固定クエリへ強制付与する。proxyはクラスタへの到達手段にすぎず、認可の境界ではない
- `pkg/kubeclient.Registry`は現在`client.Client`だけを返す。proxyにはrest設定（`rest.Config`）が要るため、`Registry`が同じクラスタの`rest.Config`も返せるようにする
- ログの`follow`（ストリーミング）もproxyを通る。apiserverへの負荷を抑えるため、`follow`の最大継続時間とProjectあたりの同時数の上限を、設計書の「仮の値」より厳しめに決める。メトリクスは`start`〜`end`の最大幅と`step`の下限で、高コストなクエリを防ぐ

### 2. Flaggerは自クラスタのPrometheusを指す

各ワークロードクラスタのFlaggerが、自クラスタのPrometheus（クラスタ内のService）を`__PROMETHEUS_ADDRESS__`として使う。MetricTemplateはクラスタごとにデプロイされるので、置換値がクラスタごとに変わるだけで、MetricTemplate自体の変更は要らない。Platformと兼用の単一クラスタ構成では、コントロールプレーンのPrometheusと同じものを使ってよい。

### 3. controller自身のテレメトリはクラスタ内に留める

orchestrator・build-controllerの`OTEL_EXPORTER_OTLP_ENDPOINT`は、そのクラスタ内のCollectorを指す。メトリクスは、クラスタ内のPrometheusが`/metrics`を収集する（既存のpull型）。トレースは、クラスタ内のCollector・Jaegerを使う（Jaegerを置かない小さな構成では、トレースは送らない設定でよい。`OTEL_EXPORTER_OTLP_ENDPOINT`が未設定ならexporterを付けない既存の挙動のまま）。`workload` entryPointへOTLPを載せることはしない。

運用者は、クラスタごとのPrometheusとJaegerを、Grafanaの複数のデータソースとして見る。ADR-0097で決めた、etcd使用率70%のアラートも、クラスタごとのPrometheusとAlertmanagerで出す。

### 4. Prometheusのカーディナリティは、収集対象を最初から絞って抑える

1クラスタ50,000 Applicationのとき、収集を絞らないとシリーズ数が数百万になり、Prometheusのメモリが10GBを超えうる（概算。実測で見直す）。relabelingで、必要な系列だけを残す。

- Traefik: `workloadobs`の固定テンプレート（リクエスト率・5xx率・レイテンシ分位。`traefik_router_*`は使わない）とFlaggerの分析（`error-rate`・`latency-p99`）が使う`traefik_service_requests_total`・`traefik_service_request_duration_seconds_*`だけ。不要なラベルは落とす
- cAdvisor: CPU使用量とメモリのworking setだけ
- kube-state-metrics等: レディなレプリカ数に必要な系列だけ

テナントの`/metrics`スクレイプは、ADR-0079のとおりスコープ外のまま。

## Alternatives Considered

### Alternative 1: 観測データをPlatformに集約する（remote-write・ログ転送）
- **Pros**: 参照口が1つで、Platformの`workloadobs-admin`が単純になる。運用者の画面も1つになる
- **Cons**: 全クラスタ分のログ（50,000 Application×クラスタ数）とメトリクスをPlatformが受け、帯域とストレージが集中する。Prometheusのカーディナリティも全クラスタ分が1か所に集まる
- **Why not**: 省リソース方針と、障害をクラスタ内に閉じるというADR-0097の方針に反する

### Alternative 2: 各クラスタに認証つきの公開エンドポイントを作り、Platformがそれを呼ぶ
- **Pros**: apiserverのproxyに依存せず、負荷が分離される
- **Cons**: 公開面と認証の設計・運用が増える（ADR-0097の「ワークロードクラスタ向け公開エントリポイント」とは逆向きの、Platform→クラスタの経路）
- **Why not**: 既存のクラスタごとの資格情報（kubeconfigの`tokenFile`）で足りる

### Alternative 3: controllerのテレメトリもPlatformのCollectorへ送る（`workload` entryPointにOTLPを載せる）
- **Pros**: 運用者の画面が1つになる
- **Cons**: 公開面が増え、OTLPの認証・レート制限の設計が要る。全クラスタ分のトレースが集まる
- **Why not**: クラスタ内に留めても運用に支障が小さい。必要になったときに追加できる

## Consequences

### Positive
- 新しい公開面・認証・クラスタ間の観測データ転送が増えない
- 障害・容量・保持の影響範囲がクラスタ単位に閉じる
- `workloadobs-admin`の分離の強制点が1箇所のまま保てる

### Negative
- 運用者が、クラスタごとのPrometheus・Jaegerを見る必要がある（Grafanaの複数データソース）
- ログの`follow`がapiserverのproxyを通るので、apiserverの負荷とストリームの上限に制約される
- クラスタごとにVictoriaLogs・Prometheus・Collectorを運用する

### Risks
- 50,000 Application時のPrometheusのシリーズ数・メモリは概算にすぎない。20,000件程度までの負荷計測（ADR-0097）で、シリーズ数とメモリを併せて測り、relabelingの範囲を確定する
- apiserverのservice proxyは、`follow`が長いとapiserverのリソースを占有する。上限値は実装時に負荷を確認して決め、足りなければ、クラスタ内に小さな中継（Alternative 2）を置く案に切り替える
- 運用者がクラスタごとに見る前提は、クラスタ数が増えると手間が増える。そのとき、クラスタの数だけのデータソースをGrafanaのプロビジョニングで自動生成する

## 追記（2026-11-20）: Control Planeのログ

本ADRはテナントのログ・メトリクスの置き場所を決めたもので、Control Plane自身のログは対象外だった。Control Planeのログは、Control Planeクラスタに置く専用のVictoriaLogs（テナント用とは別インスタンス）へ集める。テナントのログ照会の経路（`workloadobs-admin`のservice proxy）から到達できず、保持期間と容量も独立する。収集は同じ`log-collector` chartを別のリリース名で入れ、`env-*`を除いた全namespaceを対象にする（OPS-04）。
