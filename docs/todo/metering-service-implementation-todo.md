# Metering Service 実装TODO

設計は[metering-service-design.md](../design/metering-service-design.md)、決定は[ADR-0123](../adr/0123-metering-service-hourly-usage-records-in-postgres-from-existing-metrics.md)（proposed。Phase 0の実測を反映してacceptedにする）。元データの取得経路は[ADR-0087](../adr/0087-supply-chain-scan-sbom-and-usage-signals-without-metering-service.md)。

進め方: 各Phaseは先にテストを書く（RED）。`metering-admin`の各RPCは**認可拒否のテストを最初に**書く。互換性維持は不要（pre-release）。課金・プラン・単価は対象外（別ADR）。

## Phase 0: スパイク（実機確認）

`make dev FEATURES=application`のkind上で確認し、結果は[metering-service-spike-results.md](../spikes/metering-service-spike-results.md)にまとめた（2026-10-22完了）。M4は、`UsageSourceService`が未実装のため、storageの計測処理のコストだけを実測した（RPCの応答サイズ・呼び出しコストはPhase 1で確認する）。

- [x] M1: kube-state-metricsをワークロードクラスタに入れ、`kube_pod_container_resource_requests`が取れる。Running Podだけに絞れる（`kube_pod_status_phase`との結合）
- [x] M2: `--metric-labels-allowlist=namespaces=[paas.dev/project-id]`で、`kube_namespace_labels`にProjectのラベルが出る。`env-*`のNamespaceとの結合（`group_left`）でProject単位の`sum`が取れる
- [x] M2b: Podラベル`paas.dev/workload-kind`をallowlistで公開し、`service`で`sum by (project_id, service)`が取れる。Application・Function・Job・DatabaseのPodすべてにラベルが付いているか（`unknown`の率）。CNPGの`inheritedMetadata.labels`で`database`を付与できるか。ビルドPodのラベルと、`compute_*`からの除外
- [x] M3: recording rule（`paas:project_cpu_requests_cores`等）の評価間隔・`avg_over_time(...[1h])*3600`の誤差を実測（Pod数が1時間の途中で増減するケース）。停止中のApplicationが0になる
- [x] M4: `UsageSourceService`のsnapshot型について、実サービス1つ（`storage-admin`）で、約10分間隔のサンプリングの呼び出しコストと、Project数に対するレスポンスのサイズ（ページング込み）を実測する
- [x] M5: カーディナリティの実測（Pod数・Namespace数を増やしたときのkube-state-metricsとPrometheusのメモリ）。ADR-0087 Risksの「追加コスト」を数値で確定する
- [x] M6: Prometheusの保持期間の設定値と、`/api/v1/status/runtimeinfo`・`/api/v1/status/tsdb`等から保持期間を検出できるか（collectorの起動時警告）
- [x] ADR-0123を実測に合わせて更新し、acceptedにする。ADR-0087にADR-0123による更新の注記を足す

## Phase 1: 元データの供給側（ADR-0087の実装）

