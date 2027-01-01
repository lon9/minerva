# Database Service 実装TODO

設計は[database-service-design.md](../design/database-service-design.md)、決定は[ADR-0116](../adr/0116-database-service-cloudnativepg-dedicated-postgres-per-database-crd.md)〜[ADR-0118](../adr/0118-database-backup-pitr-via-barman-cloud-plugin-to-storage-system-bucket.md)（いずれもaccepted。2026-10-17にPhase 0の実測を反映）。

進め方: 各Phaseは先にテストを書く（RED）。`database-admin`の各RPCは**認可拒否のテストを最初に**書く（過去のProject/IAM Adminの認可欠落の再発防止）。互換性維持は不要（pre-release）。

## Phase 0: スパイク（実機確認）

`make dev FEATURES=application`のkind上で確認し、結果は[database-service-spike-results.md](../spikes/database-service-spike-results.md)にまとめた（2026-10-17実施。手順は`scripts/spike/database/`）。

- [x] D1: CNPG operator（最新の安定版）がkindで動き、`Cluster`が1インスタンス/3インスタンスで起動する。NetworkPolicy（標準NetworkPolicy）で同一Namespaceのワークロードだけ5432に届くことを確認
- [x] D2: 最小構成のフットプリント実測（`db.nano`相当のrequests/limits、`shared_buffers`、アイドル時のメモリ/CPU）。ADR-0116 Riskの数値を確定し、設計書4章のプラン表を更新
- [x] D3: runc対gVisor（runsc）でpgbenchのTPSとfsyncレイテンシを比較し、ADR-0116 Decision 7（DB Podはgvisorを使わない）を確定
- [x] D4: declarative hibernation（`cnpg.io/hibernation`）の挙動（PVC保持、復帰時間、HA構成での扱い）
- [x] D5: Barman Cloud Pluginで、WALアーカイブ＋ベースバックアップをdevのSeaweedFS S3へ書き、PITRで新Clusterとして復元できる。マルチパート・パススタイル・リージョン指定の互換、資格情報のスコープ粒度（ADR-0118 Risk）
- [x] D6: TLS（サーバー証明書、`hostssl`のみ、`verify-full`）と、`enableSuperuserAccess: false`での所有者ロールの権限範囲（`CREATE EXTENSION`の許可リスト、ファイルシステム系の拒否）
- [x] D7: Functionの急なスケールアウトでの接続枯渇の再現と、CNPG `Pooler`（PgBouncer）の最小フットプリント（設計書9章のプーラ判断）
- [x] D8: in-placeメジャーアップグレード（例: 16→17）のダウンタイムとロールバック手順
- [x] D9: ボリューム拡張（対応するStorageClassでPVC拡張が反映されるか）
- [x] D10: Pod数・PVC数のスケール計測（1クラスタに何個のDatabaseを載せられるか）。共有Postgresプランを後から足すかの判断材料
- [x] ADR-0116〜0118を実測に合わせて更新し、acceptedにする（2026-10-17。ADR-0117にはPhase 1で分かったNetworkPolicyの粒度・Quota PVCの罠も追記）

## Phase 1: `Database` CRDと`DatabaseReconciler`

2026-10-17完了（未コミット）。CNPGのCRDは実物ではなく、envtestでは最小のスタンドイン（任意のspec/statusを受ける）。実operatorでの結合は`make dev FEATURES=application`のkindで未確認（下の「既知のギャップ」）。

- [x] `apis/paas/v1beta1/database_types.go`とCEL検証（許可値、`version`と`storageGB`の単調増加、`restoreFrom`の不変、プランごとの`storageGB`上限）。`make generate-crds`
- [x] CRDのテスト（`database_crd_test.go`、envtest）
- [x] 純関数`buildCluster(spec)`（プラン→resources/parameters、HA→instances、bootstrap、`pg_hba`、`enableSuperuserAccess: false`）のテーブル駆動テスト（`database_cluster_test.go`）。`buildScheduledBackup`・`buildDatabaseNetworkPolicy`も同ファイル
- [x] `DatabaseReconciler`: CNPG `Cluster`・NetworkPolicy・ScheduledBackupの生成と収束、statusの更新（`phase`/`endpoint`/`readyInstances`/バックアップ時刻）。`database_reconciler_test.go`（fake）と`database_envtest_test.go`（実apiserver）。`cmd/orchestrator`に`PLATFORM_DATABASE_*`と登録（`DatabaseEnabled`）を追加。ScheduledBackupとBarmanプラグインは`PLATFORM_DATABASE_BACKUP_OBJECT_STORE`設定時のみ（`ObjectStore`の作成はPhase 4）
- [x] hibernation（`suspended`）。`Stopping`/`Stopped`/`Starting`を`cnpg.io/hibernation`条件で判定
- [x] ストレージ拡張、プラン変更、HA切替。Clusterのspecを書き換え、未拡張のPVCは`Updating`（理由`Resizing`）。`StorageClass.allowVolumeExpansion`の事前確認は`UpdateDatabase`（Phase 2）
- [x] 削除（finalizerでCNPG `Cluster`を消し、PVCが消えるまで`Deleting`で待つ）。`deletionProtection`の強制は`database-admin`（Phase 2）

## Phase 2: `database-admin`（gRPC・認可・クォータ・監査）

2026-10-17完了（未コミット）。`services/database`は単体94%、e2eはenvtest（実apiserver・実CEL）＋実のproject_quotasで通した。残りは**通知**と**Environment ResourceQuotaのPVC**（下の「既知のギャップ」）、e2eの「接続」。実operatorでの結合は未確認（Phase 1と同じ）。

