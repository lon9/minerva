# KV Service 実装TODO

設計は[kv-service-design.md](../design/kv-service-design.md)、決定は[ADR-0154](../adr/0154-kv-service-dedicated-valkey-per-kvstore-crd-no-persistence-in-v1.md)（2026-12-06にPhase 0の実測を反映してacceptedにした）。

進め方: 各Phaseは先にテストを書く（RED）。`kv-admin`の各RPCは**認可拒否のテストを最初に**書く（過去のProject/IAM Adminの認可欠落の再発防止）。互換性維持は不要（pre-release）。`Database`（[database-service-implementation-todo.md](./database-service-implementation-todo.md)）が先行して通った道なので、**実装は`Database`のコードを雛形にし、重複が実際に出た箇所だけ共通化する**。

状態（2026-12-06、宣言的applyに`KVStore`を追加済み（Kind実機確認）、Phase 5の主要部分まで。C1・C2・C7の実測とConsoleのkvRefs、イメージ固定を追加）: Phase 0はC1・C2・C3・C5・C7を実測（結果は[kv-service-spike-results.md](../spikes/kv-service-spike-results.md)）、Phase 1のCRD・Reconciler・Quota加算・VAP・RBACを実装しkindで実機確認済み。Phase 2は`kv-admin`（RPC・認可・クォータ・監査・ServiceOperator・`cmd/kv-admin`・dev配線）とe2e（kind実機・envtest＋実Postgres）まで完了。Phase 3は、接続情報・資格情報・ローテーション（Pod再起動方式）・Configの`kvRefs`・Podのenv展開・e2eまで完了（CLI/SDK/Consoleの`kv_ref`対応はPhase 4）。Phase 5は、`kv-admin`のchart・workload-rbac・Orchestratorの`kv`ブロック・Traefik・Kindスタックへの組み込みと、デプロイ済みスタックでの実機確認（CLIで作成→Available→資格情報→停止/再開→ローテーション→削除）まで完了。残りはPhase 5の実クラスタ結合e2e・容量計画、Phase 0はC4も実測済み（全項目完了）。

**Secretの扱い（2026-12-06決定）**: 接続用・サーバー用のSecret（パスワード・ACL・TLS）は`kv-admin`が作る（`pkg/kvsecret`）。Orchestratorは`Database`と同じくSecretに触れない（chartのテストが固定）。Databaseの資格情報を`database-admin`が扱うのと同じ分担で、Orchestratorの権限を増やさない。`CreateKVStore`はSecretを冪等に先に作ってからCRDを書き、`DeleteKVStore`・`OnProjectDeleted`で消す。ReconcilerはSecretができるまでProvisioningのまま（PodがContainerCreatingで待つ）。

## Phase 0: スパイク（実機確認）

`make dev FEATURES=application`のkind上で確認し、結果は`docs/spikes/kv-service-spike-results.md`にまとめる（手順は`scripts/spike/kv/`）。設計書9章の未決項目に対応する。