- [x] `EnvironmentReconciler`が`env-*`Namespaceに`paas.dev/project-id`ラベルを付ける（既にあればテストで固定） **（2026-10-22）既存。`TestBuildNamespace_labelsForPodSecurityAndOwnership`が固定済み。既存Namespaceへは`ensureNamespace`がラベルを上書きして反映する**
- [x] `proto/paas/metering/v1/usage_source.proto`（`UsageSourceService`: `ListSupportedMeters`、`GetSnapshot`、`GetIntervalUsage`）、`buf generate` **（2026-10-22）`UsageSourceService`、`MeterKind`、`PartialFailure`。snapshotの応答は`measured_at`、intervalの応答は`partial_failures`を持つ**
- [x] 共通のガード（`requireTrustedSystemService`）の使い回し。**各ソースで拒否のテストを最初に書く**（テナント・Operator・未認証が拒否され、`metering`だけが通る） **（2026-10-22）`pkg/usagesource.Server`が3 RPC共通でガードする。通すのは信頼済みシステムサービスかつ`service_name=metering`だけ。他の信頼済みサービス、`metering`を名乗るだけの非信頼SA、Operator、テナント、未認証を拒否するテストが第一。宣言されたメーターと期間の検証も共通で、各ソースは`Backend`を渡すだけ**
- [x] `build-admin`: `GetIntervalUsage`（`build`）。BuildのCRD/DBの開始・終了時刻から、期間と重なる秒数をProject単位で計算する。実行中のBuildは終了時刻を期間末で打ち切る。同じ期間を何度呼んでも同じ結果になるテスト **（2026-10-22）`build.UsageSource`。全ワークロードクラスタのBuild CRDを読む。`StartTime`なし（`existing_image`など）は0秒、実行中は期間末（ただし現在時刻まで）で打ち切る。不達クラスタは`partial_failures`。注意: 終了済みBuildはTTLで消える（`build_ttl.go`）ので、TTLより古い期間は再取得できない**
- [x] `registry-admin`: `GetSnapshot`（`registry_storage`）。Project単位の使用バイト数 **（2026-10-22）`registry.UsageCollector.Latest`（直近スキャンの値と時刻。スキャン失敗時は前回の値と前回の時刻を保つ）を`usagesource.NewSnapshotBackend`で公開**
- [x] `storage-controller`: `GetSnapshot`（`object_storage`）。使用量コレクタがあるプロセスに内部リスナーのgRPCサーバーを足して載せる（2026-10-22決定）。システムバケットはどのProjectにも含めない **（2026-10-22）`STORAGE_CONTROLLER_USAGE_HTTP_ADDR`（既定`:8122`）の内部リスナーをmanagerのRunnableとして追加。`UsageCollector.Latest`は計測せず直近の結果を返す。システムバケットはBucket CRDを持たないので含まれない**
- [x] `database-admin`: `GetSnapshot`（`database_storage`）。`Database`の`storageGB`のProject単位合計（停止中も含める） **（2026-10-22）`database.MeteringUsageSource`。全クラスタのDatabase CRDの`storageGB`×2^30を`project_id`ラベルで合算（停止中も含む）。読めないクラスタは警告ログを出して飛ばし、読めたクラスタ分を返す（Projectは作成時のクラスタに固定で、そのProjectはtickから欠けるだけ。時間集計は観測できた分の平均で、観測が足りなければ不完全な行になり0として計上されない）。全クラスタが読めないときだけ`UNAVAILABLE`（空のsnapshotが「Databaseなし」と区別できなくなるため）。2026-11-07に全体失敗から変更。**未決: `highAvailability`は3インスタンス＝PVC 3つだが、設計どおり`storageGB`のまま。HAの倍率を掛けるか****
- [x] 各ソースを内部リスナーのみに載せる。Traefikの外部ルーターには載せない **（2026-10-22）5ソースとも内部リスナーにだけ登録し、公開muxに載せないことを各`cmd/*/http_mux_test.go`で固定（build・registry・database・workloadobsは既存のService Operatorリスナー、storage-controllerは新設）。公開ルーターがUsageSourceServiceに届かないことは`deploy/helm/traefik/dynamic/usage_source_routers_test.go`で固定。**内部ルーター（Meteringから各ソースへのHost別ルーティング）は、クライアントを作るPhase 2で足す****
- [x] 全ワークロードのPod（Application・Function・Job・Database）に`paas.dev/workload-kind`が付いていることを固定するテスト（`ApplicationReconciler`・`FunctionReconciler`・`DatabaseReconciler`の生成物。DatabaseはCNPG `Cluster`の`inheritedMetadata.labels`） **（2026-10-22）既存のテストで固定済み（`TestBuildDeployment_labelsPodsWithTheWorkloadIdentityObservabilityCollectsBy`、`function_workload_test`、`function_schedule_test`、`job_reconciler_test`、`database_cluster_test`）**
- [x] `workloadobs-admin`: `UsageSourceService.GetIntervalUsage`（`compute_cpu`/`compute_memory`、`service`別）。固定PromQLテンプレート、`PLATFORM_KUBE_CLUSTERS`の全ワークロードクラスタへのfan-out、行に`cluster_id`、レスポンスに`partial_failures[]`。拒否のテスト（`requireTrustedSystemService`）を最初に書く。1クラスタ不達でも他のクラスタの行が返ること、同じ期間の再取得が同じ結果になることのテスト **（2026-10-22）`workloadobs.ComputeUsageSource`。`Prometheus.QueryVector`で固定PromQLテンプレートだけを使い、埋め込むのは秒数と評価間隔の数値のみ。全クラスタへ並列fan-out、行に`cluster_id`。不達・未カバーのクラスタは行を返さず`partial_failures`。窓は1秒〜24時間。拒否のテストは共通ガード側で固定**
- [x] ワークロードクラスタ用のrecording rule（`deploy/dev/compose/prometheus/rules/`、`workloadobs-admin`が所有、`compute_*`のみ、`service`別）とkube-state-metricsの設定（Phase 0の結果に従う）。ruleの出力形式を固定するe2e（実Prometheusに対し、Namespaceを作ってPodを動かし、recording ruleの値を読む。実クラスタ要のものは`make dev FEATURES=application`側） **（2026-10-22）（一部完了）ruleは既存の置き場`deploy/helm/prometheus/rules/project-usage-rules.yml`のまま書き換えた（`deploy/dev/compose/prometheus/rules/`は無い）。出力形式は`promtool test rules`（docker経由）で固定。**（2026-10-22）kind上でkube-state-metrics+Prometheus（chart値）を別Namespaceに入れ、Namespaceを作ってPodを動かし、ruleの値を手動で確認した（application 0.2 / job 0.1 / ラベル無し`unknown` 0.1、build-id付きPodは除外、heartbeat=1）。**（2026-10-23）自動化した。`make dev-cluster-up FEATURES=metering`（`deploy/dev/cluster/usage.sh`、KSMをkube-system・Prometheusをmonitoringへchart既定値で導入）の上で`e2e/devcluster/usage_rules_test.go`が、Namespace・Podを作りapplication/job/unknown/build除外・メモリ・heartbeatを実Prometheusに問い合わせて検証する（実クラスタで約70秒、Prometheus無しならskip）****
- [x] （Phase 0で判明）recording ruleとkube-state-metricsの設定を、実測に合わせる: allowlistは`namespaces=[paas.dev/project-id]`、`pods=[paas.dev/workload-kind,paas.dev/build-id]`。KSMは`--metric-allowlist`で4系統に絞り、Prometheusは`kube_pod_status_phase`のRunning以外を捨てる。`function-schedule`→`function`、`build-id`付きPodは`build`としてcomputeから除外、ラベル無しは`unknown`。1時間の積分は`sum_over_time(...)*評価間隔`（評価間隔はruleと係数で同じ定数にしてテストで固定、既定30秒で誤差を実測）。`deploy/helm/prometheus/rules/project-usage-rules.yml`のコメントの`avg_over_time`の使用例を直し、KSMチャートのresourcesを規模（約12KB/Pod）に合わせる **（2026-10-22）KSMはPodラベルのallowlistと`metricAllowlist`（4系統）、Prometheusは`dropSeries`（`kube_pod_status_phase`のRunning以外）と`kube_pod_labels`のkeep。ruleは30秒間隔で、`paas:pod_service:info`でserviceを付与する。`workloadobs.RuleEvaluationInterval`（30秒）をテストで固定。KSMのmemory limitは512Mi。旧rule名（`:sum`付き）とコメントの`avg_over_time`の使用例は直した。**30秒間隔での積分誤差は、kindで途中削除のPodを使って実測した（真値64 core-秒に対しrule 60、-6%＝サンプル約1個分。7分の短い窓なので1時間窓では相対誤差は小さくなる）****
- [x] （Phase 0で判明）心拍のrule（`paas:usage_rules_heartbeat`）と、`workloadobs-admin`のクラスタ単位のカバー判定。カバーされていないクラスタの期間は`partial_failures`にする。空の結果を0とみなすのはカバー済みのときだけ、であることをテストで固定する（Prometheus停止と、Podが無い場合の取り違えが課金の過少計上になるため） **（2026-10-22）`paas:usage_rules_heartbeat`と、`ComputeUsageSource`のカバー判定（窓内の心拍サンプル数が期待数の90%以上）。心拍が無い／不足のクラスタは、他にデータがあっても行を返さず`partial_failures`にする。カバー済みで系列が無いときは行なし（=0）、をテストで固定**
- [x] （Phase 0で判明）`UsageSourceService.GetSnapshot`の応答に`measured_at`（計測時刻）を持たせる。storageの使用量コレクタは`storage-controller`にあるので、RPCも`storage-controller`に載せる（決定済み）。RPCは直近の計測結果を返し、呼び出しの度に全バージョンを列挙しない **（2026-10-22）応答に`measured_at`。registry・storageは直近スキャンの時刻、databaseは呼び出し時の読み取り時刻。RPCは計測を起こさない（storageは`TestUsageCollector_LatestDoesNotScan`）**
- [x] （Phase 0で判明）Flaggerの`-primary`のPod（Releaseのカナリア）に`paas.dev/workload-kind`が引き継がれることを、`ReleaseReconciler`の生成物のテストで固定する。実Jobの通し（JobのPodがcomputeに`job`として出る）も実クラスタで確認する **（2026-10-22）（一部完了）Application Reconcilerが作るDeploymentのpod templateに`paas.dev/workload-kind`があることは固定済み（FlaggerはこのtemplateをPrimaryへ複製する）。**（2026-10-22）kindで、実Flaggerが作る`-primary`のPodに`paas.dev/workload-kind: application`が引き継がれ、ruleで`application`として計上されることを確認した。k8sのJobのPodは実行中だけ`job`として計上され、完了後は消える。**（2026-10-23）生成物のテストで固定済み: `JobReconciler`のCronJob template・Run Jobは`job_reconciler_test.go`、Canaryのtargetが指すDeploymentのpod templateは`TestApplicationReconciler_canaryTargetsADeploymentWhosePodsCarryTheWorkloadKind`（Releaseは独立のReconcilerを持たずApplicationReconcilerがCanaryを作る）。実クラスタでの`JobReconciler`/`ApplicationReconciler`生成物の通しは未実施****