- [x] `proto/paas/database/v1/database.proto`（`DatabaseService`: Create/Get/List/Update/Delete/Stop/Start）と`database_platform_admin.proto`、`buf generate`。接続情報・資格情報・バックアップ・復元・利用量のRPCは、それぞれPhase 3/4で足す
- [x] IAMの権限カタログ登録（`services/database/permissions.go`）。権限は`ServiceOperatorService.DescribeCatalog`経由でIAMに届く（Functionなど他のexec系サービスと同じで、`seed-iam-permissions`には載せない）。**RPCが検査するキーだけ**を宣言した（`database.create/get/list/update/delete`。`update`は`StopDatabase`/`StartDatabase`も守る）。`database.credentials.read/rotate`と`database.restore`は、検査するRPCと一緒にPhase 3/4で足す（宣言だけして強制しないキーを作らないため）。reader: get/list、writer: create/update/delete
- [x] 各RPCの認可拒否テスト（RED第一）→ `CheckPermission`ガード。全RPCが先頭で`project_id`に対して検査する。IAM Authzに届かない時も拒否する（fail-closed）。`connect_server_test.go`の先頭のテスト
- [x] `CreateDatabase`/`Get`/`List`/`Update`/`Delete`/`Stop`/`Start`、`pkg/apipage`のページング。`UpdateDatabase`は`update_mask`（`display_name`/`version`/`plan`/`storage_gb`/`high_availability`/`deletion_protection`。`suspended`は専用RPC）。`DeleteDatabase`は`deletionProtection`が真なら`FAILED_PRECONDITION`。`UpdateDatabase`の事前確認: ストレージの縮小・プランの上限超過・バージョンの後退は`INVALID_ARGUMENT`、ストレージ拡張は既定（または`DATABASE_ADMIN_STORAGE_CLASS`）のStorageClassが`allowVolumeExpansion`でなければ`FAILED_PRECONDITION`、メジャーバージョンを上げるのは`status.lastSuccessfulBackup`があるときだけ（無ければ`FAILED_PRECONDITION`）。既定バージョンは17
- [x] クォータ: ①`ReserveQuota`（ADR-0097）には種別`database`で**Database 1個＝1単位**を載せた（`projectrepo.QuotaKindDatabase`。`project_quotas.kind`のCHECK制約もマイグレーションに足した）。重みはプラン・HAによらず一律で、Pod数を数える容量計画（Phase 6）が済むまで仮置き。②Database数・合計ストレージ・HA数の**Project単位の上限**は`database-admin`が自分で強制する（`DefaultLimits`: 10個・500GB・HA 3個、`DATABASE_ADMIN_MAX_*`で変更）。`ReserveQuota`はクラスタ容量の単位しか持たず、GBやHAを数えられないため。上限の判定は、同じProjectのDatabaseをクラスタ全体からラベルで集めて合計する。更新では「大きくなる変更」（ストレージ拡張・HA有効化）だけを上限と突き合わせ、保護の解除などは上限超過中でも通す
- [x] `ServiceOperatorService`（`OnProjectServiceEnabled`は`project.environment.reader`を自己付与、`DescribeCatalog`、`handles_project_deletion: true`）と`OnProjectDeleted`（`ProjectDatabaseDeleter`: Projectの全Databaseを`deletionProtection`に関わらず削除し、終わるまで`IN_PROGRESS`。複数クラスタ対応。クォータはProject Service側が解放する）。依存は`iam`（HARD）のみ。Applicationとの依存順は、`database_ref`が入るPhase 3でApplication側に宣言する
- [x] 監査ログのrecorder配線（`database.database.create/update/delete/stop/start/force_stop`。`update`には`changed_fields`、メタデータに`deletion_protection`を残す）。命名は設計書10章の`database.created`等ではなく、既存サービスと同じ`service.resource.verb`（audit-log-design.md 4.1節）に揃えた
- [x] **通知のrecorder配線**（2026-10-17）: `DatabaseReconciler`が遷移時に1回だけ`ScopeProject`で記録する（`database_notify.go`）。`database.provisioned`（初回Ready）、`database.failed`（Clusterが復旧不能）、`database.backup_failed`（`BackupHealthy`が初めてFalse）。**見つけて直した**: fan-outは送信元の認証済みサービス名から`<source>.notifications.receive`を導くが、Orchestratorは`orchestrator`として送るのに、そのキーはどこにも宣言されておらず、IAMが未知キーで失敗するため、Applicationのロールアウト通知もFunctionの通知も誰にも届いていなかった。`application.PermissionOrchestratorNotificationsReceive`（`orchestrator.notifications.receive`、writer tier）をApplication Serviceのカタログに宣言した。使われていなかった`function.notifications.receive`は削除。実Postgres・実IAM Authz・実notification-worker ingestを通すe2e（`e2e/orchestrator_notification_fanout_test.go`）で、書き込み権限者にだけ届くことを確認し、宣言を外すと誰にも届かないことも確かめた
- [x] `DatabasePlatformAdminService`（`ListDatabasesAcrossProjects`: 全クラスタを集めてクラスタ・Namespace・名前順にページング、到達できないクラスタがあれば部分一覧ではなくエラー。`ForceStopDatabase`: 所有者と同じ停止を運営の権限で行い、Projectの監査ログに`force_stop`を残す）。ガードは`requireTrustedSystemService`ではなく**Operator（`is_operator`）のみ**（`ApplicationPlatformAdminService`と同じ。運営の画面から使うため。信頼済みサービスは通さない）。内部リスナーにだけ載せる。Traefikへのルーティングは、Operator Console（Phase 5）と一緒に足す
- [x] `cmd/database-admin`（`DATABASE_ADMIN_*`、既定ポート8119/8120）、Procfile/Makefile（`make dev FEATURES=database`）/`.air/database-admin.toml`のopt-in、`dev-bootstrap.sh`（`database`をtrusted system serviceに登録）、`.env.example`、Traefikのローカルルーター（テナント`DatabaseService`と`database-operator.localtest.me`）。`FEATURES=application`には**入れない**（CNPG operatorが要る。`make dev-cluster-up FEATURES=database`で入れる）
- [x] e2e（`e2e/database_lifecycle_test.go`）: 作成→プロビジョニング→READY→停止→STOPPED→再開→READY→拡張（StorageClass無しは拒否、あれば実CELが通る）→保護中の削除拒否→保護解除→削除→finalizerで消滅。Project上限と実`project_quotas`、認可拒否で何も作られないこと、`OnProjectDeleted`の`IN_PROGRESS`→`DONE`。CNPGは実物ではなく、Clusterのstatusをテストが書く。**「接続」（実Postgresへ繋ぐ）は未検証**（実operatorが要る）

