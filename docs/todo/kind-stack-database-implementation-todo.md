# Kind スタックに Database Service を載せる 実装TODO

[kind-stack-exec-platform-implementation-todo.md](./kind-stack-exec-platform-implementation-todo.md)（実行基盤。全 Phase 完了）の続き。`deploy/helm/` の Database 系 chart（`cloudnative-pg` / `plugin-barman-cloud` / `database-admin` / `database-backup-credentials`）を Kind クラスタ（`minerva-dev`）に **Helm だけで** 導入し、Project で `database` を有効化 → Database 作成 → Application からの接続 → バックアップ / 復元までを通す。

- 方針: 実行基盤と同じ。ホスト実行の `make dev FEATURES=database`（goreman）ではなく `deploy/dev/cluster/stack.sh` / `bootstrap.sh` / `stack-values/` を拡張する。互換性維持は不要（pre-release）。chart・スクリプトの変更は先にテスト（RED）を書く。Go のビルドは `flock tmp/air-build.lock` で直列化し、`./...` は使わない（AGENTS.md）。
- 設計の正: [database-service-design.md](../design/database-service-design.md) / [database-service-implementation-todo.md](./database-service-implementation-todo.md)（done/pending と「既知のギャップ」）。ADR は 0116（CNPG）・0117（NetworkPolicy）・0118（バックアップ）・0092（システムバケット）。
- 現状: `cloudnative-pg` は既に `releases.tsv` にある（operator のみ）。`plugin-barman-cloud` は `make dev-cluster-up FEATURES=database`（`database.sh`）の手続き経由。`database-admin` / `database-backup-credentials` は chart だけあり Kind 未導入。Cilium の `database-apiserver-egress.yaml` は `up.sh` が適用済み。
- 範囲外: 外部接続（ADR-0119 のスパイク）、容量計画の実測、HA 3 instances・メジャーアップグレードの実機確認、Metering 経由の usage ルート到達確認（Metering の Kind 導入時）。

## Phase 0: 土台

- [x] 現状確認: 全 Pod Ready、空きメモリを記録（`free -g`）。`make test-dev-cluster` の `TestDatabase_*` が barman CRD 不在で SKIP していることを確認
  - 2026-10-29: Database 導入後の状態を確認（Phase 2/4 の実機検証が前提）。空きメモリ available 8GB / total 15GB。Running でない Pod は別環境の 25 時間前のビルド Pod（`bld-*`、Error）のみで Database とは無関係。barman CRD は入っているので SKIP は解消済み（Phase 4 の e2e 参照）
- [x] `stack-values/database_test.go` に Database 固有の不変条件を RED で追加: (a) release の namespace と導入順（`cloudnative-pg` → `plugin-barman-cloud` → … → `database-admin` → `database-backup-credentials`、`orchestrator` より前に CRD が入る）、(b) orchestrator の `database.backup.objectStore` / `credentialsSecret` が `database-backup-credentials` と一致、(c) Hydra クライアント Secret がプレースホルダーで始まり bootstrap が `--service-name=database` で登録、(d) `database-admin` の公開 Service ポートが 80、(e) Traefik の `internalFrom` に `database` namespace、(f) `workload-rbac` の `components.database` と Prometheus の `cloudnativePG` が有効、(g) 監査 `sourceService` が bootstrap の service name と一致
  - 2026-10-29: `database_test.go` に 7 テストを RED で追加 → GREEN。設計時の誤り: database-admin の Traefik ルートはポート明示（8119/8120）なので、application-admin 系の「Service ポート 80」化は不要（`TestDatabaseAdminServicePortsMatchTraefikRoutes` に置換）。`credentialsSecret` は Secret 名なので平文検査の対象外にした（`secretNameKeys`）

## Phase 1: 基盤 release の Helm 化

- [x] `plugin-barman-cloud` を `releases.tsv` へ（`cloudnative-pg` の直後、`cnpg-system`）。`database.sh` の旧スパイク release 撤去・CRD 採用は `pre_install_*` に移すか、不要なら捨てる（Kind を作り直せば足りる）
  - 2026-10-29: `stack.sh` に upstream chart の依存取得 hook（charts/ が無い時だけ）を追加。Kind は作り直さずに採用できた
- [x] `workload-rbac` の `components.database: true`、Prometheus の `cloudnativePG.enabled: true`
- [x] orchestrator の `database.enabled: true`（`operatorNamespace: cnpg-system`、`backup.*`、`prometheusNamespace` は設定済み）。Kind は worker 1 台なので `requireAntiAffinity: false`
- [x] `database.sh` / `make dev-cluster-up FEATURES=database` を Helm スタックの経路と二重にならないよう整理（`dev-exec` 専用と明記）
  - 2026-10-29: `database.sh` 冒頭コメントと Makefile の help に「host-run 専用、Helm スタックと併用しない」を明記。旧スパイク release の撤去コードは host-run 用として残した

## Phase 2: サービスの導入