## Phase 2: `db/metering`とcollector（cpu/memory・単一クラスタ）

- [x] `db/metering`スキーマとマイグレーション（`usage_hourly`の月次パーティション、`usage_daily`、`collector_runs`、索引）。`db/meteringrepo`のリポジトリ。testcontainers（`db/dbtest`）で、UPSERT冪等・パーティション作成・主キー制約のテスト **（2026-10-22）`db/metering`（`usage_hourly`/`usage_daily`/`usage_samples`/`collector_runs`、組織別の索引）と`db/meteringrepo`（Hourly/Daily/Sample/CollectorRunの各リポジトリ）。`quantity`は`shopspring/decimal`で精度を保つ。DEFAULTパーティションは置かず、パーティションが無い時間への書き込みは失敗する（`EnsurePartitions`を先に呼ぶ）。`complete`と`quantity IS NULL`の対応はCHECK制約で固定。`closed_at`済みの行はUPSERTで変わらない。`DropPartitionsBefore`は月単位でDROPする（日次ロールアップ済みかの判断は呼び出し側）**
- [x] `UsageSourceClient`（`GetSnapshot`/`GetIntervalUsage`、`ListSupportedMeters`で宣言されたメーターだけを呼ぶ）。fakeで収集ロジックを単体テスト **（2026-10-22）`services/metering/source_client.go`の`SourceClient`（`UsageSource`インターフェース）。宣言されていないメーター・種類違いは呼ばずに`ErrMeterNotSupported`、要求していないメーターの値や`measured_at`無しは`ErrUnexpectedSourceResponse`。ページングを辿り、`partial_failures`も束ねる**
- [x] snapshotサンプラ（約10分ごと）: `usage_samples`へ追記、毎時、窓内のサンプル平均×3600を`usage_hourly`へ。サンプル数が期待数の半分未満なら`quantity=NULL, complete=false`（閾値はテストで固定）。サンプルは3日で破棄 **（2026-10-22）`services/metering/sampler.go`の`Sampler`。`Sample`は`measured_at`をそのまま`sampled_at`にして追記（同じ計測を2回見ても1行）。Project Serviceに届かない時もサンプルは捨てず`unknown`で残す（snapshotは取り戻せないため）。`Sync`は`hourLedger`（collectorと共通）で毎時のロールアップ、保持（既定72h）を過ぎたサンプルの破棄。ある時間にメーターのサンプルが1つも無い場合は「0」ではなく欠測として扱い、窓を過ぎたら直前の時間のキーでgap行にする。`unknown`組織の行は常に`complete=false`**
- [x] （Phase 0で判明）snapshotのサンプルは`measured_at`で重複を除く。ソースの計測周期（storageは15分）がサンプリング間隔（約10分）より長いので、同じ`measured_at`を2回数えない。欠測の閾値は、サンプル数ではなく「期待される計測の回数」に対して決め、テストで固定する **（2026-10-22）`AggregateHour`で完了。`measured_at`で重複を除き、期待回数（1時間÷計測周期）の半分未満なら`quantity=nil, complete=false`（15分周期の2/4は完了・1/4は欠測、10分周期の3/6は完了・2/6は欠測をテストで固定）。ソースごとの計測周期の持たせ方はサンプラ本体で決める**
- [x] collector本体: 対象の1時間の計算、UPSERT、`collector_runs`の記録、**遅延許容窓**での再取得、`closed_at`の付与 **（2026-10-22）`services/metering/collector.go`の`Collector`（interval型）。`CollectHour`は取得→組織解決→UPSERT→`collector_runs`記録。`Sync(now, horizon)`が`[floor(now-horizon), 直前の正時]`のうちok/gap以外の時間を古い順に収集し、窓（既定3時間）を過ぎた行を`CloseBefore`で閉じる。部分失敗（`partial_failures`）は健全なクラスタの行を書いたうえで`failed`のまま再試行（クラスタ単位の記録はPhase 3）。`collector_runs.status`に`gap`（窓を過ぎて欠測で閉じた）を追加**
- [x] 欠測の扱い: ソース不達で行を書かない→窓を過ぎたら`quantity=NULL, complete=false`で閉じる（**0で埋めないこと**をテストで固定） **（2026-10-22）`hourLedger.closeGap`。ソース不達の間は行を書かず`failed`を記録。窓を過ぎたら、直前の時間にあって当該時間に無い系列だけを`quantity=NULL, complete=false`の行で埋めて閉じ、runを`gap`にする（書けた系列は上書きしない・同じ時間を二度閉じない）。直前の時間にも無い系列（新規Projectなど）は行を作れず、`collector_runs`の`gap`だけが欠測の証跡になる**
- [x] 所属スナップショット: Project Serviceから`organization_id`を解決して行に写す。移動後も過去の行が変わらないテスト **（2026-10-22）`ProjectPlatformAdminService.GetProjectOrganizations`を新設（信頼済みシステムサービスのみ、最大500件、未知のIDは結果に含めない、DELETEDのトゥームストーンも解決）。`projectrepo.OrganizationIDs`、`cmd/project-admin`に配線。Metering側は`ProjectOrganizationResolver`（500件ずつに分割、1バッチでも失敗すれば全体を失敗にする）。解決できない間はその時間を保留し、窓を過ぎたら`unknown`+`complete=false`。閉じた行の組織は後からの移動で変わらないことをテストで固定。Traefikは既存のサービス単位の内部ルーターに載る**
- [x] リーダー選出: Postgresのadvisory lock（セッション単位、専用接続）。2プロセスで二重実行にならないこと、リーダー喪失後に他が引き継ぐことのテスト（`db/migrate`のロックと同じ流儀） **（2026-10-22）`meteringrepo.LeaderLocker`（キー7800001、`TryAcquire`/`Lease.Alive`/`Release`）と`metering.RunLeader`（毎tickでlease生存確認→死んでいたら作業を止めて再選出、作業の失敗はleaseを手放さず報告）。実Postgresで、同時に1つだけ、解放後の引き継ぎ、セッション強制終了後の引き継ぎを確認**
- [x] バックフィル（初回起動・長い停止の後に、保持期間内の未記録を埋める） **（2026-10-22）（一部完了）`Collector.Sync`/`Sampler.Sync`の`horizon`が長ければそのままバックフィル（ok/gap済みの時間は飛ばし、古い順、窓を過ぎても取れなかった時間はgapで閉じる）。**（2026-10-23）配線済み。`metering.Runner`が毎tick`cfg.Horizon`（`METERING_ADMIN_BACKFILL_HORIZON`、既定は`DefaultMinRetention`）でCollector/Sampler/Rollupの`Sync`を呼ぶ。horizonはPrometheusの保持期間を自動追従せず固定値で、保持期間が最小値より短い場合は`retention.go`が警告する**