- [x] C1（`nano`・`small`・`medium`を実測し、プラン表は妥当と確認。`maxclients`は暫定1,000のまま）: 最小構成のフットプリント実測（`kv.nano`・`small`・`medium`のrequests/limits、`maxmemory`に対するPodメモリの余白、アイドル時のメモリ/CPU、`maxclients`、満杯でのeviction時のメモリ）。設計書4章のプラン表を確定する（未決1）
- [x] C2（2026-12-06完了。Decision 10は見直さない）: TLS必須の可否。証明書の発行元（cert-managerか、Databaseの接続用CAと同じ仕組みか）、CAの配布、`rediss://`で主要クライアント（Go・Node・Python）が繋がること、TLSありなしのCPU・p99遅延の差（未決2・3）。結果次第でADR Decision 10を見直す
- [x] C3: `app`ユーザーのACL。`@admin`・`MODULE`を禁止したうえで、`CONFIG`・`DEBUG`・`SHUTDOWN`・`REPLICAOF`・`ACL`・`FLUSHALL`・`KEYS`などの実際の可否を一覧にする。ACLをaclfile（Secretのマウント）で渡す方式と、パスワードのローテーション方式（Pod再起動か、運用用ユーザーの`ACL SETUSER`か）の比較（未決4・5）
- [x] C4（2026-12-06、KindのgVisor RuntimeClassで実測。gVisorは約1/7のスループットでDecision 13を支持）: runc対gVisor（runsc）で`valkey-benchmark`のスループットとp99遅延を比較し、ADR Decision 13（gVisorを使わない）を確定（未決6）
- [x] C5: Valkeyのイメージ（公式かビルドか）が、PSS restricted（non-root、`readOnlyRootFilesystem`、`emptyDir`の`/data`）で動き、`--save ""`・`--appendonly no`でディスクに書かないこと。バージョン更新時の再起動の挙動（未決7）
- [x] C6（kindで実測、2026-12-06。ワーカー1台でPod数上限110に先に当たる。requests 128Miに対し実使用は約10MBで、ノード数を決めるのはrequests。IP・Cilium・etcdの負荷は実クラスタが要る）: Pod数のスケール計測（1クラスタに何個のKVStoreを載せられるか。Pod・IP・ノードのメモリ）。共有プランを後から足すかの判断材料（未決11）
- [x] C7（kindで実測。窓は約2秒、Go・Node・Pythonとも自動で再接続）: `Recreate`のPod作り直し・停止・再開の所要時間と、その間の接続エラーの出方（クライアントの再接続）
- [x] ADR-0154を実測に合わせて更新し、acceptedにした（2026-12-06。Decision 13はC4の実測で支持された）（Decision 6・9・10・13の確定。TLSを任意に変える場合はDecision 10を書き換える）

## Phase 1: `KVStore` CRDと`KVStoreReconciler`

停止（`Stopped`）は、Deploymentのreplicasが0で、かつ`status.terminatingReplicas`も0になってから報告する（Podが`Terminating`の間は`Stopping`にとどめる）。実apiserverでのReconciler通し（`kvstore_envtest_test.go`）も追加済み。kind実機での再確認も完了（2026-12-06、Orchestratorを再デプロイして`suspended`を切り替え: Podが消えてから`Stopped`、再開は約3秒で`Ready`。途中のphaseは`Updating`で、`Stopping`/`Starting`はcondition reason）。

- [x] `apis/paas/v1beta1/kvstore_types.go`とCEL検証（`plan`・`evictionPolicy`の許可値、`persistence`は`NONE`のみ許可、`spec.name`の不変）。`make generate-crds`
- [x] CRDのテスト（`kvstore_crd_test.go`、envtest）
- [x] 純関数`buildValkey(spec)`（プラン→resources・起動引数、`suspended`→replicas、`Recreate`、PSS restricted、`/data`の`emptyDir`、`paas.dev/workload-kind=kv`ラベル、ACL・TLSの設定）のテーブル駆動テスト（`kvstore_valkey_test.go`）。Service・Secret・NetworkPolicyの生成も同様
- [x] `KVStoreReconciler`（Secretは`kv-admin`が作る方針に変更。kind実機で確認済み。`cmd/orchestrator`の`PLATFORM_KV_ENABLED`・`PLATFORM_KV_IMAGE`は追加済み）: Deployment・Service・接続用Secret（パスワードは初回に生成して以後は保持）の生成と収束、statusの更新（`phase`/`endpoint`/`conditions`）。`kvstore_reconciler_test.go`（fake）と`kvstore_envtest_test.go`（実apiserver）。`cmd/orchestrator`に`PLATFORM_KV_*`と登録（`KVEnabled`）を追加
- [x] 停止・再開（`suspended`）。`Stopping`/`Stopped`/`Starting`を`Deployment`のreplicasとReadyで判定
- [x] プラン・`evictionPolicy`の変更（Podの作り直し、`Updating`）
- [x] 削除（finalizerでDeployment・Service・Secretを消し、Podが消えるまで`Deleting`で待つ）
- [x] Environment ResourceQuotaへのKVStore分の加算（`EnvironmentReconciler`がNamespace内のKVStoreを数える。停止中も満額。`environment_database_quota.go`に倣う）。KVStoreの変更がWatchでEnvironmentに伝わること
- [x] gVisor必須のVAP（`require-gvisor-runtimeclass`）から`paas.dev/workload-kind=kv`のPodを除外（ADR-0154 Decision 13。`database`と同じ作法）
- [~] workload-rbac（Orchestrator分は完了。Secretの権限は不要になった。`kv.yaml`はPhase 2）: Orchestratorに`kvstores`・`deployments`・`services`・`secrets`（KVStoreのownerが付いたもの）の権限。`deploy/helm/workload-rbac/templates/orchestrator.yaml`と`kv.yaml`

