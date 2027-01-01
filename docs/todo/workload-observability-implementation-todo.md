# Workload Observability Service 実装 TODOリスト

[workload-observability-design.md](../design/workload-observability-design.md)を実装可能な単位に分解したもの。各フェーズがそれ自体でRED→GREEN→REFACTORを回せる単位にしてある。**2026-10-07時点でPhase 0〜実クラスタ検証まで実装済み（残りは下の`[ ]`項目のみ）**（当初は設計のみで未着手、[ADR-0079](../adr/0079-workload-observability-service-victorialogs-and-fixed-metrics.md)はproposed）。

本サービスは参照専用でCRDを持たないため、controller-runtimeやenvtestは不要。ただしラベル付与はOrchestrator側の作業であり、[application-execution-implementation-todo.md](./application-execution-implementation-todo.md) Phase 4（`ApplicationReconciler`）と同時期に行う。

## 前提: 着手前に決めるべきこと

- [x] 独立サービスとし、ログ・メトリクスを一緒に提供する（ADR-0079）
- [x] ログ基盤: VictoriaLogs（既定7日保持）。メトリクス: 既存Prometheus＋固定PromQLテンプレート（ADR-0079）
- [x] 権限キー: `workload.logs.read`・`workload.metrics.read`（ADR-0079）
- [x] サービス有効化: `OPT_IN`（ADR-0076）
- [x] **VictoriaLogsの公式ドキュメント確認**: クエリAPI・保持設定・マルチテナント機能（ADR-0079 Risks）
- [x] **ログ収集エージェントの選定**: Fluent Bit / OTel Collector filelog（追加リソースとラベル付与で比較）
- [x] **`depends_on`と`OnProjectDeleted`の扱い**（設計書9章）。**`OnProjectDeleted`は決定（2026-10-03、lon9）: 何もせず即`DONE`を返す（ログは7日で自然消滅）。`depends_on`も決定（2026-10-03、lon9）: 空にする**。実装作業は残らない
- [x] **参照の上限値**（ログの`limit`・`follow`継続時間・同時`follow`数、メトリクスの最大幅と`step`下限） **初期値は決定（2026-10-03、lon9。設計書9章）: 行数1,000・時間幅24時間・タイムアウト10秒。`follow`継続時間15分・同時`follow`数はProjectあたり5本・メトリクスの最大幅7日・`step`下限15秒も決定（2026-10-03、lon9）。ログ量の暴走対策（行長16KiB・100行/秒・ディスク70%/85%アラート）の実装もここに含む。スパイク15の後に調整する**
- [ ] **参照の上限値・暴走対策の本番規模での再確認**: [スパイク15(c)](../spikes/application-execution-spike-plan.md)をkind dev（workerノード1台）で実施済み（2026-10-06、初期値のまま調整不要）。残りは(1)ディスク使用量の増加速度の7日外挿（実測は9.4万行のみ）、(2)本番規模・複数クラスタでの`follow`のapiserver service proxy負荷、(3)OTel Collector filelogとの比較（Fluent Bit採用は決定済みなので任意） **追記（2026-11-28、OCIの3クラスタ）:** (2) のうち、別VMの apiserver の service proxy を通る `follow` は小規模で動いた（w1。遅れは約8〜9秒）。本番規模・複数クラスタの負荷は未確認。
- [x] **マルチクラスタ（2026-10-06決定、[ADR-0099](../adr/0099-multi-cluster-observability-data-stays-in-workload-clusters.md)）**: VictoriaLogs・Prometheusは各ワークロードクラスタに置き、`workloadobs-admin`はProjectの`cluster_id`で引いたクラスタのapiserverのservice proxy経由で引く。実装では`pkg/kubeclient.Registry`が`rest.Config`を返す必要がある。`follow`はproxyを通るため、上限値（15分・Projectあたり5本）は実装時に負荷を確認して見直す。RBACは`services/proxy`を2 Serviceに`resourceNames`で絞る。Prometheusはrelabelingで収集系列を絞る
- [ ] **Prometheusの本番展開**（[observability-implementation-todo.md](./observability-implementation-todo.md) Phase 8）— メトリクス提供の前提

## Phase 0: proto

