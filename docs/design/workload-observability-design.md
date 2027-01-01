# Workload Observability Service 設計（`workloadobs-admin`）

テナントが動かすワークロード（現状はApplication、将来Function）の**ランタイムログとメトリクスをユーザーに見せる**サービスの詳細設計をまとめる。[observability-design.md](./observability-design.md)はコントロールプレーン自身の観測性（gRPCインターセプタ・OTel・Jaeger・Prometheus）を扱い、本ドキュメントはテナントのワークロードを対象とする点で別物である。

実装状況（2026-10-06）: `workloadobs-admin`本体（`services/workloadobs`・`cmd/workloadobs-admin`、ログ・メトリクス参照、認可、環境所属確認、ServiceOperator、Traefik・RBAC）は実装済み。未実装はログ基盤（VictoriaLogs・収集エージェント、`deploy/`）、Prometheusの本番展開、e2e、CLI/SDK/MCP/Web Console。詳細は[実装TODO](../todo/workload-observability-implementation-todo.md)。2026-09-29、[ADR-0079](../adr/0079-workload-observability-service-victorialogs-and-fixed-metrics.md)で方針を決定した（ステータスはproposed）。実装可能な単位への分解は[workload-observability-implementation-todo.md](../todo/workload-observability-implementation-todo.md)を参照する。

Storage Service・Container Registryと同様、特定のワークロード種別に結合しない**独立サービス**とする。将来FaaS（[ADR-0064](../adr/0064-faas-as-separate-function-crd-caas-first.md)）が入っても、参照口を作り直さずにクエリテンプレートの追加だけで対応できる。

## 1. スコープ方針

| 対象 | 扱い |
|---|---|
| ワークロードのログ参照（ライブ・履歴） | 本設計の対象。VictoriaLogsへ集約し、`GetWorkloadLogs`で参照する |
| ワークロードのメトリクス参照 | 本設計の対象。固定PromQLテンプレートのみ。`GetWorkloadMetrics` |
| ログ収集（DaemonSet）・VictoriaLogsの運用 | 本設計の対象（`deploy/`配下）。ADR-0079 |
| Buildログ | **対象外**。Storage Serviceの内部システムバケットへ退避する既存設計のまま（[application-execution-design.md](./application-execution-design.md) 3.3節） |
| コントロールプレーン各サービスのログ・メトリクス・トレース | **対象外**。[observability-design.md](./observability-design.md)の範囲 |
| テナント独自の`/metrics`スクレイプ・カスタムメトリクス・アラートルール | **スコープ外**（YAGNI、ADR-0079） |
| テナントアプリの分散トレース | **スコープ外**。必要になった時点で別途設計する |
| ログのエクスポート・ログ由来メトリクス・ログ中のシークレットのマスキング | **スコープ外**。マスキングは行わず利用者責任とする（ADR-0079 Risks） |
| Function（FaaS）の系列 | 本設計の対象外。`workload_kind=function`のPromQLテンプレートを追加する（[function-design.md](./function-design.md) 8章。系列名はスパイクS3で確定） |

## 2. サービス構成（プロセス分離）

| プロセス | 責務 |
|---|---|
| `workloadobs-admin`（`services/workloadobs`） | `GetWorkloadLogs`・`GetWorkloadMetrics`の受付、認可、環境の実在・所属確認、対象の絞り込みの強制付与、VictoriaLogs/Prometheusへの固定クエリ発行 |

コントローラは持たない。CRDも持たない（参照専用）。ログ収集エージェント（DaemonSet）とVictoriaLogsは、本サービスとは別のインフラコンポーネントで、`deploy/`で運用する。

## 3. RPCとワークロードの特定

```proto
service WorkloadObservabilityService {
  rpc GetWorkloadLogs(GetWorkloadLogsRequest) returns (stream LogEntry);
  rpc GetWorkloadMetrics(GetWorkloadMetricsRequest) returns (GetWorkloadMetricsResponse);
}
```