## Phase 2: `kv-admin`（gRPC・認可・クォータ・監査）

- [x] `proto/paas/kv/v1/kv.proto`（`KVService`: Create/Get/List/Update/Delete/Stop/Start）、`buf generate`。接続情報・資格情報のRPCはPhase 3で足す。SDKラッパーはPhase 4まで`sdk/testdata/rpc-coverage.json`の除外に理由付きで載せている（Phase 4で外す）
- [x] IAMの権限カタログ登録（`services/kv/permissions.go`。`ServiceOperatorService.DescribeCatalog`経由）。**RPCが検査するキーだけ**を宣言する。`kv.create/get/list/update/stop/start/delete`。reader: get/list、writer: それ以外
- [x] 各RPCの認可拒否テスト（RED第一）→ `CheckPermission`ガード。全RPCが先頭で`project_id`に対して検査する。IAM Authzに届かない時も拒否する（fail-closed）
- [x] `CreateKVStore`/`Get`/`List`/`Update`/`Delete`/`Stop`/`Start`、`pkg/apipage`のページング。`UpdateKVStore`は`update_mask`（`display_name`/`plan`/`eviction_policy`）。名前の一意性（`paas.dev/name`ラベル＋`namereserve`）、入力検証（名前・プラン・`evictionPolicy`）。`CreateKVStore`は接続用・サーバー用Secretを先に作り、KVStore作成後にownerReferenceを付ける（KVStoreが消えるとSecretもGCされる）
- [x] クォータ: ①`ReserveQuota`（ADR-0097）に種別`kv`で、プランの`maxmemory`で重み付けして載せる（`projectrepo.QuotaKindKV`。`project_quotas.kind`のCHECK制約もマイグレーションに足す）。`CreateKVStore`が予約、`DeleteKVStore`が返却、`UpdateKVStore`のプラン変更が差分を予約/返却。②KVStore数・合計`maxmemory`のProject単位の上限（`DefaultLimits`、`KV_ADMIN_MAX_*`）を`kv-admin`が強制。上限の既定値（10個・合計2048MiB）と重み（nano=1/small=4/medium=16）は仮置きで、容量実測の後に確定（未決9）
- [x] `ServiceOperatorService`（`OnProjectServiceEnabled`は`project.environment.reader`を自己付与、`DescribeCatalog`、`handles_project_deletion: true`）と`OnProjectDeleted`（Projectの全KVStoreを削除し、終わるまで`IN_PROGRESS`。複数クラスタ対応）。依存は`iam`（HARD）のみ。`ReserveQuota`の返却経路はDatabaseと同じ（`OnProjectDeleted`のあとProject Service自身が解放する）。`OnEnvironmentDeleted`（2026-12-06）: `application`をCLEANUP依存に宣言し、`Service.DeleteEnvironmentKVStores`が全KVStoreを削除してクォータ予約を返す（削除中のものは二重に返さない）。Project Serviceの`EnvironmentDeletionHook`は`database`→`kv`→`application`の順で通知する。Kindのデプロイ済みスタックでEnvironment削除の通し確認済み（2026-12-06、`scripts/e2e/kv-environment-delete-deployed-stack.sh`: KVStoreのCRDが消え、`project_quotas`のkv予約が0に戻る。`project-admin`が古いイメージだと通知されない＝再デプロイが要る）
- [x] 監査ログのrecorder配線（`kv.store.create/update/delete/stop/start`。`update`には`changed_fields`）
- [x] 通知のrecorder配線: `KVStoreReconciler`が遷移時に1回だけ`ScopeProject`で記録する（`kv.provisioned`・`kv.failed`）。`orchestrator.notifications.receive`はApplication Serviceのカタログが宣言済みで足りる。`e2e/orchestrator_notification_fanout_test.go`の`TestKVProvisioned_…`が実Postgres・実IAM Authzを通して、writer tierにだけ届くことを確認（共通のセットアップは`startOrchestratorFanout`）
- [x] `cmd/kv-admin`（`KV_ADMIN_*`、:8128/:8129）、Procfile/Makefile（`make dev FEATURES=kv`）/`.air/kv-admin.toml`のopt-in、`dev-bootstrap.sh`（`kv`をtrusted system serviceに登録）、`.env.example`（`sync-env-example`スキル）、Traefikのローカルルーター。`FEATURES=application`には入れない
- [x] e2e: `e2e/devcluster/kv_test.go`（kindの実apiserver・実Valkey。作成→Secret→READY→TLSでPING/SET/GET→`default`ユーザー拒否・`CONFIG`が`NOPERM`→停止/再開で内容が消える→パスワードのローテーションでPodが入れ替わる→プラン変更で`maxmemory`256MiB→削除でSecretがGCされる。**kindに`kvstores` CRDの適用と`workload-rbac`のupgradeが要る**）と`e2e/kv_lifecycle_test.go`（実envtest＋実Postgres: 作成→READY→停止→STOPPED→再開→READY→プラン変更→削除→finalizerで消滅、Project上限と実`project_quotas`、認可拒否で何も作られないこと、`OnProjectDeleted`の`IN_PROGRESS`→`DONE`）

