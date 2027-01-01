# Volume 実装TODO（段階1: RWO、Application単独）

決定は[ADR-0176](../adr/0176-volumes-are-environment-resources-owned-by-tasks-and-mounted-into-applications-and-workspaces.md)（accepted、2026-12-19）。このTODOは**段階1だけ**を扱う。段階2（RWX、Workspaceへのマウント）は[volume-rwx-implementation-todo.md](./volume-rwx-implementation-todo.md)（2026-12-19作成。スパイクは条件付き、[結果](../spikes/volume-rwx-spike-results.md)）。

進め方: 各Phaseは先にテストを書く（RED）。RPCは**認可拒否のテストを最初に**書く。互換性維持は不要（pre-release）。実装は`Database`（CRD、`environment_database_quota.go`のQuota加算、[database-service-implementation-todo.md](./database-service-implementation-todo.md)）と、同じサービスに同居する`Job`（`services/application/job_service.go`）を雛形にし、重複が実際に出た所だけ共通化する。

状態（2026-12-19）: Phase 5はe2e・devcluster・Kind組み込みまで完了（残りは`close_task`・本番StorageClassの確認）。Phase 0・Phase 1完了。Phase 2（API）はVolumeService・マウント検証・クォータ・Environment削除・3言語のSDKラッパーまで実装済みで、Phase 2は完了。Phase 3（計量）は実装済み。Phase 4はCLI・MCP・Web Consoleまで完了。Phase 4は完了（マニフェストの名前参照も含む）。次はPhase 5（実機・e2e）。ADR-0176は承認済み（accepted）。

## 段階1の範囲（ADR-0176の決定2）

- 2026-12-19に、拡張とJobへのマウントを段階1へ足した（下の「着手前に決めること」）。ADR-0176の決定2との差は、Phase 2の文書更新でADRに追記する。
- Applicationに1つ以上マウントできる。**レプリカは1に限る**。複数レプリカ、カナリア、Blue/Greenとは併用できず、作成時に拒否する。（2026-12-31に、すべてRWXなら複数レプリカを許す形に[ADR-0191](../adr/0191-applications-with-only-rwx-volumes-may-run-several-replicas.md)で変更。）
- 停止（ADR-0086）しても残る。削除保護を持つ。バックアップは提供しない。データベース用途には使わない。
- Workspaceにはマウントしない（段階2）。
- 既定は無効（PVC 0のまま）。Volumeを作った分だけQuotaに加算する。
- StorageClassはプラットフォームで1つ。マルチクラスタでは作成時にクラスタを決めて固定する（ADR-0097）。

## 着手前に決めること

- [x] ADR-0176を承認する（2026-12-19。`Status: accepted`、索引も更新済み）
- [x] 容量の既定値と上限（2026-12-19決定: 1個あたり10GiB、Environmentあたり合計50GiB。根拠の計測なし。実測後に変えられるよう定数にする）
- [x] Volumeの使用中の扱い（2026-12-19決定）: Applicationが参照している間の`DeleteVolume`は`FAILED_PRECONDITION`で拒否する。削除保護とは別の検査として並べる
- [x] 容量の変更（2026-12-19決定）: **拡張だけ段階1に含める**（縮小は拒否。`size_gb`は増加のみ許す）。`allowVolumeExpansion`のStorageClassが前提。Phase 0でKindのStorageClassが拡張できるかを確かめ、できなければ実クラスタだけで検証する。Quotaの`requests.storage`は拡張後の容量で再計算する
- [x] 参照の形（実装済み、Phase 1）: `Application`のspecに`volumes: [{volume_id|name, mount_path}]`を足す。`mount_path`の禁止先（`/`、`/proc`、`/etc`など）を決める
- [x] Volumeを付けられる種別（2026-12-19決定）: **Applicationに加えてJobにも付ける**。Jobは並列度1に限り、再試行のPodが旧Podの終了を待つ点（RWO）をPhase 0で測る。Functionには付けない
- [x] Job固有の決定（2026-12-19）: 同じVolumeを参照するJobの実行が重なる場合、およびApplicationが使用中のVolumeをJobが参照する場合は、**作成時に拒否する**（直列化はしない。状態を持たず検証だけで済ませる）。スケジュール実行の重なりは、Jobの既存の並行ポリシーに従いスキップを既定にする（実装前に現行のポリシーを確認する）
- [x] `mount_path`の禁止先（2026-12-19決定）: 絶対パスのみ。`/`、`/proc`、`/sys`、`/dev`、`/etc`、`/var/run`とその配下、`..`を含むパス、同一対象での重複を拒否する。厳しめに始め、後から緩める