- リクエストの共通フィールド: `project_id`・`environment_id`・`workload_kind`（`application`・`function`・`job`）・`workload_id`
- `GetWorkloadLogs`の追加フィールド: `start_time`/`end_time`（保持期間内のみ）、`limit`（サーバー側上限あり）、`pod`・`container`（完全一致）、`contains`（部分文字列）、`min_level`（指定レベル以上の行だけ）、`follow`（trueなら新規行をストリーミング）。**LogsQLは受け付けない**
- `min_level`（`INFO` / `WARN` / `ERROR`）: 収集側はレベルの欄を持たないので、行の本文を固定の正規表現で判定する。対象はJSON・logfmtの `level` / `severity` / `lvl`（pinoの数値の `level` を含む）、`[error]` の形、単独の大文字の語（`ERROR` など）。レベルを読み取れない行は、指定すると返らない。本文中の大文字の語も拾うので、厳密な分類ではない（`services/workloadobs/level.go`）
- `follow`の挙動: 直近の履歴（`start_time`〜現在、`limit`行まで）を返したあと、新規行をストリーミングする。`end_time`は無視する。取り込みは行の時刻より遅れるため、tailは直近30秒を読み直し、履歴で送った行だけを除く（VictoriaLogsの`start_offset`。2026-12-24）。`start`が参照1回の最大時間幅（9章）より古い場合は、拒否せずその幅の分だけ遡る（追い直す側の最後の行が古くなりうるため）。最大継続時間（既定15分）に達するとサーバーが正常終了する。呼び出し元のアクセストークンの期限が先に来たときは、`DEADLINE_EXCEEDED`で終える（ADR-0139。2026-12-24）。SDKとConsoleは自動で追い直す（sdk-common-behavior.md 11章）。Projectあたりの同時数（既定5）を超えると`RESOURCE_EXHAUSTED`。履歴ゼロで新規行も来ない間は、クライアントのConnect呼び出しが最初の応答まで戻らない（connect-goの仕様）ため、クライアントは接続中として扱う
- `GetWorkloadMetrics`の追加フィールド: `metric`（下表のenum）、`start_time`/`end_time`/`step`。**PromQLは受け付けない**

**ワークロードの特定は、Namespaceとラベルだけで行う。** Namespaceは`env-<environment_id>`（[application-execution-design.md](./application-execution-design.md) 3.0節）、ラベルは`paas.dev/workload-kind`と`paas.dev/workload-id`。ラベルはOrchestratorが生成するDeployment/Podに付与する（`ApplicationReconciler`）。本サービスはApplication/FunctionのCRD型に依存しない。`Job`（[ADR-0085](../adr/0085-worker-application-kind-and-job-crd-on-native-batch.md)）のPodも同じ規約（`workload-kind=job`・`workload-id=<job-id>`）でログを収集する。読むときは`WORKLOAD_KIND_JOB`と`job_id`を指定する（CLIは`minerva workloads logs --job`）。実行の単位は行のPod名（`<実行名>-<suffix>`）で区別する。`job`のメトリクスの固定PromQLはv1では用意せず、要求は`INVALID_ARGUMENT`で拒否する。

### 環境の実在・所属の確認（テナント分離の要）

`environment_id`からNamespaceを導出するため、リクエストの`project_id`と`environment_id`の所属を検証しないと、自分のProjectの権限で他ProjectのEnvironmentを指定して読めてしまう。そのため、[ADR-0059](../adr/0059-environment-crd-for-namespace-bootstrap.md)と同じく、Project Serviceのテナント向け`EnvironmentService.GetEnvironment(project_id, environment_id)`で所属を確認してからクエリを発行する。本サービスのプリンシパルには、Applicationと同じ自己申告RoleBindingパターン（[ADR-0055](../adr/0055-notification-fanout-role-binding-instead-of-platform-admin-bypass.md)）で、`project.environments.read`のみを持つ事前定義ロール`project.environments.reader`を有効化時に付与する。Namespaceとラベルの絞り込みは、この確認の後に、サーバー側で必ずクエリへ強制付与する。

### メトリクスの固定テンプレート

| `metric` | `application`の実体 |
|---|---|
| `REQUEST_RATE` | Traefikの当該ワークロード向けリクエスト率 |
| `ERROR_RATE` | 5xxの割合 |
| `LATENCY_P50`/`P95`/`P99` | Traefikのレイテンシヒストグラムの分位 |
| `CPU_USAGE`/`MEMORY_USAGE` | 当該ワークロードのPodのコンテナ使用量の合計 |
| `READY_REPLICAS` | レディなレプリカ数 |