## Phase 3: 資格情報の注入（Application/Function連携）

- [x] `GetConnectionInfo`（パスワードなし、`kv.get`）・`ReadKVCredentials`（`kv.credentials.read`、呼び出しごとに監査、イベントに秘密を載せない）・`RotateKVCredentials`（`kv.credentials.rotate`、監査）。両権限はwriter tier。Secret作成前は`FAILED_PRECONDITION`。`kv.proto`・`services/kv/credentials.go`。`kvsecret.Rotate`はパスワードとURI・ACLだけを差し替え、CA・証明書は保つ。`ReadKVCredentials`・`RotateKVCredentials`のMCPは`confirm_field: "kv_id"`。**`referencing_config_revisions`は`kvRefs`と一緒に足す**（下の項目）
- [x] パスワードのローテーションをValkeyに効かせる（**Pod再起動方式に決定**。未決5）: kv-adminがServer Secret→接続Secretの順に書き換えてから`spec.credentialsGeneration`を上げ、Orchestratorがそれを`paas.dev/kv-credentials-generation`としてPodテンプレートに載せる（Recreate。OrchestratorはSecretに触れない）。停止中でも回せる。内容は消える。kind実機（`e2e/devcluster/kv_test.go`）で、新パスワードで接続でき、旧パスワードは拒否され、Podが入れ替わり、キーが消えることを確認
- [x] Config/Secretsの`kv_ref`: `ConfigRevisionSpec.kvRefs`（`name`/`kvID`/`key`、`key`は`uri`/`host`/`port`/`password`/`ca.crt`、`name`をlistMapKey）、`config.proto`の`KVRef`、`CreateConfigRevision`の検証（変数名・id形式・key許可値・**`databaseRefs`・`data`・`secrets`との名前の重複**・同一Environment内にKVStoreが存在すること）。値はCRD・API・Config Serviceのどこにも入らない。config-adminに`kvstores`のget権限（`workload-rbac`）。**CLI（`--kv-ref`）はPhase 4で完了。Consoleは未了**
- [x] Pod環境変数への展開: Application/Function/Jobが共有する`buildEnv`が`kvRefs`を`<kvID>-conn`の`secretKeyRef`に展開する。Releaseのリテラルenvが勝つ（`databaseRefs`と同じ規則）
- [x] 参照中のKVStoreの`DeleteKVStore`・`RotateKVCredentials`は、参照するConfigRevision名を応答の`referencing_config_revisions`で返す（拒否はしない。取得に失敗しても操作は成功のまま）。**kv-adminの`workload-rbac`（Phase 5）に`configrevisions`の`list`が要る**
- [x] サービス依存グラフ（ADR-0075）: Configが`kv`に**SOFT**依存を宣言（Application側ではない）。KVStoreは`iam`のみHARD
- [x] e2e（`e2e/kv_credentials_test.go`、実envtest＋実Postgres）: Secretが無い間は`FAILED_PRECONDITION`（KVはSecretをCreate時に書くので、「プロビジョニング中」の窓は無く、Secretを消した場合で確認）→接続情報（パスワードなし）→実CRDスキーマ・CELでConfigRevisionに`kvRefs`→無いKVStoreの参照は拒否→Rotateで新パスワードがServer SecretのACLにも入り、Podテンプレートの世代が上がり、参照ConfigRevisionが応答に載る→権限の無い呼び出しは何も読めず何も変えない
- [x] 実クラスタ確認（kind、`e2e/devcluster/kv_refs_test.go`）: `kvRefs`付きConfigRevisionを実CRDが受理し、`buildEnv`と同じ`secretKeyRef`でenvを受けたPodがTLSでSET/GETできる。同じEnvironmentのPodは届き（対照）、別EnvironmentのPodは遮断される（Cilium）。`default`ユーザーと禁止コマンドの拒否は`kv_test.go`