## Phase 0: 前提の確認

- [x] （2026-12-19、Kind）RWOのPVCが作れる（`standard`=`rancher.io/local-path`、`WaitForFirstConsumer`）。PVCは最初のPodがスケジュールされるまで`Pending`のまま、その後`Bound`になる。**Volumeのstatusは、未使用の間`Pending`でも異常ではない**ので、`Pending`の理由に「最初の利用待ち」を出す（Reconcilerで決める）
- [ ] 実クラスタ（本番のStorageClass）でも同じことを確かめる。Phase 5の実機確認に含める
- [x] （2026-12-19、Kind）gVisor・非root（runAsUser 10001、`fsGroup`あり、capabilities全drop）のPodでRWOのPVCに書き込め、Podを作り直しても（約3秒）データが残る。Pod specには`fsGroup`を必ず入れる（実クラスタのStorageClassは`local-path`のような0777ではない）
- [x] （2026-12-19、Kind）`require-restricted-pod-security`は`persistentVolumeClaim`のvolumeを許可している。PSS baselineも通った。`persistentvolumeclaims`のResourceQuotaはPVC作成時に効く（上限超過は`Forbidden`）。追加の規則は不要。ただしVAPが許すのはPod側の参照だけで、`confine-controller-writes`が`volumes`・`persistentvolumeclaims`の書き込みをorchestratorに許すかはPhase 1のworkload-rbacで確かめる
- [ ] **拡張はKindでは検証できない**: `standard`は`allowVolumeExpansion: false`で、PVCのリサイズは`Forbidden`になる。実クラスタのStorageClassで拡張できることを確かめ、Kindでは拒否の経路だけをテストする。（2026-12-19、Kind実機）`e2e/devcluster/volume_test.go`の`TestVolume_ExpansionTheStorageClassRefusesIsReported`で、拡張を拒否するStorageClassでは`ResizeFailed`が出てVolumeは`Failed`にならないことを確認。拡張そのものは実クラスタが必要。※2026-12-19決定: application-adminはStorageClassを読まず、`UpdateVolume`は拡張を受け付ける。拡張できないクラスタでは、Reconcilerがstatusの理由を`ResizeFailed`にする
- [ ] ノード障害時の挙動（Kindの`local-path`のPVはノードに固定されるので、ノード障害は再現できない。実クラスタで測る）: RWOのPVCを使うPodは、`Recreate`でも旧Podが消えるまで新Podが起動できない。停止・更新の所要時間を実測して、設計に書く

## Phase 1: `Volume` CRDとReconciler