## Phase 3: メーターの追加・マルチクラスタ・ロールアップ

- [x] メーター追加: `build`（interval型）、`registry_storage`、`object_storage`、`database_storage`（snapshot型）。Phase 1の使用量RPCが前提 **（2026-10-22）`services/metering/catalog.go`にメーターのカタログ（名前・種類・ソース・単位・`service`）。`CollectorConfigFor`/`SamplerConfigFor`がソース別の設定を組み立て、`VerifySource`が起動時に`ListSupportedMeters`でカタログのメーターが宣言済み・種類一致であることを確かめる。`CollectorConfig.Units`で、ソースが単位を黙って変えた値（`core_hours`など）は書かずに失敗にする。ソース側のRPCはPhase 1で実装済み。起動時の配線（`VerifySource`の呼び出し、ソースごとのクライアント）はPhase 4の`cmd/metering-admin`**
- [x] マルチクラスタ（ADR-0097）: `workloadobs-admin`のfan-out（Phase 1）が返す`cluster_id`を行に付与し、`partial_failures`をクラスタ単位の`failed`として記録する。クラスタの追加・削除に追従する **（2026-10-22）`cluster_id`は行に付与済み（Phase 2）。`partial_failures`は`collector_runs`に`<source>/cluster:<id>`として、失敗したクラスタだけを`failed`で記録（取れたクラスタは`ok`）。回復したクラスタ（行が無い空きクラスタを含む）は`ok`に戻り、窓を過ぎて閉じた時間は`gap`になる。クラスタの追加・削除はソースの応答に追従するので設定不要。`RunStore.FailedSources`を追加**
- [x] 日次ロールアップ（`usage_daily`）: 日が閉じたらUPSERT、`complete`と`incomplete_hours`の計算。欠測を含む日のテスト **（2026-10-22）`DailyRepository.RollupDay`（1文のINSERT…SELECT、冪等）と`metering.Rollup.Sync`。窓を過ぎた日だけを古い順に集計し、`collector_runs`の`rollup:daily`に記録して一度だけ計算する（失敗は次回再試行、他の日は続行）。`quantity`はcompleteな時間の合計、全時間が欠測ならNULL（0にしない）、`incomplete_hours`は欠測の時間数。組織は直近のcompleteな時間のもの。**各ソースのSyncの後に呼ぶこと**（Phase 4の配線）**
- [x] パーティション管理: 翌月分の先行作成、日次済みの1時間粒度パーティションを保持期間後に`DROP`（日次が未済ならDROPしない） **（2026-10-22）`metering.Partitions.Maintain`が当月と翌月を作成（失敗したらDROPしない）、既定13か月より前を`DROP`。`DropPartitionsBefore`はリポジトリ側で、日次行が無い（系列, 日）が1つでもある月を**DROPしない**ことを保証する（データ起点の判定で、ロールアップの記録に依存しない）**
- [x] Prometheusの保持期間の検出と警告（Phase 0 M6で決定: `workloadobs-admin`が`/api/v1/status/flags`の`storage.tsdb.retention.time`（と`.size`）を読み、使用量RPCの応答にクラスタごとの`retention_seconds`を載せる。Meteringは3日未満を起動時・毎時に警告する。service proxy経由で`/api/v1/status/flags`に届くことを、固定テンプレートに足す際に確認する） **（2026-10-22）proto `ClusterRetention`（`GetIntervalUsageResponse.cluster_retentions`）、`Prometheus.RetentionSeconds`（`retention.time`をパース。未設定なら既定15d、サイズ基準のみは時間の上限なしとして載せない）、`ComputeUsageSource`が取得に失敗してもクラスタの使用量は返す（助言情報）。Meteringは`RetentionWarner`が3日未満を警告（Collectorが答えた時間ごと＝毎時と起動時のバックフィル）。**未確認: 実クラスタのservice proxy経由で`/api/v1/status/flags`に届くこと（`make dev FEATURES=application`のkindで確認する）。メトリクス化はPhase 7** **追記（2026-11-28、OCIの3クラスタ）:** w1 の実クラスタで、失敗時の警告が150分間に1件も無いことから、`/api/v1/status/flags` に届いていると判断した（ログによる間接的な確認）。