## Phase 3: 資格情報の注入（Application/Function連携）

2026-10-17完了（未コミット）。実operatorでの結合と「実際にDBへ接続して読み書き」は未検証（Phase 1/2と同じ。下の「既知のギャップ」）。

- [x] `GetConnectionInfo`（パスワードなし、`database.get`）・`ReadDatabaseCredentials`（`database.credentials.read`、呼び出しごとに`database.credentials.read`を監査、イベントに秘密を載せない）・`RotateDatabaseCredentials`（`database.credentials.rotate`、`database.credentials.rotate`を監査）。`services/database/credentials.go`。両権限はwriter tier（読み取りtierにパスワードを渡さない）。CNPGが`<id>-app`/`<id>-ca`を作る前は`FAILED_PRECONDITION`（`ErrCredentialsUnavailable`）。Rotateは`<id>-app`の`password`と、それを含む`uri`/`jdbc-uri`/`pgpass`を旧パスワードの置換で書き換える
- [x] ローテーションをPostgresに効かせるため、`buildCluster`に`spec.managed.roles`（`app`、`passwordSecret: <id>-app`）を追加。これが無いとCNPGはinitdb時にしかパスワードを設定せず、Secretの更新がDBに届かない
- [x] Config/Secretsの`database_ref`: `ConfigRevisionSpec.databaseRefs`（`name`/`databaseID`/`key`、`key`は`uri/host/port/dbname/user/password/ca.crt`のenum、`name`をlistMapKey）、`config.proto`の`DatabaseRef`、`CreateConfigRevision`の検証（変数名・id形式・key許可値・data/secrets/他refとの重複・**同一Environment内にDatabaseが存在すること**）。値はCRD・API・Config Serviceのどこにも入らない
- [x] Pod環境変数への展開: Application/Function/Jobが共有する`buildEnv`が`databaseRefs`を`secretKeyRef`（`<id>-app`の`username`等、`ca.crt`は`<id>-ca`）に展開する。Releaseのリテラルenvが勝つ（既存の`data`と同じ規則）。FunctionVersionはConfigRevisionを固定するため、ローテーション後は新しいFunctionVersionが要る（Rotateの応答`referencing_config_revisions`で伝える）
- [x] 参照中のDatabaseの`DeleteDatabase`・`RotateDatabaseCredentials`は、`database_refs`で参照するConfigRevision名を応答の`referencing_config_revisions`で返す（拒否はしない）
- ~~NetworkPolicy用のワークロードラベル付与~~: 不要になった。Environment Namespaceの`allow-same-namespace`が5432を既に許すため（ADR-0117）
- [x] サービス依存グラフ（ADR-0075）: `database_ref`を持つのはConfigなので、Configが`database`に**SOFT**依存を宣言する（Application側ではない）。Databaseは`iam`のみHARD。Databaseを有効化していないProjectでもConfigは使える
- [x] プーラ（`pooler: true`）: **v1では提供しない**（スパイクD7: 35MiB/Poolerで200接続を捌けるが、transaction poolingはセッション状態を壊し、接続先が`<id>-pooler`に変わる）。Functionの急なスケールアウトで接続枯渇が実際に出たら、opt-inの`pooler`を足す
- [x] e2e（`e2e/database_credentials_test.go`、envtest）: プロビジョニング中は`FAILED_PRECONDITION`→Secret作成後に接続情報（パスワードなし）→実CRDスキーマ・CELでConfigRevisionに`databaseRefs`→無いDatabaseの参照は拒否→Rotateで新パスワードが`ReadDatabaseCredentials`に反映、参照ConfigRevisionが応答に載る→権限の無い呼び出しは何も読めない
- [x] e2e: Applicationから実際にDBへ接続して読み書きする（2026-10-29 `TestDatabase_WorkloadPodReadsAndWritesThroughSecretRefs` PASS、2026-10-30 `minerva-samples`の`applications/database`を本物のApplicationとして通した。詳細は[kind-stack-database-implementation-todo.md](./kind-stack-database-implementation-todo.md) Phase 4）
- [x] CLI/SDK/MCP/Consoleの`database_refs`・接続情報・資格情報の操作はPhase 5（2026-10-17完了、下のPhase 5節）

## Phase 4: バックアップ・復元・観測

2026-10-17一部完了。Orchestrator側（`ObjectStore`の生成、26時間超の検出）とdatabase-admin側（バックアップ/復元のRPC）は、単体とenvtest無しのfakeクライアントで通した。残りは**Storage側の資格情報供給**、**削除後7日の猶予**、**通知・メトリクス**、**`GetUsage`**、**実operatorでのe2e**（下の「既知のギャップ」）。