- [x] （2026-12-19）`apis/paas/v1beta1/volume_types.go`とCEL検証（`size_gb`の範囲、`spec.name`と`size_gb`の不変、`storageClass`は利用者に指定させない）。`make generate-crds`。`volume_crd_test.go`（envtest） ※`size_gb`の上限（10GiB・合計50GiB）はCRDでなくApplication Serviceの定数で強制する。拡張は実クラスタ対応（Kindは拒否経路のみ）
- [x] （2026-12-19）`VolumeReconciler`: PVCの作成と収束、statusの更新（`phase`/`conditions`、`Pending`の理由）。削除保護のfinalizer。PVCは`Volume`をownerにして、Volumeが消えるとPVCも消える。`volume_reconciler_test.go`（fake）と`volume_envtest_test.go` ※fakeのテストまで。`volume_envtest_test.go`（実API serverでの収束）は未作成。PVCのStorageClassは`PLATFORM_VOLUME_STORAGE_CLASS`（`Config.VolumeStorageClass`）で、Helm chartへの値は未配線
- [x] （2026-12-19）`ApplicationReconciler`/`ReleaseReconciler`のPod生成にマウントを足す（`volumes`・`volumeMounts`）。レプリカ1と`Recreate`を強制する。**Volumeを使うApplicationは、スケーリングが1以外・カナリア・Blue/Greenを選べない**ことをCRDのCEL（または検証）で拒否する。純関数のテーブル駆動テスト ※`ApplicationSpec.volumes[{volumeRef, mountPath}]`。CELで`mountPath`の禁止先・重複・レプリカ1を拒否（`volumeRef`の一意は`listType=map`、`mountPath`の重複は単純なrule。ネストした一意性ルールはCELのコスト上限を超える）。Deploymentは`Recreate`と`fsGroup`（65532、`OnRootMismatch`）を付け、Canaryは`VolumeStrategyUnsupported`でFailedにする。Job側のマウントは未実装（下の項目）
- [x] （2026-12-19）Jobへのマウント（2026-12-19に段階1へ追加）: `JobSpec`に`volumes`を足し、`job_workload.go`のPodに`volumes`・`volumeMounts`・`fsGroup`を付ける。並列度1、同じVolumeを使うJobの実行の重なりとApplication使用中の拒否（作成時、API側）、スケジュール実行の重なりは既存の並行ポリシーでスキップ。CELで禁止先を拒否する。テーブル駆動テストを先に書く ※実装済み: `JobSpec.volumes`、CELで禁止先・`mountPath`重複・`concurrencyPolicy: Allow`との併用を拒否、CronJobは常に`Forbid`。manualの実行の重なりとApplication使用中の拒否はPhase 2のAPI検証で行う
- [x] （2026-12-19）`volume_envtest_test.go`（実API serverでVolumeがPVCに収束し、削除でPVCごと消えること。実行して通過を確認）
- [x] （2026-12-19）停止・再開（ADR-0086）で、Volumeが残り、再開時に同じVolumeが繋がること ※停止中のDeploymentにもマウントが残ることをテストで固定（`buildDeployment`）。再開の通し確認はPhase 5のe2e
- [x] （2026-12-19）Environment ResourceQuotaへの加算（`environment_volume_quota.go`、`addVolumeQuota`。`persistentvolumeclaims`と`requests.storage`。停止中も満額）。VolumeのWatchでEnvironmentに伝わること ※`environment_volume_quota.go`とenvtestで確認済み。拡張後の容量は`spec.sizeGB`で数える
- [x] （2026-12-19）workload-rbac（`deploy/helm/workload-rbac/templates/orchestrator.yaml`に`volumes`と`persistentvolumeclaims`の権限） ※orchestratorにvolumes・PVCの権限を足し、`volume_rbac_test.go`で固定。`confine-controller-writes`はorchestratorとPVCを対象にしないので変更不要
- [x] （2026-12-19）Taskとの関係: TaskのEnvironment内のVolumeは、Namespace削除で消える（追加の実装なし）。削除保護のあるVolumeがあるEnvironmentは、`DeletionBlocked`で残り、Taskが理由を示す（Databaseと同じ作法。ADR-0157）。このテストを足す ※Namespace削除でVolumeが消える点はCRD側に追加実装なし。`DeletionBlocked`は、Databaseと同じく各サービスの`OnEnvironmentDeleted`が決める（`services/database/environment_delete.go`が雛形）ので、テストはPhase 2の`OnEnvironmentDeleted`の項目で足す

## Phase 2: API（Application Service）