## Phase 4: `MeteringService`（テナント向けAPI）

- [x] `proto/paas/metering/v1/metering.proto`（`GetProjectUsage`、`ListMeters`）、`buf generate` **（2026-10-23）`quantity`は10進の文字列（byte_secondsがfloat64の厳密な範囲を超えうる）で、completeな部分が無いときは入らない（0と区別）。`Meter`は名前・単位・サービス**
- [x] 権限`metering.usage.read`の`DescribeCatalog`（`services/metering/permissions.go`。RPCが検査するキーだけを宣言する）と、reader tierへの割り当て **（2026-10-23）reader tierのキー1つ。基本ロールへの割り当てはtierからの導出（e2eでscoutが持つことを確認）**
- [x] 各RPCの認可拒否テスト（RED第一）→ `CheckPermission`ガード。IAM Authzに届かない時も拒否（fail-closed）。他Projectの行が返らないテスト **（2026-10-23）`connect_server_test.go`の第一のテスト。他Projectの行は`UsageService`でも`project_id`で二重に弾く**
- [x] `GetProjectUsage`: `group_by`（NONE/SERVICE）と`services[]`の絞り込み（合算と内訳が一致するテスト）、粒度（HOUR/DAY/MONTH）、期間の上限、`complete`と`incomplete_periods`、`usage_hourly`/`usage_daily`の使い分け **（2026-10-23）`services/metering/usage_query.go`。上限はHOUR 7日・DAY 400日・MONTH 732日。DAY/MONTHは`usage_daily`（ロールアップ済みの日）と、最後にロールアップ済みの日より後の日の`usage_hourly`（未確定なので常に`complete=false`）を組み合わせる。MONTHは日の合計。期間は粒度の境界（UTC）に切り下げ・切り上げ。**既知の限界: ロールアップが失敗した日が、より新しい日のロールアップ成功の後に残ると、再試行が成功するまで表示されない****
- [x] `ServiceOperatorService`（`DescribeCatalog`、`handles_project_deletion: false`） **（2026-10-23）常時有効（ALWAYS_ON）、IAMにHARD依存。`OnProjectServiceEnabled`/`OnProjectDeleted`は未実装（Unimplemented）。使用量はProject削除後も残す**
- [x] `cmd/metering-admin`（`METERING_ADMIN_*`、既定ポートは他サービスと衝突しない値）、Procfile/Makefile（`make dev FEATURES=metering`）/`.air/metering-admin.toml`のopt-in、`dev-bootstrap.sh`（`metering`をtrusted system serviceに登録）、`.env.example`、Traefikのローカルルーター **（2026-10-23）:8123（テナント）/ :8124（内部）。`services/metering/runner.go`の`Runner.Tick`がリーダー（Postgresのadvisory lock）の仕事（パーティション→サンプル→各ソースのSync→日次ロールアップの順。1つの失敗は他を止めない）。バックフィルは既定72時間のhorizonで毎tick。ソースはTraefikの内部entryPoint経由でHost別に呼ぶ（`deploy/dev/traefik/local/usage-source-routers.yml`、`METERING_ADMIN_<SOURCE>_USAGE_ADDR`未設定のソースは収集しない）。`SourceClient`と`ProjectOrganizationResolver`は他サービスに合わせてgRPCクライアントを取る形に変更。`deploy/dev/compose/postgres-init/007`、RUNBOOK追記。本番のTraefikルーター・Helmは未着手（Phase 7）。VerifySourceの失敗は起動を止めずERRORログ****（2026-10-23）実機確認: `make dev FEATURES=metering`で起動、`dev-bootstrap`が`metering`をtrusted system serviceに登録し`METERING_ADMIN_*_USAGE_ADDR`を埋める。Host別ルーター経由で`storage`/`registry`/`build`のスナップショット・サンプルが入ることを確認。`workloadobs`は開発用Prometheusに使用量のrecording ruleが無く`usage rules did not run for enough of the period`で失敗（Helm側の課題、dev未対応）。`database`はdatabase-admin未起動のため収集なし。罠: 全サービス同時起動で、metering-adminが先に上がりソースが502を返すと、保持期間内の全時間（約69時間）が`gap`で確定する（再収集されない）。devでは`dev-bootstrap`後の再起動時に起こりうる**
- [x] e2e（`e2e/metering_usage_test.go`）: 実Postgres・実IAM Authz・fake Prometheus source。収集→`GetProjectUsage`、認可拒否で何も返らないこと、窓内の遅延データの補完、欠測の表示 **（2026-10-23）**