- [x] `sys-database-backups`のバケット作成とS3資格情報の供給（2026-10-17、ADR-0092/0118。実クラスタ未確認）: `cmd/database-backup-credentials`＋`services/database/backupcreds`＋`deploy/helm/database-backup-credentials`（ワークロードクラスタごとに1つ、replicas固定1）。`database-admin`と同じtrusted system service（バケット名が`sys-database-<purpose>`になるため）として`EnsureSystemBucket(backups)`を呼び、`GetSystemBucketCredentials(backups, read/write/delete)`のSTS一時資格情報を、ObjectStoreのあるNamespaceごとに`PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET`へ書く（キー`ACCESS_KEY_ID`/`ACCESS_SECRET_KEY`/`ACCESS_SESSION_TOKEN`、ObjectStoreをownerにして一緒に消える）。ObjectStoreを監視（同名のみ）して作成直後に書き、期限の20分前に取り直して書き直す。1セットを全Namespaceで共有するのでStorageへの呼び出しは周期ごとに1回。Storage障害時は期限内なら保持分を返し1分後に再試行。Secretはキャッシュしない（クラスタ全体のSecretをinformerに載せない）。Orchestratorの`ObjectStore`に`sessionToken`を追加。**未確認**: ①Barmanプラグインが書き換わったSecretを再起動なしで拾うか（拾わない場合は期限前の書き換えが無意味になり、Cluster Podの再起動かプラグイン側の対処が要る）、②空`ACCESS_SESSION_TOKEN`（e2eの静的管理者資格情報）をプラグインが許すか、③Storageの`ServiceName`が`database`であること（`bootstrap_exec_service database`のHydraクライアントを流用）
- [x] Barman Cloud Plugin設定: `DatabaseReconciler`が`ObjectStore`（`barmancloud.cnpg.io/v1`）をNamespaceに1つ生成する。保持`7d`、パスは`s3://<バケット>/<project_id>`（ClusterのserverName＝Database idが`/<database_id>/`を足し、ADR-0118のレイアウトになる）。同じNamespaceのDatabaseは同じProjectなので全Databaseで共有し、特定のDatabaseをownerにしない。`PLATFORM_DATABASE_BACKUP_BUCKET`（既定`sys-database-backups`）・`_ENDPOINT_URL`・`_CREDENTIALS_SECRET`を追加（`OBJECT_STORE`を設定したら後ろ2つは必須）
- [x] `ListBackups`（`database.get`、名前順ページング、CNPG `Backup`を`spec.cluster.name`で絞る）/`TriggerBackup`（`database.update`、手動バックアップを1本ずつ。実行中があれば`FAILED_PRECONDITION`、停止中・削除中は拒否、監査`database.backup.trigger`）/`ListRestorePoints`（`database.get`、Database statusの最古の復元点と直近の成功バックアップ）
- [x] `TriggerBackup`のガードとdevの配線（2026-10-19）: Clusterに`barman-cloud`プラグインが宣言されていない（`PLATFORM_DATABASE_BACKUP_OBJECT_STORE`未設定、またはClusterが未作成）ときは`ErrBackupNotConfigured`（`FAILED_PRECONDITION`）で拒否する。以前はBackupを作ってからCNPGが`cluster has no plugin configured`で失敗させていた。database-adminに`clusters`の`get`を追加（`deploy/helm/workload-rbac/templates/database.yaml`・Helm）。`make dev FEATURES=database`は`database-backup-credentials`も起動し、`dev-bootstrap.sh`が`PLATFORM_DATABASE_BACKUP_*`と`DATABASE_BACKUP_CREDENTIALS_*`（database-adminのHydraクライアントを流用、ヘルスは`:8121`）を`.env`へ書く。**未確認**: orchestrator再起動後に既存Clusterへプラグインが付くこと、実際のSTS資格情報で手動バックアップが成功すること
- [x] `CreateDatabase`の`restore_from`（PITR）: 元Database（同一Projectのもの。削除中でも可）の`restore_from.database_id`と`target_time`。`database.restore`も要る（writer tier、カタログに追加）。物理バックアップなので**バージョンは元と同じ**（省略時は元に合わせる）、**ストレージは元以上**。元にバックアップがなければ`FAILED_PRECONDITION`、`target_time`が最古の復元点より前・未来なら`INVALID_ARGUMENT`。監査は`database.database.create`に加えて`database.database.restore`（元のidと`target_time`）
- [x] 削除後7日の猶予（2026-10-18、単体のみ・実クラスタ未確認）: `finalize`がDatabase削除の最後（Clusterとボリュームが消えた後、finalizerを外す前）に、Environment Namespaceへ墓標ConfigMap`<id>-deleted`（`pkg/databasetombstone`、ラベル`paas.dev/database-tombstone`・project-id・database-id、dataに`version`/`storageGB`/`earliestRecoveryPoint`/`deletedAt`）を書く。バックアップが一度も取れていないDatabaseは復元元にならないので書かない。既存の墓標は上書きしないので、finalizer更新の失敗で再実行されても7日は延びない。`restore_from`は生きているDatabaseを先に探し、無ければ同一Projectの墓標（`Retention`＝7日以内、壊れていれば無いものとして拒否）で版・サイズ・復元可能範囲を検証する。`DatabaseTombstoneSweeper`（leaderのみ、1時間ごと、`GetAPIReader`でConfigMapのinformerを作らない）が期限切れ・読めない墓標を消す。副産物で直した実バグ: 削除中の`setStatus`が`EarliestRecoveryPoint`/`LastSuccessfulBackup`を空にしていた（削除中のDatabaseからの復元が実機では`ErrNoRecoveryPoint`になる）。RBACはOrchestratorに`configmaps` list/create/delete、database-adminに`configmaps` list。**この方式の帰結**: 墓標はNamespaceに置くのでEnvironment/Project削除のカスケードで一緒に消える（設計書9章の推奨「Project削除は猶予なし」と一致）。**未解決**: S3側のバックアップ・WALの掃除。Barmanの`retentionPolicy: 7d`はプラグインのサイドカーが動くため、Cluster削除後は誰も走らせず、削除済みDatabaseのプレフィックスが残り続ける。サーバー側のバケットライフサイクル（プレフィックスの有効期限）かOrchestratorからのS3削除が要り、Storage ServiceとSeaweedFSの対応を確認してから決める
- [x] バックアップ失敗の検出: `DatabaseReconciler`が`BackupHealthy`条件を付ける（バックアップ設定時のみ、停止中は付けない）。最終成功バックアップ（無ければ作成時刻）から26時間超で`False`/`BackupStale`、それまでは`True`で、失効の時刻に再reconcileする
- [x] バックアップ失敗の通知（`database.backup_failed`、上の「通知のrecorder配線」）。メトリクスは次の`GetUsage`・Prometheus収集の項目に含める
- [x] `GetUsage`（2026-10-18、単体・chartテストのみ。実クラスタ未確認）: `database.get`で守る。ストレージ使用量（プライマリの`cnpg_pg_database_size_bytes`の合計。**WALを含まない**ので、PVCの充填率より小さく読める）・接続数（`cnpg_backends_total`の合計）・プロビジョン済みGB・直近の成功バックアップを返す。使用量と接続数は停止中・未scrapeのとき**未設定**（`optional`。0と区別する）。メトリクスはworkloadクラスタのPrometheusにapiserverのservice proxy経由で固定PromQLを投げて読む（`services/database/usage_prometheus.go`、`workloadobs.Prometheus.QueryInstant`を足した。ns・idはDNSラベルで検証）。`DATABASE_ADMIN_USAGE_ENABLED`が真のときだけ有効、偽なら`UNAVAILABLE`。`deploy/helm/prometheus`に`cloudnativePG.enabled`で`cnpg-postgres`のscrape jobを足した（Pod discovery、`env-.+`・`cnpg.io/podRole=instance`・9187だけ、`database_id`/`role`ラベルを付与、2系列だけ保持）。**見つけて直した**: DatabaseのNetworkPolicy（`<id>-cnpg`）がPrometheusの名前空間からの9187を許しておらず、default-denyでscrape対象が常にdownになるはずだった。`PLATFORM_PROMETHEUS_NAMESPACE`が設定されていれば9187だけ許す。database-adminのRBACはPrometheusの名前空間に`services/proxy`の`get`（`resourceNames: prometheus:9090`）だけのRole。SDK`GetUsage`・CLI`minerva databases usage`・MCP（`(paas.mcp.v1.tool)`）。**未確認**: ①CNPGのメトリクス名（`cnpg_pg_database_size_bytes`・`cnpg_backends_total`）とラベルが実operatorの出力と一致すること、②Pod labelの`cnpg.io/podRole`・`cnpg.io/instanceRole`・コンテナポート9187がscrapeのrelabelに合うこと、③Web Consoleの表示は2026-10-18に追加（`database-usage.tsx`、「Usage」パネル。未測定は0ではなく「No measurement yet」。dev serverでの目視は未実施）。メトリクスの失敗を通知にするPrometheusルールも未着手
- [x] e2e（2026-10-17、`e2e/devcluster/database_test.go`の`TestDatabase_RealOperatorRestoresToAPointInTime`）: 初回バックアップ（`immediate`のScheduledBackup）の完了→手動`TriggerBackup`→基準時刻の前後に行を入れる→WAL切替とアーカイブ待ち→`restore_from`＋`target_time`で新Databaseを作る→基準時刻より前の行だけが戻ることを確認。復元先にも`<id>-app`が作られる。`target_time`は秒精度（`metav1.Time`）で、切り捨てで基準より前に戻るため、確認時はコミットの1秒後に基準を取る。S3の資格情報とバケットはテストがSeaweedFSの管理者資格情報で用意した（sidecar方式とRBACの検証にはならない）