- [x] （2026-12-19）`proto/paas/application/v1/volume.proto`（`VolumeService`: Create/Get/List/Update/Delete）と`buf generate`。`Application`に`volumes`（マウントの指定）を足す。MCPの`description`を英語で書く（レプリカ1の制約、削除でデータが消えること、バックアップが無いこと、Databaseを使うべき用途）
- [x] （2026-12-19）IAMの権限カタログ: 既存の`application.<リソース>.<動作>`に合わせて`application.volumes.read`・`write`・`delete`と、マウント用の`application.volumes.mount`（Application・Jobへのマウントで検査）。**RPCが検査するキーだけ**を宣言する。段階2の`volume.mount-workspace`は段階1では宣言しない ※`CreateVolume`と`UpdateVolume`は`write`、一覧・取得は`read`
- [x] （2026-12-19）各RPCの認可拒否テスト（RED第一）→ `CheckPermission`ガード。IAM Authzに届かない時も拒否する（fail-closed）
- [x] （2026-12-19）`CreateVolume`/`Get`/`List`/`Update`/`Delete`、ページング、名前の一意性、入力検証。`DeleteVolume`は参照中と削除保護で拒否する。クラスタの選択と固定（ADR-0097）
- [x] （2026-12-19）`CreateApplication`/`UpdateApplication`の検証: `volumes`の参照先の存在、同じEnvironmentであること、`mount_path`の禁止先、レプリカ1・カナリア・Blue/Greenの併用拒否（作成時と更新時の両方。更新で`scaling.maxReplicas`を上げる場合も拒否）
- [x] （2026-12-19）クォータ: `ReserveQuota`（ADR-0097）に種別`volume`を足し、容量で重み付けする。`project_quotas.kind`のCHECK制約はマイグレーションを直接編集する（pre-releaseの方針）。Project単位の個数と合計容量の上限 ※2026-12-19決定: 容量による重み付けはせず、種別`volume`は1個=1ユニットでcapacity_unitsへ加算。Project上限は個数のみ（20個、application-adminがCRDを数える）。GiBの上限はEnvironment単位（50GiB）。Phase 3以降で実測して見直す
- [x] （2026-12-19）監査ログのrecorder配線（`volume.create/update/delete`、`application.volume.mount`）
- [x] （2026-12-19。Taskの`DeletionBlocked`は汎用経路で、Volume拒否は`volume_service_test.go`と`service_operator_server_test.go`の写像で固定済み）`OnEnvironmentDeleted`と`OnProjectDeleted`でVolumeを片付け、クォータの予約を返す（Databaseと同じ経路）。削除保護のVolumeが残る場合、`OnEnvironmentDeleted`は拒否する。`OnProjectDeleted`はDatabaseと同じく保護を無視して消す（2026-12-24決定）。Taskの`DeletionBlocked`（削除保護のVolumeがあるEnvironmentはTaskが理由を示して残る）のテストもここで足す
- [x] （2026-12-19）`docs/design/application-execution-design.md`に3.7を足し、`agent-platform-design.md`の記述を直した

## Phase 3: 計量（Metering）

- [x] （2026-12-19）`docs/design/metering-service-design.md`に、Volumeの容量（GiB・時間）を計量項目として足す。停止中もPVCは残るので計上を続ける
- [x] （2026-12-19。単体・chart・routerのテストまで。実クラスタ未確認）collectorの実装: メーター`volume_storage`（snapshot型、`service=application`）、ソース`application`。`application-admin`の内部リスナーに`UsageSourceService`を載せた（`services/application/volume_usage_source.go`。`spec.sizeGB`の合計で、停止中・未マウントも計上）。Traefikの`usageSources`・router（dev/Helm）・stack-values・dev-bootstrap・`.env.example`・Operator Consoleのメーター一覧を配線。snapshot型なので`avg_over_time`の罠は無関係（[metering-service-implementation-todo.md](./metering-service-implementation-todo.md)）

## Phase 4: CLI・SDK・MCP・Console

手順は`docs/CONTRIBUTING.md`の「Changing the API: keep every SDK in step」。protoの変更と**同じコミットで、3言語（`sdk/go`、`sdk/typescript`、`sdk/python`）を直す**。共通の挙動は`docs/design/sdk-common-behavior.md`と`sdk/testdata/`で固定する。