## Phase 4: CLI / SDK / MCP / Web Console / docs-portal

SDKは`sdk/go`・`sdk/typescript`・`sdk/python`の**3つを同じコミットで**更新する（AGENTS.md、`docs/CONTRIBUTING.md`「Changing the API: keep every SDK in step」。挙動は`docs/design/sdk-common-behavior.md`と`sdk/testdata/`で揃える）。

- [x] `sdk/go/kv`（`KVService`の1:1ラッパー。`CreateKVStore`はNamespace準備中の`UNAVAILABLE`を再試行、List系は`paging.All`、`WaitKVStore`）、`paas.Client.KV`。TypeScript（`kvClient`）・Python（`KvClient`、メソッド名は生成スタブに合わせ`get_k_v_store`など）も同じコミットで。`rpc-coverage.json`の除外は外した
- [x] `cli/pkg/kv`（`minerva kv`）: `create`/`get`/`list`/`update`（変更したフラグだけを`update_mask`に載せる）/`delete`（確認あり、参照中のConfigRevisionを表示）/`stop`/`start`/`connection`/`credentials read|rotate`（rotateは確認あり、内容が失われることを表示）。宣言的applyへの追加は下の項目で完了
- [x] 宣言的apply（2026-12-06）: `kind: KVStore`を`sdk/go/manifest`に追加（kinds・request・live・executor・export・describe・prune・plan）。applyの`--prune`・`--adopt`が使う管理者ラベル`paas.dev/managed-by`のため、`KVStore`と`CreateKVStoreRequest`に`labels`を足し、`UpdateKVStore`の更新可能パスにも`labels`を加えた（`pkg/managedlabel`、Databaseと同じ。`services/kv/labels_test.go`先行）。データを持つ種別なので置換・pruneは名前の再入力が要る。`plan`/`eviction_policy`の更新は「Podを作り直して空になる」警告を出す。Kind実機（`scripts/e2e/kv-apply-deployed-stack.sh`）で作成→空の再plan→更新→プラン変更の警告→pruneを確認。**既存の制約**: `minerva export`は、他サービス（Pub/Subなど）を有効にしていないProjectでは失敗する（KVは無効でも空扱い）。
- [x] MCP（ツール名は機械的規則で`k_v_get_k_v_store`のようになる。`StopKVStore`も内容が消えるので同じく確認を挟む）: `kv.proto`に`(paas.mcp.v1.tool)`を付与。`DeleteKVStore`・`StopKVStore`・`ReadKVCredentials`・`RotateKVCredentials`は`destructive: true, confirm_field: "kv_id"`で確認を挟む。`services/mcp-adapter/register_kv_test.go`
- [x] Web Console: KVページ（`web/console/src/features/kv`。単体テスト・型・ビルドまで確認。**ブラウザでの実機確認済み**（2026-12-06、Kind、`http://localhost:8000/`。サービス有効化→作成（警告・プラン・eviction）→詳細→接続情報（パスワードは出ない）→停止（確認ダイアログ）→再開→ローテーション（確認ダイアログ）→名前再入力での削除→Deployment・Pod・Secretが消える、まで通した）。実機で見つけた2件を修正済み: ① `scoped-id.ts`の接頭辞に`kv`が無く、作成直後の詳細ページが404になった ② 停止/再開の直後、`suspended`だけ先に変わりphaseが追いつくまでバッジが古いまま止まった（`isInFlight`が食い違いを動作中とみなす）。Config画面の`kvRefs`作成フォームも同日にブラウザで確認済み: KVStoreを作り、「KV references」に`NAME=KV_ID:KEY`を入れて作成→一覧に`KV_URI → kv-…:uri`が出て、実CRDの`spec.kvRefs`に保存された）。一覧・作成（プラン選択、`evictionPolicy`）・停止/再開・削除・設定・接続情報（パスワードなし）・パスワードは「Copy password」/「Copy URI with password」を押したときにだけ`ReadKVCredentials`を呼んでクリップボードへ送り、stateにもDOMにも残さない・ローテーション（確認あり）。**「再起動・停止・プラン変更で内容が消える」を作成画面と操作の確認に明記する**。進捗は`useLiveRefetch`（ADR-0102）
- [x] モックUIテスト（2026-12-06）: MSWの有効サービスに`kv`・`ai`、a11y掃引とvisualに`/kv`・`/jobs`を追加し、スナップショットをCIと同じPlaywrightイメージで再生成（サイドバーの`kv`項目で既存68枚も更新）。**未対象のまま**: Projectスコープの`storage`・`registry`・`pubsub`・`iam/access-requests`・`iam/role-bindings`・`ai`・`services`の掃引と、KVの詳細ページの掃引（別作業）
- [x] Traefik: テナント`KVService`のルーター（ローカルは既存、本番`routers.yml`に追加、`kv_routers_test.go`）とvite proxy。本番の`ServiceOperatorService`用ルーターはPhase 5のchartと一緒に足す
- [x] docs-portalへの自動反映（`make docs`、CLI・MCPのリファレンスが載った）。利用者向けガイド（`web/packages/docs-content/content/kv-store.md`）に「`persistence: NONE`の間は内容が消える前提で書く」「TLSで繋ぐ」「再接続処理」を書いた。`minerva configs create --kv-ref NAME=KV_ID:KEY`を実装しガイドに載せた（`cli/pkg/configrevision`、テスト済み）。ConsoleのConfig画面の`kvRefs`（作成フォーム・一覧、単体テスト）も完了。デプロイ済みスタックで`--kv-ref`を実機確認した（2026-12-06。`config-admin`が古く`kvRefs`のみのConfigを拒否したので再デプロイ。存在しないKVStoreの参照は拒否される）
- [x] `minerva-samples`にKVStoreのサンプルを足した（`applications/kv`、ブランチ`feat/kv-sample`・b053e1a。`kvRefs`の`KV_URI`/`KV_CA`でTLS接続、キー消失は404・再起動中は503。Kind実Valkeyで`/status`・`/hits`・`/keys`を確認。**gVisorのPodへは`kubectl port-forward`が届かない**ので、確認はホストで動かして行った）