## Phase 5: CLI / SDK / MCP / Web Console / docs-portal

2026-10-17完了（テスト先行、単体のみ）。実クラスタ・実operatorでの動作確認と、dev serverでの目視確認は未実施（下の「既知のギャップ」）。

- [x] `sdk/go/database`（`DatabaseService`の1:1ラッパー。`CreateDatabase`はNamespace準備中の`UNAVAILABLE`を再試行、List系は`paging.All`）、`paas.Client.Database`。`DatabasePlatformAdminService`はOperator Consoleだけが使うのでGo SDK/`cli-operator`は作っていない
- [x] `cli/pkg/database`（`minerva databases`、別名`database`）: `create`/`restore <source-id>`（`--target-time`はRFC 3339、省略で最新）/`get`/`list`/`update`（変更したフラグだけを`update_mask`に載せる、無指定はエラー）/`delete`（確認あり、参照中のConfigRevisionを表示）/`stop`/`start`/`connection`/`credentials read|rotate`（rotateは確認あり、再起動すべきConfigRevisionを表示）/`backups list|create`/`restore-points`。`--deletion-protection`は指定したときだけ送る（省略時はサーバー既定の真）
- [x] MCP: `database.proto`に`(paas.mcp.v1.tool)`を付与（`buf generate`のみで自動登録）。`DeleteDatabase`・`ReadDatabaseCredentials`・`RotateDatabaseCredentials`は`destructive: true, confirm_field: "database_id"`で、クライアントのelicitationによる確認を挟む（パスワード取得を機密操作として扱う）。`DatabasePlatformAdminService`はテナントに公開しない。`services/mcp-adapter/register_database_test.go`
- [x] Web Console: Databasesページ（`web/console/src/features/databases`）。一覧・作成（プラン別のストレージ上限を事前検証）・停止/再開・削除（保護中は理由を示して削除不可、id入力で確認、参照中ConfigRevisionを通知）・設定（変更分だけ`update_mask`、ストレージは縮小不可、バージョンは同じか上だけ、メジャー昇格の警告）・接続情報（パスワードなし）・**パスワードは「Copy password」/「Copy URI with password」を押したときにだけ`ReadDatabaseCredentials`を呼んでクリップボードへ送り、stateにもDOMにも残さない**・パスワードのローテーション（確認あり）・バックアップ一覧/「Back up now」/復元ポイント表示/「Restore to a new database」（`restore_from`）。進捗は`useLiveRefetch`（ADR-0102）
- [x] Operator Console: Databasesページ（`web/operator-console/src/features/databases`）。`ListDatabasesAcrossProjects`のcross-project一覧（Project IDで絞り込み、ページング）と強制停止（確認あり。`ForceStopDatabaseRequest`に理由欄が無いので理由は取らない。停止済み・削除中には出さない）。`createOperatorApiClients`に`databasePlatform`を追加
- [x] Traefik: `deploy/dev/traefik/local/database-platform-routers.yml`（internal entryPointのみ・ForwardAuth・`localhost:8120`、`deploy/helm/traefik/dynamic/database_platform_routers_test.go`）。本番用ファイルはPhase 6で足した。vite proxyは両Consoleに追加
- [x] docs-portalへの自動反映（`make docs`でCLI `databases`・SDK `database`・MCP tenant/operatorを再生成）