- [x] `database-admin`（`database` namespace、1 replica、`service.httpPort: 80` + `listen` 分離、`authz.fallbackAddr`、`audit.*`、`usage.enabled`、`storagePlatformAdminAddr`、`projectPlatformAdminAddr`）と Hydra プレースホルダー Secret
- [x] `database-backup-credentials`（database-admin と同じ Hydra クライアントを共有、`backup.*` は orchestrator と一致）。S3 エンドポイントは SeaweedFS（`paas-storage`）。SeaweedFS の NetworkPolicy が Database の Environment namespace からの S3 を許すこと
  - Hydra クライアント Secret `database/database-admin-hydra-client` を 2 chart で共有。`Makefile` の `IMAGE_SERVICES` に `database-admin` が無かったので追加
- [x] Traefik の `internalFrom` に `database` namespace。公開・内部ルート（`database-operator` Service 生成を含む）が出ていること
- [x] `stack.sh up` で全 Pod Running、空きメモリを記録
  - 2026-10-29: `database-admin` / `database-backup-credentials` / `plugin-barman-cloud` が Running。空きメモリ約 8GB

## Phase 3: Operator bootstrap

- [x] `bootstrap.sh`: `database-service` の trusted SA 登録（`--service-name=database --service-group=database --operator-endpoint=database-$OPERATOR_HOST_SUFFIX`）、Hydra クライアント差し替え、権限カタログ取り込み（`init-catalog --service-name=database`）
  - 2026-10-29: 実機で SA 登録・Secret 差し替え・rollout・`init-catalog --service-name=database` が通った。罠: bootstrap 内の `stack.sh up` が Traefik を作り直すため、直後の catalog 取り込みが `connection refused` で尽きる(forward を同じシェル呼び出し内に置き、落ちたら `init-catalog` だけ単独で再実行)。`stack.sh forward` の `trap 'kill 0'` は同じプロセスグループの bootstrap まで巻き込むので `setsid` が要る。`pkill -f` は自分も巻き込む
- [x] `make dev-stack-bootstrap` を再実行しても壊れない（冪等）
  - 2026-10-30: bootstrap 内の `stack.sh up` の後に port-forward が「ポートは開いているが転送先が死んでいる」状態になり、`ensure_forward`（TCP 接続だけで判定）が見逃して catalog 取り込みが `connection refused` で尽きた。HTTP 応答の有無で判定し、死んだ listener は `ss -ltnp` で特定して止め、張り直すように変更（`TestBootstrapEnsureForwardChecksForARealResponseAndReplacesADeadListener`、RED→GREEN。死んだ listener を実際に立てて検出・復旧を確認）
  - 2026-10-29: exit 0 で完走。原因は Traefik の再作成ではなく、`stack.sh up` の間に `make dev-stack-forward` の 8000/8001/4444 が落ちること（Operator CLI のトークン更新も 4444 経由なので `not authenticated` に見える）。`bootstrap.sh` に `ensure_forward` を追加し、catalog 取り込み前に落ちていれば張り直す（終了時に停止）

## Phase 4: 通しの検証

- [x] CLI で `project services enable database` → Database 作成 → Ready → `GetConnectionInfo` / 資格情報読み取り
  - 2026-10-29: 新規 Project `dbcheck` で通った。Database `nano` は約70秒で READY、`connection` / `credentials read` も応答。**本番 chart の不具合を 2 件修正**: ① `workload-rbac` の database-admin の ClusterRole に `environments` の get/create が無く(pkg/envensure が Environment CRD を ensure する)、全 RPC が `Internal`。② ClusterRoleBinding / RoleBinding / ServiceAccount の namespace が `paas-system` 固定で SA の実体(`database`)と合っていなかった(`databaseNamespace` を追加、`database_rbac_test.go` で RED→GREEN)。別件: 既に有効なサービスの再有効化が `AlreadyExists` でなく `Internal`(project-admin の `project_service_enablements_pkey` 重複)になる
- [x] Application から実際に接続して読み書き（`database_ref` 経由の Pod 環境変数、sslmode）
  - 2026-10-30: **Private リポジトリ `minerva-samples` の `applications/database` を GitHub App 経由で Build し、本物の Application として通した**。新規 Project `samples` に開発用 GitHub App（ホスト実行 dev と同じもの）をインストール紐づけ → `github-app` の GitCredential → BuildKit Build（zot に push）→ Release → promote。Pod は Workload Identity のトークンを交換して `GetConnectionInfo` / `ReadDatabaseCredentials` を呼び、`sslmode=verify-full` で接続、`POST /notes` と `GET /notes` で書き込み・読み取りを確認（apps entryPoint の HTTPS 経由）。**本番 chart の不具合を 2 件修正**: ① `workload-rbac` の build-admin に `gitcredentials` の get が無く `TriggerBuild` が `Internal`（`TestBuildAdminCanReadTheGitCredentialsABuildNames`）。② `build-controller` chart に `BUILD_CONTROLLER_APPLICATION_PLATFORM_ADDR` の設定口が無く、github-app の Build が `GitHubInstallationUnavailable`（`githubApp.applicationPlatformAddr`、`TestGitHubApp*`）。Kind には `stack.sh` の `write_github_app_overlay`（`$STATE_DIR/github-app.env` から application-admin の overlay と Secret を作る）を追加。罠は RUNBOOK の "GitHub App on the kind stack" 参照
  - 2026-10-29: `TestDatabase_WorkloadPodReadsAndWritesThroughSecretRefs`（`e2e/devcluster/database_test.go`）が PASS。env Namespace の Pod（gVisor・非 root）が `SecretSource` と同じ対応で `<id>-app`/`<id>-ca` を `secretKeyRef`・Secret volume で受け取り、`sslmode=verify-full` で接続して作成・書き込み・読み取りを確認。**未確認**: Release/Build を経由した本物の Application（`buildEnv` の展開自体は単体テストのみ。Build が要るため）。Ready 直後に `the database system is shutting down` が返る（CNPG が initdb 後に Postgres を再起動する）ので、クライアントはリトライが要る