PromQLはサーバー側で固定し、`namespace`と`workload_id`だけを埋め込む。`workload_kind`が`function`の系列はFaaS設計時に追加する。Traefik側のメトリクスは、実機検証（2026-09-30、[スパイク計画](../spikes/application-execution-spike-plan.md)の項目7）で次に確定した。アプリ全体の`REQUEST_RATE`/`ERROR_RATE`/`LATENCY`は`traefik_service_requests_total`・`traefik_service_request_duration_seconds_*`の`service=~"<namespace>-<application-id>-(primary-<port>|canary-<port>|<20桁hex>)@kubernetescrd"`を合算して取る（`<namespace>`と`<application-id>`はサーバー側で埋め込む。canary系列はweightを持つ間だけ出るが合算は常に全体になる）。`<20桁hex>`はIngressRouteがServiceを直接指す既定のRollingUpdateのバックエンドで、Traefikが付けるハッシュは導けないためパターンで受ける。当初（2026-09-30）は`traefik_router_*`の`service="<namespace>-<application-id>@kubernetescrd"`を使う設計だったが、(1) `traefik_router_*`は`addRoutersLabels`が必要でどのデプロイ構成にも設定がなく、(2) その`service`ラベルはCanaryの`TraefikService`にしか付かない（RollingUpdateのApplicationには系列が無い）ため、実機e2e（2026-10-06、`e2e/devcluster/workload_metrics_test.go`）で空になることを確認して改めた。`router`ラベルはruleのhashを含むため照合に使わない。

### 参照の上限（仮の値。実装時に確定）

- ログ: 1リクエストの`limit`上限、`follow`の最大継続時間、Projectあたりの同時`follow`数
- メトリクス: `start_time`〜`end_time`の最大幅と`step`の下限（高コストなクエリの防止）

## 4. 認可

| 権限キー | 対象操作 |
|---|---|
| `workloadobs.logs.read` | GetWorkloadLogs |
| `workloadobs.metrics.read` | GetWorkloadMetrics |

- `application.*`には紐づけない。ログは機微になりうるため、`application.applications.read`とは別に閲覧者を絞れるようにする
- 認可は既存サービスと同じく`pkg/authz`（Node Agent経由UDS優先・フォールバック直接gRPC、[ADR-0012](../adr/0012-fail-closed-authz-with-node-agent-fallback.md)）を再利用する。permission catalogへは既存の`AllPermissionKeys`パターンで登録する
- 有効化は`OPT_IN`（[ADR-0076](../adr/0076-service-enablement-policy-core-always-on-workload-opt-in.md)）。`depends_on`（[ADR-0075](../adr/0075-service-lifecycle-declaration-in-service-operator-contract.md)）は9章で決める

## 5. データストア

`workloadobs-admin`は独自Postgresを持たない。ログの実体はVictoriaLogs（単一バイナリ、既定7日保持）、メトリクスの実体は既存のPrometheus（[observability-design.md](./observability-design.md) 1章）にある。VictoriaLogsはテナントネットワークから到達できないクラスタ内部に置き、参照経路は`workloadobs-admin`だけにする。

ログ収集エージェント（DaemonSet）は、テナントNamespace（`env-*`）のコンテナ標準出力だけを対象にし、Namespace・Pod・コンテナ・ワークロードラベルを付与してVictoriaLogsへ送る。コントロールプレーン自身のログはこの経路の対象外。

## 6. 横断的関心事との接続

- **監査ログ**: 参照系RPCなので、`pkg/auditlog`に記録しない（2026-10-03決定、lon9）。ログ・メトリクスの閲覧は読み取りのみで、ダッシュボードの自動更新で監査ログが膨らむため。認可の拒否は従来どおり`denied`として集約される。ログ本文に機微情報が入りうる点から「誰が閲覧したか」の需要が出た場合は、`GetWorkloadLogs`のみを対象に（メトリクスは対象外）、Project単位で1リクエスト1件として追加する（protoの変更は不要）
- **Observability**: 既存のgRPCインターセプタ（[observability-design.md](./observability-design.md)）をそのまま適用する
- **通知**: 送信するイベントはない

## 7. リポジトリ構成への追加