## Phase 6: Helm・本番展開・外部接続

2026-10-17一部完了。chartは`helm template`でのテスト（`chart_test.go`）まで通した。**実クラスタへの`helm install`は未実施**（下の「既知のギャップ」）。残りは外部接続のスパイクと、容量計画の実測。

- [x] `deploy/helm/cloudnative-pg`（CNPG operatorのラッパーchart、workloadクラスタごと、`cnpg-system`）と`deploy/helm/plugin-barman-cloud`（同、cert-manager前提）。upstreamの版は`deploy/dev/cluster/versions.env`の`CNPG_CHART_VERSION`/`BARMAN_PLUGIN_CHART_VERSION`（スパイクの版）に固定し、chartのテストが食い違いを検知する。`charts/`はコミットしない（flaggerと同じ）。resourcesはD10の実測（operator 57MiB@20個）から置いた暫定値。PodMonitorは出さない（Prometheus Operator無し）
- [x] `deploy/helm/database-admin`（Platformクラスタに1つ、`kubeClusters`で全workloadクラスタへ）、本番Traefik router（`routers.yml`のテナント`DatabaseService`、`service-operator-routers.yml`のHost振り分け、`database-platform-routers.yml`のOperator専用internal）、opt-inのNetworkPolicy（`networkPolicy.traefikNamespace`でTraefik Namespaceからの両listenerだけ許可）。workloadクラスタ側のRBACは`deploy/helm/workload-rbac/templates/database.yaml`で、chartの`rbac.create`と食い違わないことをテストで固定
- [x] `deploy/helm/orchestrator`に`database`ブロック（`PLATFORM_DATABASE_*`、`objectStore`を指定したら`endpointURL`/`credentialsSecret`必須）を追加し、ClusterRole（`deploy/helm/workload-rbac/templates/orchestrator.yaml`と両方）にDatabase・CNPG `Cluster`/`ScheduledBackup`・Barman `ObjectStore`・PVCのlist/watchを追加。Secretは足していない（Orchestratorはテナントの秘密を読まない）
- [x] RUNBOOK（`docs/guides/RUNBOOK.md`の「Database Service (CloudNativePG)」: 導入順、CNPG更新、メジャーアップグレード失敗時の復元、ストレージ逼迫、バックアップ失敗、Barmanプラグイン未登録、パスワードローテーション）
- [ ] クラスタ外からの接続: [ADR-0119](../adr/0119-database-external-access-opt-in-sni-passthrough-with-ip-allowlist.md)を**proposed**で起こした（opt-in、SNIパススルー、IP許可リスト必須、接続数制限）。**スパイクは2026-10-31に実施済み**（kind。`SSLRequest`のPostgreSQL 16・17と`sslnegotiation=direct`のいずれも`verify-full`で成立、`inFlightConn`・`ipAllowList`の判定・`serverAltDNSNames`の再起動なし反映も確認。結果はADR末尾）。実接続元IPの保持だけ本番相当のLBで未確認。要確認はTraefikがPostgresの`SSLRequest`を扱えるか（PostgreSQL 16のlibpqで`verify-full`が通るか、17の`sslnegotiation=direct`が要るか）、`ipAllowList`が実接続元IPで効くか。通ったらaccepted化と実装
- [ ] 容量計画: [database-service-capacity-plan.md](../spikes/database-service-capacity-plan.md)に**暫定版**を書いた（D2/D10からの見積り、提案目標は1クラスタ1,000 Database）。**本番相当ノードでの実測は未実施**で、目標値は決定ではない。ReserveQuotaの単位（1 Database = 1単位）を容量の物差しに直すのも、この実測の後

## 決定済み・未実装（2026-10-18）