- [x] `proto/paas/workloadobs/v1/workloadobs.proto`（`WorkloadObservabilityService`: `GetWorkloadLogs`（server-stream）/`GetWorkloadMetrics`）の新規作成。`metric` enum・共通フィールド（`project_id`/`environment_id`/`workload_kind`/`workload_id`）。`buf lint`・`buf breaking`を通す **（完了 2026-10-06）** `WorkloadKind`/`WorkloadMetric` enum、`GetWorkloadMetrics`のみMCP tool化（ログはserver-streamのためPhase 7で扱う）。`step_seconds`は0でサーバーが選ぶ
- [x] `buf generate`で`*.pb.go`が生成されることの確認 **（完了 2026-10-06）**

## Phase 1: ワークロードラベルの付与（Orchestrator側）

前提: [application-execution-implementation-todo.md](./application-execution-implementation-todo.md) Phase 4（`ApplicationReconciler`）が着手済み。

- [x] `ApplicationReconciler`が生成するDeployment・Pod templateに`paas.dev/workload-kind=application`・`paas.dev/workload-id=<application-id>`を付与する（TDD、既存reconcilerのテストにラベルの検証を追加） **（完了 2026-10-06）** `workloadLabels`に付与（Deployment・Pod template・Service等。Flaggerのcanary Podはprimaryのtemplateから複製される）
- [x] ラベル規約を共通定数（`pkg/`配下）に一元化し、将来のFunction reconcilerが同じ定数を使えるようにする **（完了 2026-10-06）** `apis/paas/v1beta1`の`LabelWorkloadKind`/`LabelWorkloadID`/`WorkloadKindApplication`/`WorkloadKindJob`（Job用の定数が既にあり同じ場所に追加）

## Phase 2: ログ基盤（VictoriaLogs・収集エージェント）

- [x] `deploy/helm/victorialogs/`: VictoriaLogsの構成（単一バイナリ、`-retentionPeriod=7d`、テナントから到達できないクラスタ内部のみ） **（2026-10-06完了）** 単一レプリカ・`Recreate`・ReadWriteOnce PVC・ClusterIP Service`victorialogs:9428`（workloadobs-adminの既定と一致）・`-retentionPeriod=7d`。`-retention.maxDiskSpaceUsageBytes`はopt-in（`maxDiskSpaceUsageBytes`）。imageタグは既定なし（必須）で、スパイク15で実測後に固定する。chartテストあり。**未対応**: ディスク使用量アラート（70%/85%）、実クラスタでの適用確認
- [x] `deploy/helm/log-collector/`: 収集エージェントのDaemonSet構成（対象はテナントNamespace `env-*`のみ、Namespace・Pod・コンテナ・ワークロードラベルの付与） **（2026-10-06完了）** Fluent Bit（タグ必須・既定なし）。tail→kubernetes filter→Lua guard→VictoriaLogs `/insert/jsonline`。kind-minerva-devで`env-*`のみ収集・ラベル付与・ワークロード別レート制限を実機確認。chartテストあり
- [x] 収集側のレート制限・行長上限、VictoriaLogsのディスク使用量アラート（具体値を決めて設定） **（2026-10-06完了）** レート制限（100行/秒・バースト500）・行長16KiBはlog-collector chart。ディスク使用量アラートは`deploy/helm/prometheus/rules/victorialogs-disk-alerts.yml`（70%超warning・85%超critical、各10分継続、`vl_free_disk_space_bytes`/`vl_total_disk_space_bytes`の比。総量系列欠落時は発火しない）で、promtoolテスト付き。Prometheus chartに`victorialogs`スクレイプjob（この2系列のみkeep）を追加し、chart_testで配線を固定
- [x] ローカル開発用の構成（`make dev-up`の既定の起動速度・リソースを変えないopt-in形式、[observability-design.md](../design/observability-design.md) 10章の方針） **（完了 2026-10-06）** `make dev-cluster-up FEATURES=workloadobs`（`deploy/dev/cluster/logs.sh`）がkind-minerva-devの`monitoring`にvictorialogs・log-collectorをHelmで導入。バージョンは`versions.env`で固定（VictoriaLogs v1.53.0・Fluent Bit 5.1.3、スパイク15の実測値）。`dev-cluster-up`・`DEV_PROCS`には含めない。実機で導入・再実行（冪等）を確認

## Phase 3: `workloadobs-admin`（共通基盤・環境所属確認・ログ）

前提: Phase 0・Phase 2完了。

