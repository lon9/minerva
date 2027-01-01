# ADR-0079: ワークロードのログ・メトリクスは独立したWorkload Observability Serviceが提供し、ログはVictoriaLogsで7日保持、メトリクスは固定クエリのみとする

**Date**: 2026-09-29
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[application-execution-design.md](../design/application-execution-design.md)が扱う観測性は、Buildログ（Storage Serviceへ退避）とコントロールプレーンのOTel計装だけで、デプロイ済みテナントのワークロード自身のログとメトリクスをユーザーが見る経路がなかった。ログ集約基盤は[observability-design.md](../design/observability-design.md)でも「別途」のまま未決である。

一方、メトリクスのバックエンドはPrometheusで確定しており、Traefikのメトリクスも[ADR-0071](0071-flagger-for-release-rollout-with-traefik-ingressroute.md)でPrometheus形式で公開してFlaggerの分析に使う。ADR-0071は分析で任意のPromQLをテナントに書かせない方針も決めている。

将来はFaaS（Function CRD、[ADR-0064](0064-faas-as-separate-function-crd-caas-first.md)）も提供する予定で、ログ・メトリクスの参照は「Application」か「Function」かではなく「Environment内のワークロード」に対するものになる。参照口をApplication Serviceに置くと、Function側にも同じものを作ることになり、テナント分離の強制点が2箇所に増える。

制約は次の通り。

- 省リソース優先（使用リソース最小化を前提にコスパ最大化）
- テナント間の分離。あるProjectが他Projectのログ・メトリクスを読める経路があってはならない
- 落ちたPod（CrashLoop・再デプロイ後）のログは障害調査で最も必要になるが、K8sのログは直前のコンテナ1世代分しか残らない

## Decision

### 1. 独立したWorkload Observability Serviceを新設する

`services/workloadobs`（`workloadobs-admin`、詳細は[workload-observability-design.md](../design/workload-observability-design.md)）を新設し、ログとメトリクスの参照を一手に担う。Storage Service・Container Registryと同様に、特定のワークロード種別（Application/Function）に結合しない独立サービスとする（[ADR-0072](0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)・[ADR-0073](0073-container-registry-as-independent-project-scoped-service-with-token-auth.md)と同じ考え方）。独自Postgresは持たない。

- `GetWorkloadLogs`（ストリーミング）と`GetWorkloadMetrics`を提供する。対象は`environment_id`・`workload_kind`（`application`、将来`function`）・`workload_id`で指定する
- テナントのワークロードを表すリソースのラベル規約（`paas.dev/workload-kind`、`paas.dev/workload-id`）を、Orchestratorが生成するリソースに付与する。本サービスはこのラベルだけで対象を特定し、Application/FunctionのCRD型には依存しない
- 分離の強制点は本サービスの1箇所に集約する。テナントNamespaceと上記ラベルの絞り込みを、サーバー側で必ずクエリへ強制付与する
- `environment_id`からNamespaceを導出するため、リクエストの`project_id`と`environment_id`の所属を、Project Serviceの`EnvironmentService.GetEnvironment`で必ず確認してからクエリを発行する（確認しないと、自Projectの権限で他ProjectのEnvironmentを読めてしまう）。本サービスのプリンシパルには、Applicationと同じ自己申告RoleBindingパターン（[ADR-0055](0055-notification-fanout-role-binding-instead-of-platform-admin-bypass.md)）で`project.environment.reader`を付与する

### 2. ランタイムログはVictoriaLogs（単一バイナリ）に集約し、既定7日保持する

- テナントNamespace（`env-*`）のコンテナ標準出力を、DaemonSetの収集エージェントがVictoriaLogsへ送る。収集エージェントの選定（Fluent Bit / OTel Collector filelog）は実装時に、追加リソースとNamespace・Pod・ワークロードラベルの付与を基準に決める
- 保持期間は既定7日（`-retentionPeriod=7d`）。Projectごとの変更はv1では設けない
- VictoriaLogsはテナントには公開しない。参照は`GetWorkloadLogs`（時刻範囲・行数上限・`pod`/`container`/文字列の絞り込みのみ）だけを経路とし、クライアント入力からLogsQLは受け取らない

### 3. メトリクスは固定クエリのみ、テナント独自の`/metrics`はv1で見送る

- `GetWorkloadMetrics`は、`workload_kind`ごとにサーバー側へ固定したPromQLテンプレートへ`namespace`/`workload_id`を埋め込んで実行する。PromQLの素通しはしない（ADR-0071と同じ方針）
- `application`の系列は、Traefik由来のRED（リクエスト率・エラー率・レイテンシ分位）、CPU/メモリ使用量、レディなレプリカ数
- `function`の系列（呼び出し回数・コールドスタート等）は、FaaS設計時に追加する。テンプレートの追加のみで済み、参照口は変わらない
- テナントの`/metrics`スクレイプ、カスタムメトリクス、アラートルールはスコープ外（YAGNI）

### 4. 認可・有効化

- 権限キーは`workload.logs.read`・`workload.metrics.read`とする。`application.*`には紐づけない。ログは機微になりうるため、閲覧者を別に絞れるようにする
- 有効化は`OPT_IN`（[ADR-0076](0076-service-enablement-policy-core-always-on-workload-opt-in.md)）。`depends_on`（[ADR-0075](0075-service-lifecycle-declaration-in-service-operator-contract.md)）は、Applicationを必須とはせず、実装時に決める（ワークロードが存在しなければ空の結果を返すだけで動作する）
- `OnProjectDeleted`で行う後始末は、当該Projectのログの削除。7日で自然消滅するため、v1は何もしない形も許容する（実装時に決める）