- [x] Project削除時は猶予なし: `ProjectDatabaseDeleter`が削除前に`paas.dev/skip-tombstone`注釈を付け、DatabaseReconcilerは墓標を残さない（終了中のNamespaceへの墓標作成でfinalizerが外れなくなるのも避ける）。S3プレフィックスの掃除は次項
- [~] 削除済みDatabaseのS3プレフィックス掃除（実装済み・実機の期限切れ確認待ち）: Storage側のバケットライフサイクル。Storage ServiceとSeaweedFSがプレフィックス単位のライフサイクルを扱えるかの確認が先
  - 2026-10-18調査: SeaweedFSは`Filter.Prefix`＋`Expiration.Days`のライフサイクルに対応（第三者ミラーのwiki情報のみ、公式・実機は未確認。適用はワーカーのスキャンで即時ではない）。**Storage Serviceにはライフサイクルを設定するAPIが無い**ため、システムバケットにプレフィックス別ルールを足すRPC（または実装方式の再検討）が要る。kindのSeaweedFSで`PutBucketLifecycleConfiguration`を実機確認するのが次の一手（S3資格情報の読み取りが要る）
  - 2026-10-18 kind実機: SeaweedFSは`PutBucketLifecycleConfiguration`（`Filter.Prefix`＋`Expiration.Days`）を受理し`Get`で同じルールを返す。ただし書き込み時のTTL付与（filerの`TtlSec`）は無く、期限切れの削除がいつ・誰（スキャンワーカー）で走るかは**未検証**（最短1日の待ちが要る。ルール付きの`spike-lifecycle`バケットがkindに残っている）。Storage Serviceにルール設定APIが無い点は変わらない
  - 2026-10-18 方式Aで決定。Storage側は実装済み: `StoragePlatformAdminService.ExpireSystemBucketPrefix(purpose, prefix, expire_after_days)`（呼び出し元自身のシステムバケット限定、prefixは`/`終端必須、冪等、期限後の古いルールは自動整理）。呼び出し側も配線済み: `database.BackupCleaner`が`DeleteDatabase`（削除成功後のみ。失敗はログのみのベストエフォート）で`<project_id>/<database_id>/`を7日後、`OnProjectDeleted`（全クラスタの削除後。失敗はパス失敗でカスケードが再試行）で`<project_id>/`を1日後に期限切れにする。`DATABASE_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR`（Helm `config.storagePlatformAdminAddr`、dev-bootstrapは自動設定）が空なら掃除は無効。呼び出し元は`database-backup-credentials`と同じHydraクライアント（バケット名がサービス名で決まるため）。**残り**: 期限切れが実際に削除に至ることの1日後確認（kindの`spike-lifecycle`バケット）、`DeleteDatabase`の掃除依頼が失敗した場合の取りこぼし（ログのみ）。ルール数の上限（S3は1000）を自動整理で避けているが、SeaweedFS側の上限は未確認
- [x] 外部接続（ADR-0119）: kindでスパイク（2026-10-31、`SSLRequest`・接続数制限・証明書再発行すべて期待どおり。ADR-0119末尾に結果）。残り: `ipAllowList`の実IP保持は本番相当のLBで別確認、accepted化の判断と実装（`externalAccess`、`IngressRouteTCP`、Orchestratorの`serverAltDNSNames`生成）
- [x] `ForceStopDatabaseRequest`に`reason`を必須（空白のみは`InvalidArgument`）で追加し、監査メタデータ`reason`に載せた
- [x] 強制停止の`reason`をOperator Consoleの入力欄に載せた（2026-10-18。必須・空白のみは確定ボタン無効。サーバーが必須化した後もConsoleが理由を送らず実行時に失敗する状態だった）
- [x] 強制停止の`reason`を通知に載せた（2026-10-18、単体のみ）: `Service.ForceStopDatabase`が停止と同時にDatabaseへ注釈`paas.dev/force-stop-reason`を書き、`DatabaseReconciler`がStoppedへ遷移した書き込みで1回だけ`database.force_stopped`（warning、project scope、理由入り）を記録する。オーナー自身の停止は注釈が無いので通知しない。`StartDatabase`が注釈を消す。既にStoppedのDatabaseを強制停止しても遷移が無いので通知は出ない
- [x] `ReserveQuota`をプラン×instancesの重み付けにした（2026-10-18、単体のみ）: `database.QuotaUnits` = プラン重み（nano=1・small=4・medium=16、メモリ比）×instances（HA=3）。`CreateDatabase`が予約、`DeleteDatabase`が返却、`UpdateDatabase`（プラン・HA変更）が差分だけ予約（書き込み前、失敗で返却）／返却（書き込み後）。**係数は暫定で、容量実測後に確定**
- `maintenanceWindow`はv1のAPIに含めない（決定のみ、実装なし）。容量目標1,000 Database・`db.nano`のrequestsは実測後に再確認

## 既知のギャップ・保留

- **Phase 5のCLI/Consoleが実環境で未確認**（2026-10-29: ②のCLI往復と③のinternal経由はKindスタック（`docs/todo/kind-stack-database-implementation-todo.md`）で解消。①Consoleの目視とMCP elicitationは未確認のまま）: 単体テスト（fake gRPCサーバー・モックのApiClients）のみ。①Consoleの目視確認（dev server）、②実`database-admin`に対するCLIの往復、③`DatabasePlatformAdminService`のTraefik internal経由の実呼び出し（`make dev`でdatabase-adminを起動して確認する）、④MCPのelicitation確認が実クライアントで出ること。CLIの`databases create`は進捗を待たない（`--wait`は未実装、`get`で追う）

- **バックアップ・復元（Phase 4）の実operator確認（2026-10-17）**: ①`ObjectStore`・`ScheduledBackup`・`Backup`は実CNPG 1.30.1＋Barman plugin v0.15.1で動く。**実機で見つけて直した**: プラグイン方式のバックアップでは、CNPG Clusterの`status.lastSuccessfulBackup`/`firstRecoverabilityPoint`が空のままで（`BackupHealthy`の26時間判定も復元の最古時刻も常に欠けていた）、プラグインは`ObjectStore.status.serverRecoveryWindow[<Database id>]`（`firstRecoverabilityPoint`/`lastSuccessfulBackupTime`）に書く。`DatabaseReconciler`はそこから読み、ObjectStoreの変化でNamespace内のDatabaseを起こす。**未確認で残る**: ②復元の上限（アーカイブ済みWALの最後のコミット時刻）は`serverRecoveryWindow`にも無い。`ListRestorePoints`は上限を返さず、範囲外の`target_time`は復元が`FAILED`になる（ADR-0118 Risk）。④`database-admin`の`backups.postgresql.cnpg.io`（create/list）とOrchestratorの`objectstores.barmancloud.cnpg.io`のRBACは、e2eが管理者kubeconfigで動くため実クラスタのRBACでは未確認。⑤削除済みDatabaseの復元は墓標で実装済み（2026-10-18、単体のみ）だが、実operatorでの「削除→墓標→`restore_from`」は未確認（e2eは未追加）。削除後に残るS3プレフィックスの掃除も未解決（上の7日猶予の項）