## Phase 5: CLI / SDK / MCP / Web Console

- [x] `sdk/go`と`cli/pkg`に使用量の参照（`paas usage get --project --since --granularity`）。出力は基本単位と、換算した表示の両方 **（2026-10-23）`sdk/go/metering`（`paas.Client.Metering`）と`cli/pkg/metering`（`minerva usage get|meters`）。`--since`は`7d`形式も受ける（既定7日・日次）、`--group-by service`、`--meter`/`--service`。表は`QUANTITY`（基本単位）と`DISPLAY`（core-hours / GiB-hours / minutes）の両方で、欠測の点は`missing`（0にしない）。JSONは基本単位の`quantity`（欠測は`null`）と`display`。換算は`math/big`で、byte_secondsの桁あふれを避ける。表の末尾に「割り当ての積分」と欠測期間数の注記**
- [x] MCP annotation（読み取り専用）。proto annotationからのツール自動生成（ADR-0035）に乗る **（2026-10-23）annotationはPhase 4のprotoに既にあり、`sdk/go`が`metering`を推移的にimportした時点で`metering_get_project_usage`/`metering_list_meters`が登録される。`services/mcp-adapter/register_metering_test.go`で読み取り専用ヒントを確認**
- [x] Web Console: Projectの使用量ページ（メーター別の時系列、サービス別の内訳（積み上げ表示）、期間切り替え、欠測の注記、「割り当て量の積分であり実使用量ではない」旨の説明） **（2026-10-23）`web/console/src/features/usage/`（サイドバーActivityの「Usage」、`/usage`）。期間は24時間（時間別）/7日/30日（日別）/12か月（月別）。1回の`GetProjectUsage`（`group_by=SERVICE`）でメーターごとに積み上げ棒グラフ（SVG）と合計表。使用量の無い期間はサーバーが点を返さないので0として軸を埋め、`complete=false`の期間は破線、データ無しの期間は破線の空枠で0と区別する。換算は`model.ts`（`Number`変換なので2^53超では厳密でないが、表示は有効数字3桁）。`vite.config.ts`のdevプロキシと本番`deploy/helm/traefik/dynamic/routers.yml`に`web-console-metering-admin-api`を追加（`metering_routers_test.go`）。未実施: dev server・実ブラウザでの目視確認（vitest/jsdomのみ）**
- [x] docs-portalへの自動反映 **（2026-10-23）`docs-content`は`generated/`を動的に列挙するので、portalのコード変更は不要。CLI/SDK/MCPを再生成して`generated/cli/minerva_usage*.md`・`generated/sdk/metering.txt`・`generated/mcp/*.json`をコミット対象に（APIリファレンスはPhase 1/4で反映済み）**