### 5. マルチクラスタ（2026-10-06追記、[ADR-0099](0099-multi-cluster-observability-data-stays-in-workload-clusters.md)）

VictoriaLogsとPrometheusは各ワークロードクラスタに置き、`workloadobs-admin`はProjectの`cluster_id`で引いたクラスタのapiserverのservice proxy経由で参照する。分離の強制点が`workloadobs-admin`の1箇所である点は変わらない。

## Alternatives Considered

### Alternative 1: Application Serviceに`GetApplicationLogs`/`GetApplicationMetrics`を置く
- **Pros**: サービスが増えない
- **Cons**: FaaS導入時にFunction側にも同じ参照口を作ることになり、分離の強制点が2箇所に増える
- **Why not**: FaaSの予定があり、ワークロード種別に依存しない独立サービスの方が単純

### Alternative 2: ログだけ独立、メトリクスはApplication Serviceに残す
- **Pros**: 分割が小さい
- **Cons**: FaaS導入時にメトリクスの参照口を作り直す
- **Why not**: 最初から一緒に独立させた方が、FaaS導入時の変更がテンプレート追加だけで済む

### Alternative 3: K8s APIのライブ取得のみ
- **Pros**: 追加インフラなし
- **Cons**: CrashLoopや再デプロイ後の過去ログが失われ、障害調査に使えない
- **Why not**: 「落ちたPodのログ」が最も必要な場面で見られないため

### Alternative 4: Loki（monolithic、SeaweedFS S3保存）
- **Pros**: 標準的でGrafana系との相性が良い
- **Cons**: コンポーネントが多く、省リソース方針には重い
- **Why not**: VictoriaLogsが同じ要件を単一バイナリで満たす

### Alternative 5: PromQL/LogsQL・テナント`/metrics`のスクレイプを開放する
- **Pros**: 柔軟で、アプリ独自の指標を見られる
- **Cons**: 分離の強制が困難で、高コストなクエリやカーディナリティ爆発を招く
- **Why not**: ADR-0071の「任意のPromQLは書けない」方針に反し、v1には過剰

## Consequences

### Positive
- 落ちたPodのログを7日間さかのぼれる
- 分離の強制点が1サービス1箇所に集約され、FaaS導入時も参照口が変わらない
- Prometheus/Traefikのメトリクス基盤（ADR-0071）を流用でき、新しいメトリクス基盤が要らない

### Negative
- サービスが1つ増え、VictoriaLogsとログ収集DaemonSetという運用対象も増える
- テナントは固定の指標しか見られず、独自の指標を出せない
- 保持は7日固定で、監査目的の長期保存には使えない（監査ログは別経路、[ADR-0044](0044-audit-log-storage-strategy.md)）

### Risks
- ログ量の暴走（ログを大量出力するワークロード）でVictoriaLogsのディスクが逼迫する。ログ収集側でのレート制限・行長上限と、ディスク使用量アラートを実装時に決める
- Prometheusの本番展開は未完了（[observability-implementation-todo.md](../todo/observability-implementation-todo.md) Phase 8）で、メトリクス提供はこれに依存する
- ワークロードのラベル規約（`paas.dev/workload-kind`/`workload-id`）を、Orchestratorと将来のFunction reconcilerの両方が守る必要がある。付与漏れは参照できないだけで、他テナントの漏洩にはならない（namespace絞り込みは別に強制される）
- VictoriaLogsのバージョン固有の仕様（クエリAPI・保持設定・マルチテナント）は実装前に公式ドキュメントで確認する
- ログにシークレットが混入しうる。マスキングはv1では行わず、利用者責任とする旨をドキュメントに記す

## Addendum (2026-10-03): Traefikのメトリクスのラベル規則（スパイク項目7で確定）

アプリ全体の`REQUEST_RATE`/`ERROR_RATE`/`LATENCY`は、`traefik_service_requests_total`・`traefik_service_request_duration_seconds_*`の`service=~"<namespace>-<application-id>-(primary-<port>|canary-<port>|<20桁hex>)@kubernetescrd"`を合算して取る（RollingUpdateは`<20桁hex>`、Canaryはprimary/canary。**2026-10-06修正**: 当初は`traefik_router_*`の`<namespace>-<application-id>@kubernetescrd`としていたが、`addRoutersLabels`がどのデプロイにも無く、そのラベルはCanaryの`TraefikService`にしか付かないため、実機e2eで空になった）。`<namespace>`と`<application-id>`はサーバー側で埋め込み、ラベルからの逆算はしない。`router`ラベルはruleのhashを含むため照合に使わない。Flaggerの組み込みクエリは`traefik_service_*`の`<ns>-<target>-canary-...`で動くため、追加のMetricTemplateは要らない。詳細は[スパイク計画](../spikes/application-execution-spike-plan.md)の項目7と、[workload-observability-design.md](../design/workload-observability-design.md)のPromQLの章。

## Addendum (2026-10-03): 参照系RPCは監査ログに記録しない

ログ・メトリクスの閲覧は`pkg/auditlog`に記録しない（読み取りのみで、自動更新により監査ログが膨らむため。認可の拒否は`denied`として集約される）。ログ閲覧の監査需要が出た場合は、`GetWorkloadLogs`のみを対象にProject単位で1リクエスト1件として追加する。詳細は[workload-observability-design.md](../design/workload-observability-design.md) 6章。