- [x] `cmd/workloadobs-admin/main.go`/`config.go`、gRPCインターセプタ・`pkg/authz`の配線 **（完了 2026-10-06）** ポート8109/8110。監査recorderなし（設計6章）。上限値は`WORKLOADOBS_ADMIN_*`で変更可。バックエンドのService名はproxyパスに入るためDNSラベル/数字のみ許可。Procfile（opt-in）・`.air`・`.env.example`・Traefik（本番/ローカル、tenant/operator）・`deploy/helm/workload-rbac/templates/workloadobs.yaml`（`services/proxy` getを2 ServiceにresourceNamesで限定、最小権限テストあり）まで
- [x] `services/workloadobs/`: Project Serviceの`EnvironmentService.GetEnvironment(project_id, environment_id)`による環境の所属確認（TDD。**他ProjectのEnvironmentを指定すると拒否される**ことを最優先のテストにする） **（完了 2026-10-06）** 専用のGetEnvironment呼び出しは持たず、`kubeclient.EnvironmentClusterLookup`（`envensure.ProjectDirectory`経由）が所属確認とクラスタ解決を兼ねる。認可→入力検証→所属確認→バックエンドの順で、権限なしの呼び出しは環境の有無を知れない（テスト済み）
- [x] Project Service側: 本サービスのプリンシパルへ`project.environment.reader`を付与する`IamPlatformAdminService`の付与RPCと、`OnProjectServiceEnabled`からの呼び出し（[application-execution-design.md](../design/application-execution-design.md) 4章のApplicationと同じパターン） **（完了 2026-10-06）** 新規RPCは不要だった: 既存の`GrantEnvironmentReaderRole`と`pkg/svcoperator.GrantEnvironmentReader`をそのまま使う（Release/Buildと同じ）
- [x] `GetWorkloadLogs`: Namespace（`env-<environment_id>`）とワークロードラベルの絞り込みを強制付与する固定LogsQLテンプレート。`pod`/`container`/`contains`/`start`/`end`/`limit`の検証、`follow`のストリーミング、上限の適用（TDD） **（完了 2026-10-06）** LogsQLは`namespace`/`workload_kind`/`workload_id`/`pod`/`container`の完全一致+`_msg:~"<QuoteMeta>"`。フィールド名は`services/workloadobs/query.go`の定数で、Phase 2の収集エージェントが同名で付与する必要がある。followは履歴→tail（履歴終端より古い行は捨てる）。注意: connect-goのクライアントはserver-streamでも最初の応答まで呼び出しが戻らないため、履歴ゼロのfollowは最初の行が来るまでクライアント側で接続中に見える
- [x] LogsQL・任意フィルタが素通しにならないことのテスト（クライアント入力に`|`や`}`等を含めてもクエリ構造が変わらない） **（完了 2026-10-06）** `|`・`}`・改行・引用符を含む入力、識別子の不正（大文字・スラッシュ等）を検証

## Phase 4: メトリクス

前提: Phase 3の共通基盤完了、Prometheus（本番展開またはローカル）が利用可能。

- [x] 固定PromQLテンプレート（`application`: `REQUEST_RATE`/`ERROR_RATE`/`LATENCY_P50`/`P95`/`P99`/`CPU_USAGE`/`MEMORY_USAGE`/`READY_REPLICAS`）。`namespace`/`workload_id`のみ埋め込み（TDD） **（完了 2026-10-06）** （2026-10-06修正: ルーター系列は使わず`traefik_service_*`をprimary/canary/Service直指しの3形式の正規表現で合算）ルーター系列は旧実装。CPU/メモリはPod名を`<id>(-primary)?-<hash>-<rand>`で絞る（cAdvisorにワークロードラベルが無いため）。READY_REPLICASはkube-state-metricsの`kube_deployment_status_replicas_ready`
- [x] Traefikメトリクスのラベルと`workload_id`の対応の確認（[ADR-0071](../adr/0071-flagger-for-release-rollout-with-traefik-ingressroute.md) Risksと同時に検証する） **（完了 2026-10-06）** スパイク項目7（Canary）に加え、既定のRollingUpdateは`<ns>-<app>-<20桁hex>@kubernetescrd`で、`traefik_router_*`は`addRoutersLabels`が無く出ないことを実機で確認。固定PromQLを`traefik_service_*`の合算に変更（下記Phase 4の追記参照）
- [x] `start`/`end`/`step`の検証（最大幅・`step`下限）とPromQL素通しがないことのテスト **（完了 2026-10-06）** 最大幅7日・step下限15秒・1系列11,000点上限（Prometheus自身の上限）。`step_seconds=0`はサーバーが`max(下限, 幅/11000)`を選ぶ