## Phase 5: Helm・本番展開

- [x] `deploy/helm/kv-admin`（Platformクラスタに1つ、`kubeClusters`で全workloadクラスタへ）、本番Traefikの`ServiceOperatorService`ルーター（`service-operator-routers.yml`の`service-operator-kv-api`、`operatorServices`に`kv`）、opt-inのNetworkPolicy。`chart_test.go`、`kv_routers_test.go`
- [x] `deploy/helm/orchestrator`に`kv`ブロック（`PLATFORM_KV_ENABLED`・`PLATFORM_KV_IMAGE`）と、`config.secretReaders`に`kv-admin`（必須。`SecretReaderServices`に追加）
- [x] workload-rbac: `templates/kv.yaml`（kv-adminのClusterRole。Secretは`create/update/delete`だけで、読み取りは`env-secret-reader-kv-admin`をOrchestratorが環境Namespaceごとに結ぶ。書き込みは`confine-controller-writes`で`env-*`に限る）。Orchestratorの`bind`許可に`env-secret-reader-kv-admin`。`kv_rbac_test.go`ほか既存テストを更新
- [x] Kindスタックへの組み込み: `releases.tsv`・`releases-platform.tsv`・`kv-admin.yaml`・`kube-clusters.tsv`・`stack.sh`（プレースホルダSecret）・`bootstrap.sh`（trusted SA、`init-catalog`の対象に`kv`）・`mk/image.mk`・audit-network-policies・Traefikの`internalFrom`。`stack-values/kv_test.go`
- [x] 実機で見つけた不具合の修正: ① `ReserveQuota`/`ReconcileQuota`の許可サービス表（`services/project/platform_binding.go`）に`kv`が無く、クォータ予約が拒否された ② `bootstrap.sh`が`kv`のカタログを取り込まず`project.environment.reader`のgrantが拒否された ③ 既存DBの`project_quotas_kind_check`が古い（マイグレーションは編集済み。Kindは手で`ALTER`した）
- [x] RUNBOOK（「KV Service (Valkey)」: 導入順、Secretの扱い、症状→原因→対処、Valkey更新時の再検証）
- [x] Valkeyイメージの固定: `DefaultKVImage`を`valkey/valkey:8.1-alpine@sha256:c3b7a10e…`に固定。更新手順はRUNBOOKとコードのコメント
- [x] デプロイ済みの`kv-admin`・Orchestratorに向けた結合確認: `scripts/e2e/kv-deployed-stack.sh`（CLIで Project作成→`kv`有効化→作成→Available→接続情報（パスワードなし）→資格情報→停止/再開→ローテーション→削除、2026-12-06にKindで通過）。`e2e/devcluster/kv_test.go`はプロセス内のReconcilerのまま（TLSでのPING/SET/GETや禁止コマンドの確認はこちら）
- [~] 容量計画（2026-12-06決定: nanoのrequestsは128Miのまま据え置き、重み・上限も仮置きのまま。実クラスタ複数ノードでの計測後に見直す。C6の実測は`kv-service-spike-results.md`に記載済み。**未了**: 目標数とProject上限・`ReserveQuota`の重みは仮置きのまま。決めるには実クラスタの複数ノードでの計測と、nanoのrequestsを64Miに下げるか、が要る。実測の根拠は「ノード数はrequestsで決まる」）: Phase 0 C6の実測から、1クラスタに載せるKVStore数の目標と`ReserveQuota`の係数を確定（未決9・11）

## 決定待ち・保留

設計書9章と同じ。決まったら該当Phaseの項目に反映する。

決定（2026-12-06）:

- [x] Operator向け`KVPlatformAdminService`（cross-project一覧・強制停止）はv1では置かない。需要が出てから別のADRで決める
- [x] 削除保護（`deletionProtection`）は持たない。`persistence: NONE`で内容はどのみち揮発するため
- [x] Valkeyのバージョン更新は一斉に反映する（イメージ設定を変えると全KVStoreのPodが作り直され、内容は消える。告知手順はRUNBOOKの「Valkey更新時の再検証」）
- [x] Project単位の静的上限の既定値は10個・合計2048MiB（nano=1/small=4/medium=16の重み）のまま確定。実クラスタでの容量計測（Phase 5「容量計画」）の結果で見直す

## 対象外（ADR-0154 Decision 14。需要が出てから別のADRで決める）

レプリカ・HA（Sentinel・Cluster）、永続化、バックアップ、クラスタ外からの接続、複数のデータベース番号、モジュール、利用量の詳細メトリクス（`used_memory`・ヒット率）の公開、共有プラン。