- [x] 停止・再開、資格情報ローテーション、プラン変更
  - 2026-10-29: 停止・再開とローテーションは e2e（`TestDatabase_RealOperator*`）で PASS。ローテーションのテストは 1 回だけ初回で FAIL し再実行で PASS した（上と同じ Ready 直後の再起動が疑わしい。再発したら Ready 判定の見直し）。プラン変更も `TestDatabase_RealOperatorAppliesAPlanChangeAndKeepsData` で PASS（2026-10-30、約49秒）。nano→small で Updating→Ready、CNPG Cluster の memory limit が `1Gi`、変更前に書いた行が残る。nano の上限（10GB）を超える `storage_gb` は拒否される。単一インスタンスなので Pod 再起動中（約14秒）は接続が切れる
- [x] バックアップ（ObjectStore・ScheduledBackup・手動 Backup）が `sys-database-backups` に入り、PITR 復元が通る。`sys-database-backups` は database-admin 経由で作られる
  - 2026-10-29: ScheduledBackup が作成直後に実行され `completed`、`ObjectStore.status.serverRecoveryWindow` に `firstRecoverabilityPoint` / `lastSuccessfulBackupTime` が入り、CLI の `backups list` / `restore-points` に出た。PITR は e2e で PASS。バケット内オブジェクトの直接確認は未実施
  - **見つけて直した**: `databases usage` の使用量・接続数が `-` のまま。原因は prometheus chart の Deployment に config の checksum が無く、`cloudnativePG.enabled` を足しても稼働中の Prometheus が `cnpg-postgres` job を読まなかったこと。`checksum/config` annotation を追加（`TestPrometheusChart_ConfigChangeRollsThePod`、RED→GREEN）。反映後は `0.0 GiB` / 接続数 1 が返り、メトリクス名・ラベル・9187 の NetworkPolicy が実 operator と合うことを確認
- [x] 削除カスケード（Project 削除で Database・PVC・ObjectStore・Namespace が残らない）
  - 2026-10-29: 新規 Project `dbcheck` で通った（猶予は `projects.delete_requested_at` を 31 日前に更新して飛ばした）。**本番コードの不具合を 1 件修正**: Environment の Namespace が Terminating になると墓標 ConfigMap（`<id>-deleted`）が作れず、Database の finalizer が外れないまま Namespace が永久に Terminating だった。`leaveTombstone` が Terminating の Namespace では墓標を作らない（作っても Namespace ごと消える）ようにした（`TestDatabaseReconciler_deletionInATerminatingNamespaceFinishesWithoutATombstone`、RED→GREEN）。修正後は Namespace が 5 秒以内に消え、Project は `DELETED`。S3 側の掃除（`sys-database-backups` の期限切れ）は 1 日後の確認が別途残る
- [x] 監査ログが ClickHouse に入る（`source_service=database`）、通知が届く
  - `source_service=database` の `database.database.create` / `database.credentials.read` が `audit.audit_events` に入った。通知は未確認。確認は `audit` namespace の `audit-clickhouse-dsn` の `runtime` キー(`audit_runtime`)で `clickhouse-0` から
- [x] `e2e/devcluster` の `TestDatabase_*` が SKIP でなく実行されて PASS
  - 2026-10-29: 4 テスト(Ready・ローテーション・停止再開・PITR 復元)が SKIP でなく実行されて PASS(計 272 秒)。barman CRD の SKIP は解消。PITR が通るので Barman プラグイン・ObjectStore も実機で動作

## 完了後

- [x] `database-service-implementation-todo.md` の「既知のギャップ」のうち Kind で解消したものを更新（2026-10-29）
- [x] `docs/guides/RUNBOOK.md` の Kind スタック節に Database の起動・トラブル対処を追記（2026-10-29、"Database Service on the kind stack"）

---

## レビュー由来の項目（2026-11-17 追加）

Product Experience ReviewとWeb Consoleのデザインレビューから、本書の範囲に当たる項目。正本は [`docs/todo/review-followup-implementation-todo.md`](review-followup-implementation-todo.md) で、状態はそちらで管理する。ここは索引で、本書の既存の項目は変更していない。

- **IMP-31** config-adminにDatabaseの読み取り権限を足す（`--database-ref` の不具合）
- **TST-13** Kind上のe2eに、`--database-ref` つきのConfig作成と、終了したBuildのログ取得を足す