```
proto/paas/workloadobs/v1/workloadobs.proto
services/workloadobs/                 # サーバー実装・固定クエリテンプレート・環境所属確認
cmd/workloadobs-admin/                # main.go / config.go
deploy/victorialogs/                  # VictoriaLogsの構成
deploy/log-collector/                 # 収集エージェント（DaemonSet）の構成
```

## 8. 他サービスとの関係

- **Orchestrator / Application（[application-execution-design.md](./application-execution-design.md)）**: `ApplicationReconciler`が生成するDeployment/Podに`paas.dev/workload-kind`・`paas.dev/workload-id`ラベルを付与する。本サービスはApplication CRDを読まない
- **Project Service**: テナント向け`GetEnvironment`で環境の所属を確認する（3章）
- **Observability基盤（[observability-design.md](./observability-design.md)）**: メトリクスはPrometheusの本番展開（Phase 8）に依存する。ログはコントロールプレーンのログ集約とは別経路
- **将来のFunction（FaaS）**: 同じラベル規約を守るreconcilerが生成すれば、本サービスの変更は`function`用のPromQLテンプレートの追加のみ

## 9. 未決定・要検討事項

### 実装時に決める

- ~~`depends_on`~~: **決定（2026-10-03、lon9）**。空にする（依存を宣言しない）。ワークロードが無ければ空の結果を返すため、Applicationサービスの有効化を前提にする必要がなく、ログ閲覧だけを使う場合に不要な制約になる。FaaSが加わっても依存は増やさない
- ~~`OnProjectDeleted`~~: **決定（2026-10-03、lon9）**。何もしない（7日で自然消滅）。即時`DONE`を返す。削除済みProjectのログは強制フィルタとIAMの全拒否（ADR-0090）で参照できない。保持期間を延ばす場合に見直す
- **収集エージェントの選定**: Fluent Bit / OTel Collector filelogを、追加リソースとラベル付与で比較する
- ~~VictoriaLogsのマルチテナント機能~~: **決定（2026-10-03、lon9）**。v1では使わず、`workloadobs-admin`の強制フィルタ（namespace絞り込み）とテナントネットワークからの非到達の二重の分離とする。理由: 収集側でログ行ごとにProjectへ振り分ける実装と、ProjectとAccountID（32ビット整数）の対応表の管理が要る一方、付与漏れは漏洩にならない。保持期間はグローバルな`-retentionPeriod`のみでテナント別には設定できないため、ディスク対策にもならない。あとから導入できるので、強制フィルタのバグで漏洩した場合や複数クライアントから参照させる場合に再検討する
- ~~ログ量の暴走対策・参照の上限値~~: **初期値を決定（2026-10-03、lon9）**。いずれも設定で変更可能にし、妥当性は収集エージェントの選定と合わせたスパイク15で確認する。

  | 項目 | 初期値 |
  |---|---|
  | 1行の長さ上限 | 16 KiB（超過分は切り詰め） |
  | ワークロードごとの取り込みレート上限 | 100行/秒（バーストは5倍まで）。超過分は捨て、捨てた件数をPrometheusのメトリクスに出す（テナントへの通知はv1ではしない） |
  | 参照1回の最大行数 | 1,000行 |
  | 参照1回の最大時間幅 | 24時間 |
  | 参照のタイムアウト | 10秒 |
  | VictoriaLogsのディスク使用量アラート | 70%で警告、85%で重大 |

  あわせて、`follow`の継続時間は最大15分、同時`follow`数はProjectあたり5本、メトリクスの最大幅は7日、`step`の下限は15秒とする（2026-10-03、lon9。同じくスパイク15の後に調整可）
- ~~Traefikメトリクスのラベルと`workload_id`の対応~~: **解消（2026-09-30、スパイク項目7）**。本文のPromQL章を参照
- ~~参照系RPCの監査記録~~: **決定（2026-10-03、lon9）**。記録しない（6章）。需要が出たら`GetWorkloadLogs`のみ追加

### 引き続きスコープ外（意図的に保留）

- テナント独自の`/metrics`・カスタムメトリクス・アラートルール
- テナントアプリの分散トレース
- ログのマスキング・エクスポート
- Function用のPromQLテンプレート（FaaS設計時）