## Phase 5: 認可権限カタログ・ServiceOperator

- [x] `workload.logs.read`・`workload.metrics.read`を`AllPermissionKeys`に登録し、`seed-iam-permissions`に同梱 **（完了 2026-10-06）** `AllPermissionKeys`/`PermissionSpecs`（どちらもreader tier）。IAMへの登録は`DescribeCatalog`（ServiceOperator）経由で、`seed-iam-permissions`への同梱は不要（他サービスと同様）
- [x] `ServiceOperatorService`実装（`OPT_IN`、`depends_on`、`OnProjectServiceEnabled`での`project.environment.reader`付与、`OnProjectDeleted`。[ADR-0075](../adr/0075-service-lifecycle-declaration-in-service-operator-contract.md)・[ADR-0076](../adr/0076-service-enablement-policy-core-always-on-workload-opt-in.md)） **（完了 2026-10-06）** `OPT_IN`・`depends_on`なし・`OnProjectDeleted`未実装（`handles_project_deletion=false`）
- [x] 全RPCに`pkg/authz`によるガードがあることのテスト（権限なし・他Projectの権限では拒否） **（完了 2026-10-06）** 拒否・認可確認の失敗（fail-closed）・他Projectの環境のいずれもバックエンドを呼ばないことをテスト

## Phase 6: 横断的関心事・e2e

- [x] Observability: gRPCインターセプタ適用の確認（追加コードなし） **（完了 2026-10-06）** `cmd/workloadobs-admin/main.go`で`WorkloadObservabilityService`・`ServiceOperatorService`の両ハンドラに`observability.NewConnectOtelInterceptor`を適用済み（Operator側は`WithTrustRemote()`）。server-streamの`GetWorkloadLogs`もotelconnectの対象
- [x] 参照系RPCの監査記録の要否を決定（設計書9章）: **決定（2026-10-03、lon9）記録しない**。需要が出たら`GetWorkloadLogs`のみ追加（設計書6章）。実装作業なし
- [x] `e2e/`: ワークロード（ダミー）のログが収集され、`GetWorkloadLogs`で取得できる（他Projectからは取得できない） **（完了 2026-10-06）** `e2e/devcluster/workload_logs_test.go`（kind dev clusterのVictoriaLogsにservice proxy経由で接続する実`Server`。`make dev-cluster-up FEATURES=workloadobs`未実施ならskip）。**このe2eで実バグを検出・修正**: コレクターが`kubernetes.namespace_name`等のネスト名で送っていた一方、`workloadobs`は`namespace`/`workload_id`/`workload_kind`/`pod`/`container`で検索しており、実ログが常に0件だった（単体テストはfakeのため検出不能）。`guard.lua`でフラット名に持ち上げ、`_stream_fields`も合わせた。DaemonSetに`checksum/config`も追加（設定変更でPodが再起動しなかった）
- [x] `e2e/`: `GetWorkloadMetrics`が固定系列を返す（Prometheusが利用できる環境） **（完了 2026-10-06）** `e2e/devcluster/workload_metrics_test.go`: 実`ApplicationReconciler`が作ったRollingUpdateのApplicationにTraefik（apps entryPoint）経由でトラフィックを流し、dev Prometheus（service proxy経由）の`REQUEST_RATE`が正になる／同一Environmentの別workload・別Projectには見えない。**このe2eで実バグを検出・修正**: 修正前は`traefik_router_*`を引いており常に空だった（RED確認済み）。Canary・`ERROR_RATE`/`LATENCY`/CPU/メモリ/READY_REPLICASのe2eは未実施（dev Prometheusにcadvisor・kube-state-metricsが無い）

## Phase 7: CLI/SDK/MCP/Web Console/docs-portal統合