## Phase 6: Operator向け

- [x] `proto/paas/metering/v1/metering_platform_admin.proto`（`GetOrganizationUsage`、`ListUsageAcrossProjects`、`ExportUsage`、`GetCollectorStatus`） **（2026-10-23）集計は`usage_daily`（ロールアップ済みの日）から。`GetOrganizationUsage`は合計＋Project別内訳（ページングなし）、`ListUsageAcrossProjects`は1メーターを使用量の多い順（offsetのopaque token）。`ExportUsage`は設計の「NDJSON/CSV」ではなく型付きの`UsageRecord`のサーバーストリームにした（整形はクライアント側。Consoleは`usageRecordsToCsv`）。粒度はDAY（上限732日）とHOUR（31日）。`GetCollectorStatus`は直近7日を`collector_runs`からソース別（`<ソース>/cluster:<id>`、`rollup:daily`を含む）に集計: 最後のok期間・遅れ・failed期間（最大100）・最新のエラー・gap数。数量は欠測を0にしない（`quantity`無し）。`db/meteringrepo`に`OrganizationTotals`/`TopProjects`/`Export`（主キーのキーセット）/`ListSince`**
- [x] ガードは`is_operator`のみ（`DatabasePlatformAdminService`と同じ。信頼済みサービスは通さない）。拒否のテスト第一。内部リスナーにだけ載せる **（2026-10-23）`services/metering/platform_admin_server.go`。全RPC×（識別なし/テナント/信頼済みサービス）の拒否テストを最初に置き、拒否時はどのストアも読まない。`cmd/metering-admin`の:8124（ServiceOperatorServiceと同じ内部リスナー）にだけ載せ、公開muxには載らないことを`http_mux_test.go`で固定**
- [x] `ExportUsage`の監査記録（`metering.usage.export`） **（2026-10-23）`reason`必須（空白のみは不可）。検証後・最初の行を返す前に1件記録（プラットフォームスコープ＝内部Project、metadataにreason・粒度・期間・絞り込み）。`METERING_ADMIN_AUDIT_WRITER_ADDR`未設定なら記録しない（`.env.example`）。source_serviceは既定`metering`**
- [x] Operator Consoleの使用量画面（Organization集計、横断一覧、収集の状態） **（2026-10-23）`web/operator-console/src/features/usage/`（Platform › Usage、`/usage`）。収集の状態・上位Project・Organization集計・理由付きCSVエクスポート。`api-client`に`meteringPlatform`、viteプロキシ追加。未実施: dev server・実ブラウザでの目視確認（vitest/jsdomのみ）**
- [x] Traefikの内部entryPointへのルーティング **（2026-10-23）`deploy/helm/traefik/dynamic/metering-platform-routers.yml`（本番）と`local/`。internal entryPointのみ・ForwardAuth付き・公開routers.ymlに現れないことを`metering_platform_routers_test.go`で固定。未確認: `make dev FEATURES=metering`での通し起動、Host別ではなくパスのみのルーター（他のplatformと同じ）**

## Phase 7: 運用・展開