- **資格情報（Phase 3）の実operator確認（2026-10-17）**: ①`managed.roles`の`app`は、`RotateDatabaseCredentials`後にCNPGが`ALTER ROLE`を実行する（`TestDatabase_RealOperatorAppliesARotatedPassword`）。**未確認で残る**: ②`bootstrap.recovery`の復元先DatabaseでもCNPGは`<id>-app`を作る（PITR e2eで確認済み）。**未確認で残る**: ③`<id>-app`の`uri`にsslmodeが無い（`GetConnectionInfo`/`ReadDatabaseCredentials`のuriは`sslmode=verify-full`付き。`secretKeyRef`の`uri`はCNPG生成のまま）、④`database-admin`の`secrets`（get/update）と`databases`のRBACはPhase 6で`deploy/helm/workload-rbac/templates/database.yaml`に足した（`resourceNames`では絞れず、コードが`<id>-app`/`<id>-ca`だけに絞る）。Config Service側の`databases`読み取りRBACは未確認

- **Kindスタックでの結合（2026-10-29解消）**: Database系chartをHelmだけで導入し、Project有効化→作成→接続情報→Pod(gVisor)からsslmode=verify-full接続→停止再開→ローテーション→PITR→Project削除カスケード→監査ログ(`source_service=database`)まで通した。実機で直した本番不具合: workload-rbacのdatabase-adminにenvironments権限が無い／RBACのnamespace固定、`leaveTombstone`がTerminating Namespaceで詰まる、prometheus chartにconfig checksumが無くCNPGジョブが反映されない。未確認で残る: 通知、プラン変更、Release/Buildを経由した本物のApplicationからの接続、`sys-database-backups`の期限切れ掃除。
- **実operatorでの結合（Phase 1、2026-10-17に`make dev FEATURES=application`のkindで確認）**: `e2e/devcluster/database_test.go`が`db.nano`を実CNPG 1.30.1でReadyまで通す（37秒）。CNPGのwebhookは書き換え後のspecを受理し、`readyInstances`・`phase`の判定も合う。確認で見つけて直した2点: ①`require-gvisor-runtimeclass`のVAPがCNPGのPodを拒否した（`paas.dev/workload-kind=database`のPodを除外、ADR-0116 Decision 7の帰結）、②標準NetworkPolicyの`ipBlock`ではCiliumのkube-apiserverに届かない（`/16`も`/32`も、`policyCIDRMatchMode=nodes`でも`Policy denied`）ため、`PLATFORM_DATABASE_APISERVER_CIDRS`を廃止して`deploy/helm/workload-rbac/templates/cilium-database-apiserver-egress.yaml`（`CiliumClusterwideNetworkPolicy`）に置き換えた。本番もCiliumなので`deploy/cluster/cilium/`を適用すること。③ ローテーション（`RotateDatabaseCredentials`後にCNPGが`ALTER ROLE`を実行、旧パスワードは拒否される）と停止→再開（Pod 0・PVC保持・再開後にデータが残る）も同じe2eで確認済み。HA（3 instances）・メジャーアップグレードの実機確認は未実施（plan変更は2026-10-30にKindで確認済み）
- **Environment ResourceQuotaのDB分（2026-10-17解消）**: `EnvironmentReconciler`がNamespace内のDatabaseを`List`し、`buildResourceQuota`が基本値にPod数（instances+1の余裕）・PVC数・`requests.storage`・CPU/メモリ（プラン×instances＋barmanサイドカーのLimitRange既定値）を加算する。Databaseの変更はWatchでEnvironmentに伝わる。停止中のDatabaseも再開で弾かれないよう満額で数える。実クラスタ（Ciliumのkind）でCNPGがPodを作れるかは未確認（`environment_database_quota.go`）
- **dev起動への配線**: Procfile/Makefile（`make dev FEATURES=database`）/`.air`/`dev-bootstrap.sh`/`.env.example`は足した。`PLATFORM_DATABASE_ENABLED=true`は`make dev FEATURES=database`が`mk/dev.mk`の`DATABASE_ENV`で goreman に渡す（`.env`に書く必要はない）。`make dev-cluster-up FEATURES=database`（`deploy/dev/cluster/database.sh`、2026-10-18）がCNPG operatorとBarmanプラグインを`cnpg-system`へラッパーchartで入れる（冪等、スパイクが入れた旧リリース`cnpg`/`barman`は撤去してCRDを引き継ぐ）。起動は`make dev-cluster-up`→`make dev-cluster-up FEATURES=database`→`make dev FEATURES=database`→`make dev-bootstrap`
- **CNPGに観測世代がない**: specを変えた直後、CNPGが動き始める前の一瞬は`Ready`に見える。`Updating`への遷移は`Cluster`のstatusが動いてから
- **メジャーアップグレードの前提（直近のベースバックアップ）**: `UpdateDatabase`（Phase 2）で、`lastSuccessfulBackup`が無ければ拒否する
- 共有Postgresプラン（ADR-0116 Alternative 1）: スパイクD10の結果次第
- コネクションプーラ: スパイクD7の結果次第
- IAM連携のDB認証（Workload Identityでパスワード不要にする）: v1スコープ外

## Architecture Review由来の未完了項目（索引）

正本は [`docs/todo/review-followup-implementation-todo.md`](review-followup-implementation-todo.md)。状態はそちらで管理し、ここは本書の範囲に当たる未完了項目への索引（2026-11-21、DOC-05）。本書の既存の項目は変更していない。

- IMP-11 DBバックアップ資格情報のProject単位化（retentionの実時間確認とwl2が残り）
- TST-04 バックアップからの復元を1回通す
- OPS-06 Poolerの既定化、コントローラのprobeとPDB