- [x] CLI: `minerva workloads logs`/`minerva workloads metrics`（対象指定は`--project`/`--environment`/`--application`。`logs`は`--follow`/`--since`/`--pod`/`--container`/`--contains`/`--limit`、`metrics`は`--metric`/`--since`/`--step`。複数形はapplications/buildsと揃えた。tableのlogsは1行1エントリのプレーンテキスト、json/yamlは全フィールド） **（完了 2026-10-06）**
- [x] SDK（`sdk/go`）: `GetWorkloadLogs`（ストリーム）/`GetWorkloadMetrics` **（完了 2026-10-06: `sdk/go/workloadobs`、`paas.Client.WorkloadObs`。logsは`iter.Seq2`、breakで購読を止める）**
- [x] MCP: read系tool（annotationとフィールド説明は既存のMCP規約に従う） **（完了 2026-10-06: `GetWorkloadMetrics`は既存の`paas.mcp.v1.tool` annotationとSDKのimport経由で自動登録され、`services/mcp-adapter/register_workloadobs_test.go`で読み取り専用toolとして公開されることを確認。server-streamingの`GetWorkloadLogs`はprotomcpがunary専用のためMCPには出さない。ログのMCP公開が必要になれば非ストリームのRPCを別途設計する）**
- [x] Web Console: Application詳細画面のログビュー・メトリクスグラフ **（完了 2026-10-06）** アプリケーション一覧の行に「Logs & metrics」パネル（`web/console/src/features/applications/workload-*.tsx`）。ログはpod/container/contains絞り込みとFollow（直近1,000行を保持、`apiClients`はrefで持ちトークン更新の再描画でストリームを張り直さない）、メトリクスは8系列×1h/6h/24h/7dのSVG折れ線と最新値。`api-client`に`workloadObs`クライアントを追加。dev serverのviteプロキシにも追加（**目視確認は未実施**）
- [x] docs-portal向けリファレンス生成対象への反映確認（`make docs`が新規protoを自動的に拾うことの確認） **（完了 2026-10-06: API/CLI(`minerva workloads`)/SDK(`workloadobs`)/MCP(metrics tool)が`make docs`で生成される）**

## Phase 8（将来・本ドキュメントのスコープ外）

- [ ] `function`用のPromQLテンプレート（呼び出し回数・コールドスタート等、FaaS設計時）
- [ ] テナント独自の`/metrics`スクレイプ・カスタムメトリクス・アラートルール
- [ ] テナントアプリの分散トレース
- [ ] ログのマスキング・エクスポート
- [ ] VictoriaLogsのマルチテナント機能によるProject単位の二重分離（VictoriaLogsの仕様確認後）

## 既知の制約（2026-10-06 レビューで確認、意図的に未対応）

- followはat-most-once: 履歴の読み取りとtailの開始の間、およびcollector遅延で`_time`が履歴終端より古いまま遅れて取り込まれた行は送られない
- メトリクスのPod/Deployment選択は名前の正規表現（`<id>(-primary)?-…`）のため、同一Environment内に`<id>-primary`というidのApplicationがあると値が混ざる（テナント越えではない）。`paas.dev/workload-id`ラベルでkube-state-metrics等と結合する形への変更で解消できる
- 認可はストリーム開始時のみ。権限を失ったあとも最大15分（`FOLLOW_MAX`）followが続く
- Projectあたりのfollow上限はプロセス単位（レプリカ数倍になる）
- dev-bootstrap.shへの登録は未対応（application-admin等と同様、opt-in）

---

## レビュー由来の項目（2026-11-17 追加）

Product Experience ReviewとWeb Consoleのデザインレビューから、本書の範囲に当たる項目。正本は [`docs/todo/review-followup-implementation-todo.md`](review-followup-implementation-todo.md) で、状態はそちらで管理する。ここは索引で、本書の既存の項目は変更していない。

- **IMP-40** 存在しない対象の指定を、空の結果ではなくNotFoundにする

## OCI の 3 クラスタ環境での確認（2026-11-28）

詳細は [検証の TODO](./multicluster-cloud-test-env-implementation-todo.md) の「Phase 5 の記録」。

- **確認できた:** Platform から別 VM の apiserver の service proxy を通る読み取り（w1）。Function のログの `follow` は約8〜9秒の遅れで届き、起動し直した Pod の分も続いた。メトリクス（request-rate、latency-p95、cpu、memory、ready-replicas）が読めた。
- **確認できなかった:** w2 の読み取り。本番規模の負荷。片方の workload クラスタを止めた時の `PartialFailures`。