- [x] 収集の遅れ・欠測・ロールアップの遅れのPrometheusメトリクスとアラート **（2026-10-23）`services/metering/otel_metrics.go`の`RegisterCollectionGauges`が、直近7日の`collector_runs`から毎スクレイプ時に`minerva_metering_collection_{lag_seconds,failed_periods,gap_periods}{source}`を出す（`GetCollectorStatus`と同じ`collectorStatuses`を再利用。`source`は`<ソース>/cluster:<id>`と`rollup:daily`を含むのでロールアップの遅れも同じ系列）。読み取りに失敗したら0ではなく何も出さない。okの期間が無いソースにlagは出さない（0は「追いついている」と読めるため）。エクスポート名は`otel_metrics_export_test.go`で固定。`deploy/helm/prometheus/rules/metering-alerts.yml`（遅れ3時間超・ロールアップ2日超・失敗1時間継続・新規gap・系列欠落）と`.test.yml`、scrapeジョブ`metering-admin`、`chart_test.go`。設計の「行数（パーティション別）」と「ソース別の収集成否のカウンタ」は出していない（`collector_runs`のfailed/gapで足りるため）。**未実施: `promtool test rules`（このWSLにpromtoolが無い。`.test.yml`は未実行）**
- [x] `deploy/helm/metering-admin/`、`db/metering`のマイグレーションJob **（2026-10-23）Deployment（2レプリカ: リーダー＋待機）/Service（8123・8124）/SA/opt-inのNetworkPolicy（Traefik両listener、`prometheusNamespace`指定でtenantポートのみPrometheusにも許可）。DB URLとHydraシークレットは既存Secretのsecret参照、`sources.<名前>`が`METERING_ADMIN_<名前>_USAGE_ADDR`になる。マイグレーションは`metering-admin migrate`サブコマンド（DB URLのみ）を`pre-install,pre-upgrade`フックのJobで実行（`backoffLimit: 2`）。配信プロセスの起動時マイグレーションは、パーティション作成がDDL権限を要するので残した。`chart_test.go`でGREEN。未実施: 実クラスタへのデプロイ、本番イメージのビルド・配布**
- [x] RUNBOOK（収集の欠測が出たときの対処、バックフィルの手順、Prometheus保持期間の要件） **（2026-10-23）`docs/guides/RUNBOOK.md`「Metering Service (operations)」。バックフィルは専用コマンドが無く、tickごとのhorizon（既定72h）による自動収集であること、gapは確定（`closed_at`済みの`usage_hourly`は`WHERE closed_at IS NULL`のため再収集で直らず、ロールアップにも入りうる）であることを明記**

## 別ADR・後続（本計画の対象外）

- 課金・プラン・単価・請求書・決済連携（`usage_hourly`/`usage_daily`を読む別サービス）
- Organization管理者向けの表示（Organization Admin経由の別経路）
- `sys-database-backups`のProject単位配賦（Storage Serviceのプレフィックス別容量の公開が前提）
- 使用量に基づくアラート・上限通知
- egress・ログ量の計測
- 保存先の再検討（行数が約10億を超える、または使用量グラフのp95が目標を超えた場合）

## 既知のギャップ

- 概算の行数（約7,000万行/年）と、Podのrequestsの積分の誤差は未実測。Phase 0とPhase 2のベンチで確認する
- snapshot型は過去のサンプルを後から取り戻せない。サンプリング間隔（約10分）と欠測の閾値は、Phase 2で実測して調整する
- `build`メーターは、終了済みBuildがTTL（`build_ttl.go`）で消えるまでの間しか再取得できない。遅延許容窓（3時間）よりTTLが十分長いことをPhase 2で確認する
- `database_storage`は`storageGB`のままで、`highAvailability`（3インスタンス、PVC 3つ）の倍率を掛けていない。課金の元として正しいかを決める
- KSMチャートの`collectors`は`namespaces`と`pods`だけだが、workloadobsは`kube_deployment_status_replicas_ready`（deployments collector）を読む。今回の`metricAllowlist`には含めていない（現状も出ていないはずで、別途確認が要る）

---

## レビュー由来の項目（2026-11-17 追加）

Product Experience ReviewとWeb Consoleのデザインレビューから、本書の範囲に当たる項目。正本は [`docs/todo/review-followup-implementation-todo.md`](review-followup-implementation-todo.md) で、状態はそちらで管理する。ここは索引で、本書の既存の項目は変更していない。

- **DES-20** 削除猶予中・削除済みのProjectの利用量と稼働の扱いを決める
- **IMP-27** Meteringの収集を直す
- **IMP-49** 削除済みProjectの利用量を読めるようにする

## Architecture Review由来の未完了項目（索引）

正本は [`docs/todo/review-followup-implementation-todo.md`](review-followup-implementation-todo.md)。状態はそちらで管理し、ここは本書の範囲に当たる未完了項目への索引（2026-11-21、DOC-05）。本書の既存の項目は変更していない。

- IMP-27 Meteringの収集の修正
- TST-11 Meteringのgapの確認

## OCI の 3 クラスタ環境での確認（2026-11-28）

詳細は [検証の TODO](./multicluster-cloud-test-env-implementation-todo.md) の「Phase 5 の記録」。

- **確認できた:** 04:00Z の期間の収集が build、database、registry、storage、w1 の workloadobs で成功した。
- **間接的な確認:** `/api/v1/status/flags` の読み取りは、失敗時の警告が150分間に1件も無いことから読めていると判断した。
- **確認できなかった:** w2 の workloadobs の成功の記録（その期間に w2 のワークロードが無かったためと推定。未確認）。