- [x] （2026-12-19、Phase 2のprotoと同じ変更で）`sdk/go`、`sdk/typescript`、`sdk/python`に`VolumeService`のラッパー。`Application`/`Job`の`volumes`は生成コードに含まれる。ラッパーを足したので`rpc-coverage.json`の変更は不要。TypeScript・Pythonのラッパー単体のテストは未
- [x] （2026-12-19）CLI（`minerva volumes create/get/list/update/delete`。`applications create/update`と`jobs create/update`の`--volume name-or-id:/path`、繰り返し可、updateは全置換）。`cli/pkg/application/volumes.go`、テストは`volumes_test.go`
- [x] （2026-12-19）MCP: `volume.proto`の`description`と`DeleteVolume`の`destructive: true`・`confirm_field: volume_id`はPhase 2で記載済み。追加の実装なし
- [x] （2026-12-19）Web Console: `web/console/src/features/volumes`（一覧・作成・容量の拡張・削除保護の切替・削除。環境のナビに「ボリューム」）。ApplicationはSettingsの「ボリューム」節（`updateMask: volumes`、全置換）、Jobは作成・編集フォームのマウント欄。削除保護とレプリカ1・バックアップ無しの制約を画面に出す。`PENDING/WaitingForFirstConsumer`は「初回の利用待ち」と表示。Applicationの作成ダイアログにはマウント欄を置かず、作成後の設定で付ける ※実ブラウザでの目視確認は未実施
- [x] （2026-12-19）宣言的apply（[declarative-apply-implementation-todo.md](./declarative-apply-implementation-todo.md)）に`Volume`種別を追加（`sdk/go/manifest`: 作成・更新・削除・照会・export・describe。置換はデータが消える種別として警告し、削除は名前の再入力を要求）。`labels`が無いので`--prune`の対象外 ※（2026-12-19）ApplicationとJobのマニフェストは`volumes[].volumeId`（Jobは`settings.volumes[]`）にVolumeの名前を書く（Configの`kvRefs`と同じ。`configrefs.go`）。applyでidへ解決し、同じapplyで作るVolumeにも付けられる。依存順・export（id→名前、無いVolumeを指すものは警告してスキップ）・テストまで
- [x] （2026-12-19）docs-portal: `web/packages/docs-content/content/volumes.md`を追加（使ってはいけない用途、データが消える条件、上限、マウント）。CLI・MCP・SDKの生成リファレンスを`make docs`相当で再生成した

## Phase 5: 実機確認とe2e

- [x] （2026-12-19）e2e/volume_lifecycle_test.go（envtest＋実Postgres、5件通過）: 作成→PVC（Pending/WaitingForFirstConsumer）→Applicationのマウント→2つ目の保持者とレプリカ2の拒否→保護と使用中の別々の拒否→解放して削除→クォータ返却とPVC finalizer、Environment容量上限（50GiB）、Project単位の個数上限（20）、認可拒否、Environmentの削除が削除保護で止まること（Projectの削除は、2026-12-24からは保護を無視して消す） ※書き込み・停止・再開は実Podが要るので下のdevclusterで確かめる
- [x] （2026-12-19）e2e/devcluster/volume_test.go（Kindの実PVC、通過）: スタックのOrchestratorがPVCを作り、gVisor・非root・`fsGroup`のPodが書き込め、Podを作り直してもファイルが残る。レプリカ2のApplicationは拒否される ※Application経由のDeployment（イメージ更新）ではなく、Orchestratorと同じPod設定の素のPodで確認した。Application→Releaseの通しは未確認
- [x] （2026-12-19、コード確認）Taskの`close_task`で、TaskのEnvironmentのVolumeが消えること ※`TaskSweeper`は通常のEnvironment削除（`DeleteEnvironment`→各サービスの`OnEnvironmentDeleted`）をそのまま呼ぶ（`services/project/task_sweeper.go`）。Volumeの削除と削除保護による拒否（Taskが理由を示して残る）は、上のEnvironment削除のe2eで確認済み。Task経由の通し実行は未実施
- [x] （2026-12-19）Kind stackへの組み込み: `stack.sh up`（paas-crdsでVolume CRD、Traefikのルート）と`redeploy.sh orchestrator application-admin`で反映し、上のdevclusterテストが通過。※（2026-12-19）`make dev-stack-bootstrap`を実行し、CLIでKindに対して`volumes create/list/update/get/delete`を通した（未使用の間は`WaitingForFirstConsumer`、拡張は`ResizeFailed`、削除は`--yes`が要る）。罠: Kindの既存DBの`project_quotas_kind_check`は古いままなので`volume`の予約が`unknown quota kind`のINTERNALになる。マイグレーションを直接編集しても適用済みのDBには効かないので、dev DBは手で制約を差し替え、`redeploy.sh project-admin`が要る
- [ ] 実クラスタ（本番のStorageClass）での確認と、容量計画（PVC数、`requests.storage`の合計）

## 対象外（段階2以降）

- RWX、Workspaceへのマウント、`volume.mount-workspace`、`task_id`による所有（ADR-0176決定4・5・6）。gVisorのスパイクの合格が前提
- Volumeのバックアップ・スナップショット・移動・拡張
- 複数レプリカのApplicationがRWXを共有する使い方（ADR-0176の未決）
