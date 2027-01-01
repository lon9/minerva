# Project Service 実装 TODOリスト

[project-service-design.md](../design/project-service-design.md) を実装可能な単位に分解したもの。[iam-implementation-todo.md](./iam-implementation-todo.md)と同じ粒度感（各フェーズがそれ自体でRED→GREEN→REFACTORを回せる単位）にしてある。

## 前提: IAM側で本タスクをブロックするもの

- [x] project-service-design.md 3章の未確定事項（サービス間認証）は[ADR-0020](../adr/0020-project-service-owner-bootstrap-bypass.md)で解決済み。Phase3着手のブロッカーは解消された。以下のIAM側実装タスクが新たに発生する（Phase 0/3に反映済み）

## Phase 0: 基盤セットアップ 【完了 2026-09-07】

- [x] `proto/paas/project/v1/project.proto`の新規作成（`ProjectService`: CreateProject/GetProject/ListProjects/DeleteProject/CreateEnvironment/ListEnvironments/DeleteEnvironment）
- [x] `buf generate`で`proto/paas/project/v1/*.pb.go`を生成(TypeScript出力も同時に生成済み)
- [x] `cmd/project-admin/main.go`のスケルトン作成（`cmd/iam-admin`と同じ構成: config読み込み → DB接続 → Connectハンドラ登録 → HTTPサーバ起動）
- [x] IAM Admin側: Project Service用ServiceAccountを作成し、`hydra_client_id`を「信頼済みブートストラップ principal」として設定に登録する仕組みを追加（ADR-0020。iam-service-design.md 10.4章の初期Operator登録と同じ位置付けの設定値）
- [x] IAM Admin側: `CreateRoleBinding`ハンドラに、信頼済みprincipal かつ 対象`project_id`のRoleBinding 0件の場合のみ`CheckPermission`をバイパスする分岐を実装（ADR-0020）。専用ユニットテスト（信頼済みでないPrincipalは拒否／RoleBinding既存のproject_idは通常のCheckPermissionに従う）を追加

## Phase 1: Postgresスキーマ + マイグレーション 【完了 2026-09-07】

- [x] `db/project`パッケージ新設（IAMの`db`パッケージに相当。`//go:embed migrations/*.sql`で自前のマイグレーションを埋め込む、IAMの`db/migrations`とは別ディレクトリ）
- [x] `projects`テーブルのマイグレーション（project-service-design.md 4章のスキーマ）
- [x] `environments`テーブルのマイグレーション（`project_id`への外部キー、`ON DELETE CASCADE`、`(project_id, name)`のUNIQUE制約）
- [x] ローカル開発用`docker-compose.yml`に`project`データベースを追加(既存devボリュームでは初回起動時のみ`docker-entrypoint-initdb.d`が走るため、既存ボリュームを使っている場合は手動作成かボリューム再作成が必要な点に注意)（project-service-design.md 6章: 既存`postgres`サービスに`docker-entrypoint-initdb.d`の初期化スクリプトで追加。新規コンテナは立てない）
- [x] `.env.example`に`PROJECT_ADMIN_DATABASE_URL`を追加(関連するPROJECT_ADMIN_*一式も追加)

## Phase 2: repo層 【完了 2026-09-07】

- [x] `db/projectrepo`パッケージ新設（IAMの`db/repo`に相当）
- [x] `ProjectRepository`: Create/Get/List/Delete
- [x] `EnvironmentRepository`: Create/ListByProject/Delete

## Phase 3: ProjectService CRUD 【完了 2026-09-07】

- [x] `services/project`パッケージ新設（IAMの`services/iam/admin`に相当）
- [x] Project Service自身のClient Credentials Grant取得処理（iam-service-design.md 7章のServiceAccount/Hydra連携）とIAM Adminへの認証済みConnectクライアント配線
- [x] `CreateProject`: Project行作成 → IAM Adminの`CreateRoleBinding`呼び出しでOwner付与（ADR-0020のブートストラップ特例を利用） → 失敗時はProject行を削除して補償（project-service-design.md 3章）
- [x] `GetProject`/`ListProjects`/`DeleteProject`
- [x] Connectハンドラ実装（`cmd/project-admin`への配線）
- [x] ユニットテスト（fakeなIAM Adminクライアント・fakeなrepoでのRED→GREEN。Owner付与失敗時の補償削除パス、補償削除自体が失敗するケースを含む）

## Phase 4: EnvironmentService CRUD 【完了 2026-09-07】

- [x] `CreateEnvironment`/`ListEnvironments`/`DeleteEnvironment`
- [x] Connectハンドラ実装
- [x] ユニットテスト

## 既知のギャップ(Phase 0-4完了時点、次に着手すべき事項)

- [x] **Project Service自身のRPCへの認可チェック未実装** 【解消 2026-09-07】: `GetProject`/`DeleteProject`/`CreateEnvironment`/`ListEnvironments`/`DeleteEnvironment`に`CheckPermission`ガードを追加。
  - 新規`project.*`権限キー5種(`project.read`/`project.delete`/`project.environment.create`/`_.read`/`_.delete`、`services/project/permissions.go`)を追加。`CreateProject`(ADR-0020のブートストラップ特例が前提のため対象外)と`ListProjects`(design doc 5章/8章の既存方針通り全件返却のまま)は意図的にスコープ外
  - シード協調: Project Service独自のシードジョブは追加せず、`admin.SeedIAMPermissions`に`additionalOwnerPermissionKeys`可変長引数を追加して`cmd/iam-admin --seed-iam-permissions`が`project.AllPermissionKeys`も同じジョブでOwnerに付与する(`RegisterBasicRole`が累積リストを上書きする性質上、別ジョブにすると相互に消し合う)
  - `DeleteEnvironment`はリクエストに`project_id`を持たないため、新設の`EnvironmentRepository.Get`/`EnvironmentService.GetEnvironment`で対象Environmentの実際の`project_id`を解決してから認可判定する(confused deputy対策、IAM Adminの`DeleteRoleBinding`と同じパターン)
  - `cmd/project-admin`に`pkg/authz.Dial`によるCheckPermission呼び出し経路を新設(`PROJECT_ADMIN_AUTHZ_FALLBACK_ADDR`、Node Agentソケットパスは`cmd/iam-admin`と共有)
- [x] **IAM Admin側のProject Service用ServiceAccount作成の自動化** 【解消 2026-09-08】: `admin.BootstrapProjectServiceAccount`(`services/iam/admin/bootstrap_project_service_account.go`)を追加し、`cmd/iam-admin -bootstrap-project-service-account=<project-id>`の一発実行フラグとして配線(既存の`-seed-iam-permissions`と同じ一発実行パターン)。指定した`<project-id>`配下に固定名`project-service`のServiceAccountを冪等に作成(既存なら`List`で検索して名前一致するものを返し、`serviceAccountStore`の`UNIQUE(project_id, name)`制約でのエラーを回避)し、Hydraのclient_id/client_secretを標準出力に一度だけ表示する。TDD evidence: `services/iam/admin/bootstrap_project_service_account_test.go`(RED→GREEN、5ケース: 新規作成/既存再利用/別名スキップ/List失敗伝播/Create失敗伝播)
  - 残る手動ステップ: 表示された`hydra_client_id`/`client_secret`を`IAM_ADMIN_TRUSTED_PROJECT_SERVICE_CLIENT_ID`(IAM Admin側)・`PROJECT_ADMIN_HYDRA_CLIENT_ID`/`PROJECT_ADMIN_HYDRA_CLIENT_SECRET`(Project Admin側)に設定して両サービスを再起動すること、および`<project-id>`自体を先に通常の`projectSvc.CreateProject`(Web Console等、既存のOwner自動付与フローをそのまま使う)で作成しておくこと。`PROJECT_ADMIN_ADMIN_ROLE_ID`(IAMの`admin`基本ロールID)の設定も引き続き手動(2026-09-10追記: [ADR-0031](../adr/0031-grant-project-admin-role-rpc.md)で`GrantProjectAdminRole`RPCがサーバー側で名前解決するようになり、この環境変数自体が不要になった)
- [x] **Project Service自身のOwner以外のロール(Editor/Viewer)への`project.*`権限キー未割当** 【解消 2026-09-07】: `services/project/permissions.go`の`AllPermissionKeys`を`ReadPermissionKeys`(`project.read`/`project.environment.read`)と`WritePermissionKeys`(`project.delete`/`project.environment.create`/`project.environment.delete`)に分割。`admin.SeedIAMPermissions`の引数を`additionalOwnerPermissionKeys ...string`から`additionalReadPermissionKeys, additionalWritePermissionKeys []string`に変更し、Owner=Read+Write全付与、Editor=Read+Write付与(IAM自身の権限キーは引き続きOwner限定)、Viewer=Read限定付与とした(`cmd/iam-admin/main.go`の`--seed-iam-permissions`呼び出しを更新)
- [x] **内部用Project(ADR-0025 Decision 1、固定ID)に`CoreServiceEnabler`(Notification Serviceの`iam.security.reviewer`自己付与)が一度も適用されない** 【解消 2026-09-24、[ADR-0057](../adr/0057-internal-project-core-service-enablement.md)】: 内部用ProjectはDBマイグレーション時にseedされ`CreateProject`を経由しないため、`CoreServiceEnabler`が呼ばれる経路が存在しなかった(現状はPROJECT-scope通知イベントが`project.created`/`project.deleted`限定のため実害無し、将来`CoreServiceEnabler`が増えた場合の潜在ギャップ)。`services/project.Service.EnableCoreServicesForInternalProject`(`CreateProject`と同じ`enableCoreServices`ヘルパーを内部用ProjectのIDで呼ぶ、Project行の作成・補償削除は行わない)を新設し、Operator専用の`ProjectPlatformAdminService.EnableCoreServicesForInternalProject`RPC(`cmd/project-admin`の既存内部リスナー`:8084`に相乗り)から呼べるようにした。冪等性はnotification-worker側(`OnProjectServiceEnabled`がRoleBinding重複=`codes.AlreadyExists`を成功扱いにする)で担保。SDK(`sdk/go/projectplatform`、`operator.Client.ProjectPlatform`)・CLI(`minerva-operator bootstrap enable-internal-project-core-services`)・`scripts/dev-bootstrap.sh`(notification-worker起動直後のステップ)まで配線済み。TDD evidence: 各対応パッケージのテスト(`services/notification/service_operator_server_test.go`、`services/project/project_service_test.go`・`platform_server_test.go`、`cmd/project-admin/service_operator_mux_test.go`、`deploy/helm/traefik/dynamic/project_platform_routers_test.go`、`sdk/go/projectplatform/*_test.go`、`cli-operator/internal/bootstrap/enable_internal_project_core_services_test.go`)
  - 残る既知のギャップ(本ADRのスコープ外、別タスク): ~~`DeleteProject`に内部用Project向けの削除ガードが無い~~(2026-09-29解消: `Service.DeleteProject`が`InternalProjectID`に`ErrInternalProject`を返し、`FAILED_PRECONDITION`に写像。Web Consoleも削除ボタンを出さない)、~~`ListProjects`が内部用Projectを全テナントに無条件で見せている~~(2026-09-25、[organization-service-implementation-todo.md](organization-service-implementation-todo.md) Phase 5で解消。下記参照)
- [x] **`ListProjects`の「全件無条件返却」というYAGNI方針、および内部用Projectの全テナント露出** 【解消 2026-09-25、[ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md)】: Organization Service導入([organization-service-implementation-todo.md](organization-service-implementation-todo.md) Phase 5)に伴い、`CreateProject`が`organization_id`必須+`OrganizationPlatformAdminService.CheckMembership`によるメンバーシップ検証、`ListProjects`が`OrganizationPlatformAdminService.ListOrganizationIDsForPrincipal`による絞り込みに変更された。内部用Projectの`organization_id`は予約済み固定UUID(プラットフォームOrganization)にバックフィルされ、一般テナントはそのOrganizationのメンバーではないため`ListProjects`結果に現れなくなった([ADR-0025](../adr/0025-trusted-system-service-role-binding-registry.md)の2026-09-22追記が指摘した既知のギャップの解消)

## Phase 5: 運用・デプロイ

- [x] Traefikルーティング追加 【完了 2026-09-07】: `deploy/helm/traefik/dynamic/routers.yml`に`web-console-project-admin-api`ルーター+`project-admin`サービスを追加(IamAdminServiceと同じ同一オリジン方式: `ProjectServiceName`の`/paas.project.v1.ProjectService/`prefixにスコープ、`minerva-forwardauth-chain`適用、静的catch-allより高優先度)。バックエンドURLは`http://project-admin.project.svc.cluster.local`(Project Serviceは独自Postgres/独自namespace想定のため、IAMの`iam`namespaceとは別の`project`namespace)。ローカル開発用`deploy/dev/traefik/local/routers.yml`にも同様のエントリ(`http://localhost:8082`、`PROJECT_ADMIN_HTTP_ADDR`のデフォルト値)を追加。RED→GREENは`deploy/helm/traefik/dynamic/routers_test.go`に追加したテスト
- [ ] `deploy/helm/project-admin`のHelm chart化: 調査の結果、IAMの`deploy/helm/iam-admin`相当は存在しない(IAM Admin自体もHelm chart化されておらず、調査当時`deploy/helm/`配下は`iam-nodeagent`・`iam-network-policies`・`web-console`のみだった（現在は30超のchartがあり、`iam-admin`・`project-admin`用も存在する）)。参考にすべき既存パターンがないため、本項目はIAM Admin側のHelm chart化タスクと合わせて別途設計してから着手する(スコープ外のまま保留)。**2026-10-03: 設計済み、[ADR-0095](../adr/0095-control-plane-helm-library-chart-and-per-binary-images.md)**（library chart＋サービスごとのchart、イメージはバイナリごと）。実装はlibrary chartとDockerfileの整備から
- [x] 統合テスト 【既存実装で充足済み、2026-09-07確認】: `db/projectrepo/*_test.go`が`db/project/dbtest.NewPostgres`(testcontainers-go経由、Phase2で実装済み)を使って`db/project`の埋め込みマイグレーションを実際に適用した上でrepo層をテストしており、Phase5で求めていた「`db/project/...`の統合テスト」の実体は既にPhase2完了時点で満たされていたことを確認(Docker動作確認済み、`go test ./db/projectrepo/...`全件PASS)

## Phase 6: Web Console統合

[web-console-implementation-todo.md](./web-console-implementation-todo.md)にも追記する。

- [x] `buf.gen.yaml`のTypeScript出力に`paas/project/v1`を追加、`web/packages/api-client`に取り込み（buf.gen.yamlにパッケージ限定フィルタがないため、Phase0のbuf generateで既に生成済み）
- [x] `web/console/src/features/projects`新規実装（一覧・作成。既存`features/iam`と同じ構成）【完了 2026-09-07】: `web/packages/api-client`の`ApiClients`に`projectAdmin`（`ProjectService`）クライアントを追加した上で、`ProjectList`（一覧・作成、`ServiceAccountList`と同じReact Query + `getErrorMessage`規約）を実装し`/projects`ルートに配線
- [x] `app/shell/index.tsx`の「Project Switcher（プレースホルダ）」を実際のProject一覧・切り替えUIに置き換え【完了 2026-09-07】: `ProjectSwitcher`コンポーネントを新規実装。`ListProjects`で取得したプロジェクトを`<select>`で選択でき、選択IDは`localStorage`に永続化(リマウント後も保持)。プロジェクト0件時は`/projects`への作成導線を表示。TDD evidence: 同上
- [x] 既存のrole-bindings/roles/groups等の「Project IDテキスト入力」を、新しいProject一覧からの選択UIに置き換える【完了 2026-09-07】: 共有`ProjectIdSelect`コンポーネント(`web/console/src/features/projects/project-id-select.tsx`、`ListProjects`で取得したプロジェクトを`<select>`表示)を新設し、`RoleBindingList`/`RoleList`/`GroupList`/`ServiceAccountList`/`AccessRequestList`の5画面すべてのProject ID自由入力欄を置き換えた。`ProjectSwitcher`が使っていたlocalStorage読み書きを`web/console/src/lib/current-project.ts`に抽出して共有し、これらの画面は`ProjectSwitcher`が永続化した選択中プロジェクトIDを初期値として消費し、選択変更時は同じキーに書き戻す(画面間・シェルのCurrent Projectと選択状態が同期する)
- [x] コンポーネントテスト（RTL、Connectクライアントはモック）【完了 2026-09-07】: `project-list.test.tsx`(7テスト)・`project-switcher.test.tsx`(3テスト)を新規追加、既存`shell/index.test.tsx`(3テスト)も`AppShell`のauth/query配線変更に合わせて更新。`web/console`全82テストPASS、`tsc --noEmit`・`vite build`も確認済み
- [x] E2Eテスト: ログイン → Project作成 → 作成者にOwner RoleBindingが付与されていることをrole-bindings画面で確認、の一連の流れ 【完了 2026-09-07】: 既存`web/e2e`のPlaywright + `e2e/web_console_test.go`のGoヘルパーを拡張し、Project Service自身のConnectハンドラ(独自Postgres、trusted ServiceAccount経由のADR-0020ブートストラップバイパス込み)をハーネスに組み込んだ上で新規E2Eテストを追加。この過程で、Phase 6直前のコミットでProject ID自由入力欄が`ProjectIdSelect`(実プロジェクト一覧から選択)に置き換わっていたにもかかわらず、既存E2Eの固定`projectId`フィクスチャがProject Service側に実在するProject行を指していなかった実バグを発見・修正(`projectSvc.CreateProject`を使った実フィクスチャ作成に置き換え)

## Phase 7: CLI/SDK

[cli-sdk-design.md](../design/cli-sdk-design.md)（IAM向けに書かれたが6.2/6.3章はProjectを拡張の具体例として使っている設計)に従い、既存`sdk/go/iam`・`cli/pkg/iam`と同じ構成でProject Service分を追加する。

- [x] `sdk/go/project`: `CreateProject`/`GetProject`/`ListProjects`(イテレータ)/`DeleteProject`・`CreateEnvironment`/`ListEnvironments`(イテレータ)/`DeleteEnvironment`をラップする1:1のGo SDKクライアント 【完了 2026-09-08】: `sdk/go/iam`と同じくproto定義に忠実なメソッドのみ持ち、確認プロンプト等のUX判断は一切持たない。`sdk/go/client.go`の`Client.Project`フィールドとして同一gRPC接続上に配線(design doc 8.2章)
- [x] `cli/internal/project`: `minerva project create/get/list/delete`・`minerva project environments create/list/delete` 【完了 2026-09-08】: `cli/pkg/iam/groups.go`と同じ構成(`cmdutil.Column`によるtable/json/yaml出力、`Delete*`の確認プロンプト、`--limit`によるページング打ち切り)。`ProjectService`proto に`GetEnvironment` RPCが存在しないため`environments get`コマンドは意図的に未実装。`cli/cmd/minerva/main.go`に`root.AddCommand(project.NewCommand(f))`を1行追加して配線。TDD evidence: 同上
- [ ] E2Eテスト(design doc 10章の第3層、実Hydra + testcontainers): 本フェーズでは未着手(既存`cli/pkg/iam`自体もリソースCRUDのE2Eスイートを持たず`e2e/...`はdevice flowログインのみ対象のため、既存の非対称性をそのまま引き継いでいる)。将来IAM側でCLIリソースCRUDのE2Eパターンが確立された時点で合わせて追加を検討

## Phase 8: Projectライフサイクル・非同期カスケード・サービス申告契約

[ADR-0074](../adr/0074-project-lifecycle-soft-delete-and-async-cascade.md)・[ADR-0075](../adr/0075-service-lifecycle-declaration-in-service-operator-contract.md)・[ADR-0076](../adr/0076-service-enablement-policy-core-always-on-workload-opt-in.md)（2026-09-29 accepted）の実装。Phase 3の`DeleteProject`（同期削除）を置き換える。**各項目は、TDD（RED→GREEN）で進める。**

### 8a: 申告契約（ADR-0075）

- [x] 【完了 2026-09-29】`proto/paas/serviceoperator/v1/service_operator.proto`: `DescribeCatalogResponse.lifecycle`（`enablement`/`depends_on`=`ServiceDependency{service_name, kind=HARD|SOFT}`の配列/`handles_project_deletion`。ADR-0075 Decision 5）と`OnProjectDeleted` RPC（`Status`列挙: `DONE/IN_PROGRESS/FAILED`）を追加。`buf lint`・`buf breaking`を通す。**注**: buf lintのENUM_VALUE_PREFIXにより、値名は`KIND_HARD/KIND_SOFT`・`ENABLEMENT_ALWAYS_ON/OPT_IN`・`STATUS_DONE/IN_PROGRESS/FAILED`と接頭辞つきにした（意味はADRのHARD/SOFT等と同じ）
- [x] 【完了 2026-09-29】IAM: `trusted_system_services`に`enablement`・`depends_on`・`handles_project_deletion`列を追加するマイグレーション。`InitializeServiceCatalog`が`lifecycle`を保存し、**依存の循環を登録時に拒否する**（TDD）（migration 000019、`db/repo`+`services/iam/admin`。循環はpkg/svcgraphで登録時に拒否）
- [x] 【完了 2026-09-29】IAM: ライフサイクル宣言つきの一覧を返す`ListRegisteredServices`（`RequireTrustedSystemService`ガード）（Operatorにも開放済み）
- [x] 【完了 2026-09-29。audit/notificationの`handles_project_deletion`は、各サービスの`OnProjectDeleted`実装までfalseだった。notification（2026-09-29）・audit（2026-09-30）ともtrueへ切り替え済み】既存の`ServiceOperatorService`実装（project/audit/notification）に、`lifecycle`の申告を追加（`OnProjectDeleted`は`handles_project_deletion=false`なら未実装で可）

### 8b: 有効化・無効化の依存検査（ADR-0075 Decision 4、ADR-0076）

- [x] 【完了 2026-09-29】依存グラフの純粋ロジック`pkg/svcgraph`（循環検査・`EnableOrder`・`BlockingDependents`・`DeletionStages`）。IAM登録時の循環拒否、Project ServiceのEnable/Disable/カスケードが共有する（coverage 96.4%）

- [x] 【完了 2026-09-29】`EnableService(x)`: `depends_on`の推移閉包のうち`OPT_IN`で未有効のものを、依存先から順に自動で有効化する。未登録の依存先は失敗（`FAILED_PRECONDITION`、有効化すべきサービス名を詳細に含める）（`WithServiceRegistry`。途中失敗は新規分を逆順で補償削除。FAILED_PRECONDITIONへ写像）
- [x] 【完了 2026-09-29】`DisableService(x)`: 有効済みの依存元があれば拒否する
- [x] `CreateProject`の`CoreServiceEnabler`の対象を、基盤サービス（Notification等）のみに縮める **（完了確認 2026-10-03: `cmd/project-admin/main.go`は`notificationEnabler`のみを`project.NewService`へ渡し、`project.environment.reader`の自己付与はApplicationの`OnProjectServiceEnabled`が担う）**。`project.environment.reader`の自己付与は、Applicationの`OnProjectServiceEnabled`へ移す（application-execution-implementation-todo.md参照）

### 8c: Projectライフサイクル（ADR-0074 Decision 1）

- [x] 【完了 2026-09-29】マイグレーション: `projects.state`（`ACTIVE/DELETE_REQUESTED/DELETING/DELETED`）・`delete_requested_at`列。既存行は`ACTIVE`（db/project/migrations 000006）
- [x] 【完了 2026-09-29】`DeleteProject`を論理削除（`DELETE_REQUESTED`）に変更し、即時返却する。`UndeleteProject` RPCを追加（猶予期間中のみ）（`UndeleteProject`は`project.project.delete`権限を流用。Projectに`state`/`delete_requested_at`を公開）
- [x] 【完了 2026-09-29】猶予期間（既定30日、コード上の定数）満了を検知して`DELETING`へ進める定期処理（`DeletionCascade.startExpired`）
- [x] 【完了 2026-09-29】通知イベントの発行時点の変更（ADR-0074の追記(c)）: `DeleteProject`成功時の`project.deleted`を`project.delete_requested`に置き換え、`UndeleteProject`時に`project.undeleted`、`DELETING`への遷移時（カスケード開始前）に`project.deleting`を発行する。最終の`project.deleted`は通知としては発行せず、監査イベントにのみ記録する（`recordProjectDeletedEvent`の名前と発行時点の見直し）（`project.delete_requested`/`project.undeleted`/`project.deleting`を実装。監査イベント側の最終`project.deleted`は未着手）
- [x] 【完了 2026-09-29】**未決事項の決定**: `CheckPermission`でProject状態を見る（option 2）。Project ServiceがNATS JetStream（`PROJECT_STATE`）へ状態を発行し、IAM Adminが購読して`project_states`に保存・Projectキャッシュを無効化、IAM Authzがキャッシュミス時（L3）に`DELETE_REQUESTED`＝readerティア＋`project.project.delete`のみ、`DELETING/DELETED`＝全拒否へマスクする（[ADR-0090](../adr/0090-nats-jetstream-for-platform-state-events-and-project-state-authz.md)。`WithProjectStates`、`ProjectStateService`、`IAM_ADMIN_NATS_URL`で有効化。L1の反映遅延は最大5秒）。実NATS+Postgres+Valkey越しのe2e（`e2e/project_state_authz_test.go`）も追加済み（2026-09-29。Relay→NATS→`ProjectStateService`→`CheckPermission`でACTIVE/DELETE_REQUESTED/Undelete/DELETING/DELETEDを確認。`WithProjectStates`を外すとFAILすることを変異で確認）
- [x] 【完了 2026-10-07】**OPT_INサービスの有効化を認可に反映し、拒否理由を区別する**（[ADR-0100](../adr/0100-service-enablement-masks-effective-permissions-with-distinct-deny-reason.md)）: 有効化していないOPT_INサービスのテナントRPC（例: Storageの`CreateBucket`）が、`requirePermission`だけを通って成功していた漏れを塞ぐ。IAM Authzがキャッシュミス時（L3）に、未有効のOPT_INサービスの権限を実効権限から落とす（`WithServiceEnablements`、`rbac.Catalog.PermissionSetForServices`、`PermissionSet.Without`）。有効化の状態は、ADR-0090と同じ経路でIAMへ届ける: `projects.services_version`/`services_published_version`の2列（表を足さないoutbox。`ServiceEnablementRepository.Create/Delete`が同じ文でversionを上げる）→`ServicesRelay`（Relay/Reconcile、起動時に1回Reconcile）→`PROJECT_SERVICES`ストリーム（`pkg/projectservices`）→IAM Adminの`ProjectServicesService`（`project_service_enablements`に保存＋`InvalidateProject`）。`CheckPermissionResponse.deny_reason`を足し、`DENY_REASON_SERVICE_NOT_ENABLED`は**マスクがなければその権限を持っていた主体にだけ**返す（権限のない主体にはProjectの有効サービスを漏らさず`PERMISSION_DENIED`）。L2のエントリは`rbac.Effective{Granted, ServiceDisabled}`（長さ接頭辞つき。旧形式の読み取りは設けない）、Node AgentのL1は理由もキャッシュする（バッチ呼び出し由来の理由不明な拒否は、単一の`CheckPermission`ではL1で返さず転送する）。`pkg/permcheck.Require`が`SERVICE_NOT_ENABLED`を`FAILED_PRECONDITION`（有効化すべきサービス名と`EnableService`を示す）へ変換するため、各サービスの`requirePermission`は無変更。`iam_authz_readonly`ロールに`project_service_enablements`・`project_states`・`trusted_system_services(service_name, enablement)`のSELECTを付与（`project_states`はADR-0090から漏れていた）。実NATS+Postgres+Valkey越しのe2e（`e2e/service_enablement_authz_test.go`）も追加。**運用上の注意**: `IAM_ADMIN_NATS_URL`・`PROJECT_ADMIN_NATS_URL`が未設定だとOPT_INサービスが全Projectで拒否される（`make dev-bootstrap`が`.env`に既定値を書く。RUNBOOKのCommon issuesに追記）。**未実施**: 各OPT_INサービス（config/build/application等）の実機での目視確認、Web Console/CLIでの`FAILED_PRECONDITION`の表示確認、e2e全体（`./e2e/...`）の回帰実行、ADR-0090の本文の「`outbox`表」と実装（2列）のずれの修正

### 8d: 非同期カスケード（ADR-0074 Decision 2〜4）

- [x] 【完了 2026-09-29】マイグレーション: `project_deletion_tasks(project_id, service_name, state, attempts, last_error, updated_at)`（000007）
- [x] 【完了 2026-09-29】`DELETING`遷移時に、宛先（`ALWAYS_ON`＋そのProjectで有効な`OPT_IN`、かつ`handles_project_deletion=true`）をスナップショットしてタスクを作成（`DeletionCascade.snapshot`）
- [x] 【完了 2026-09-29】駆動ループ（Postgresのadvisory lockで単一実行）: 依存の逆トポロジカル順に段階実行し、同じ段は並列。冪等な`OnProjectDeleted`を繰り返し呼び、`DONE`まで再試行（指数バックオフ）（30秒周期。`cmd/project-admin`に配線済み）
- [x] 【完了 2026-09-29】失敗の上限超過は`FAILED`にして運用者へ通知（Notification Service）（`MaxDeletionAttempts`到達の遷移時に1回だけ、PROJECTスコープ・ERRORの`project.deletion_failed`を発行。payloadは`service_name`と`reason`（512バイトで切り詰め）。IAMは最後の段で`FAILED`中は走らないため、RoleBindingで受信者を解決できる）。運用者による手動の再駆動・スキップの手段は8e
- [x] 【完了 2026-09-29】IAMは特別扱いしない: 全サービスがIAMに`HARD`依存する（ADR-0075 Decision 5）ため、IAMは依存グラフの末端＝最後の段になる。IAM自身が`OnProjectDeleted`を実装する（[iam-implementation-todo.md](./iam-implementation-todo.md) Phase 15。ADR-0074の追記(a)）。専用の`DeleteProjectAuthorizationData`直接RPCは設けない（IAM Admin側の実装・Traefikルーティング・dev-bootstrap/RUNBOOK手順まで完了）
- [x] 【完了 2026-09-29】`project_deletion_tasks.state`に`SKIPPED`を加える。依存順序の判定では`DONE`と同様に扱う（ADR-0074の追記(d)）（状態と順序判定は実装済み。運用者のスキップ操作は8e）
- [x] 【完了 2026-09-29】全タスクが`DONE`で`DELETED`（トゥームストーン）へ。Project IDの再利用を防ぐ
- [x] 【完了 2026-09-29】`GetProjectState(project_id)`相当の最小の読み取りRPC（`DELETED`か否かのみ）。各サービスの定期照会はv1では実装しない（ADR-0074 Decision 6）が、後から足せるように用意する（`ProjectPlatformAdminService.GetProjectState`。ガードは`RequireTrustedSystemService`のみでOperatorは対象外。存在しないproject_idはNotFoundにせず`deleted=false`、空のproject_idはInvalidArgument）
- [x] 【完了 2026-09-29】監査イベント: Project削除の要求・満了・完了を記録する（`pkg/auditlog`）（要求・取消しは`DeleteProject`/`UndeleteProject`で記録済み。満了＝`project.project.deletion_started`・完了＝`project.project.deleted`を`DeletionCascade`が記録する。呼び出し元がいないため、actorは`service_account`/`project-service`固定（`ActorType`にsystemは追加しない））
- [x] 【完了 2026-09-29】e2e: 依存順（Release → Build → Application・Registry・Storage → IAM）で実行されること、`FAILED`のサービスがあるとProjectが`DELETING`のまま残ること、猶予期間中の`UndeleteProject`で`ACTIVE`に戻ること（`e2e/project_deletion_cascade_test.go`。実Project Postgres（Project・タスク・advisory lock）＋実IAM（Postgres・Valkey、最終段は実`ProjectDeletionService`）。IAM以外のサービスは記録用のfake。時計は`Now`で操作。変異確認済み: 段の走査順を逆にすると順序テストが、FAILEDを終端扱いにすると保持テストがREDになる。ゲートウェイ越し・実サービスプロセス越しではない）

### 8e: Operator向けRPC（ADR-0077 Decision 1）

前提: 8d。ガードは`pkg/caller`のOperator判定。`ProjectPlatformService`（内部エントリポイント、ADR-0022）に置く。

- [x] 【完了 2026-09-29】`ListProjectDeletions(state_filter, page)`: `DELETE_REQUESTED/DELETING/DELETED`のProjectと、進捗の集計（`DONE/IN_PROGRESS/FAILED/SKIPPED`の件数、猶予期間の満了時刻）（TDD）（集計は`PENDING`を含む5状態。`state_filter`空は3状態すべて、`ACTIVE`/`UNSPECIFIED`は`InvalidArgument`。id順のkeyset pagination、page_sizeは既定50・上限200、不正なpage_tokenは`InvalidArgument`。`WithDeletionSummaryReader`未配線は`Unimplemented`）
- [x] 【完了 2026-09-29。`ListProjectDeletions`は未着手】`GetProjectDeletion(project_id)`: 状態と各時刻、宛先タスクの一覧（`service_name`・段・`state`・`attempts`・`last_error`・`updated_at`）、宛先間の依存の辺（種類つき）（TDD）（`段`は`svcgraph.DeletionStages`の段番号で、依存元が小さい。辺は両端が宛先タスクのものだけ。ACTIVE・存在しないProjectは`NOT_FOUND`、`WithDeletionStatusReader`未配線は`Unimplemented`）
- [x] 【完了 2026-09-29】`RetryProjectDeletionTask(project_id, service_name)`: `FAILED`のタスクを`PENDING`に戻し、`attempts`をリセットする。`FAILED`以外は`FAILED_PRECONDITION`（TDD）（`ProjectPlatformAdminService`に追加。`DeletionTaskRepository.RetryFailedTask`は`state='FAILED'`条件付きUPDATEで、ドライバが並行して動かしたタスクを上書きしない。存在しないタスクは`NOT_FOUND`。`WithDeletionTaskOperator`未配線は`Unimplemented`）
- [x] 【完了 2026-09-29。MCPのtool annotationは未着手（CLI/SDK/MCP側の作業）】`SkipProjectDeletionTask(project_id, service_name, reason)`: `FAILED`のタスクを`SKIPPED`にする。`reason`は必須。MCPのtool annotationは`destructive`（TDD）（`attempts`・`last_error`は失敗の履歴として残す。reasonは空白のみもInvalidArgument）
- [x] 【完了 2026-09-29】再試行・スキップを監査イベントに記録する（誰が・どのProject・どのサービス・理由）（`project.project.deletion_task_retried`/`_skipped`。actorはOperator、metadataに`service_name`（スキップは`reason`も）。失敗した呼び出しも`error`として記録し、`success`にはしない）
- [x] 【完了】IAM: `ListRegisteredServices`のガードを、信頼済みシステムサービスに加えてOperatorにも広げる（[iam-implementation-todo.md](./iam-implementation-todo.md) Phase 15）（`requireOperatorOrTrustedSystemService`。bfb833e）
- [x] 2026-10-03追加（ADR-0077のAddendum）: スキップした運用者と理由を`ProjectDeletionTask`に載せ、Operator Consoleの詳細パネルに表示する（2026-10-31）。`project_deletion_tasks.skipped_by/skip_reason`（マイグレーション000006を直接編集）、`ProjectDeletionTask.skipped_by/skip_reason`、`SkipProjectDeletionTask`の理由は`MaxDeletionFailureReasonBytes`（512）超過で`InvalidArgument`。Operator Consoleの詳細パネルと`minerva-operator projects deletions get`の列に表示
- [x] 【完了 2026-09-29】画面側は[web-console-implementation-todo.md](./web-console-implementation-todo.md) Phase 12
- [x] 【完了 2026-10-07】`EnableService`/`DisableService`/`ListEnabledServices`の操作面: テナントWeb Consoleに「Services」ページ（`web/console/src/features/services`。一覧は当初固定だったが、2026-10-17に`ListAvailableServices`で動的取得へ変更、ADR-0075の追記）、SDK（`sdk/go/project/service.go`）、CLI（`minerva project services enable|disable|list`）を追加。これが無くConsoleで作ったProjectはapplication等を有効化できず`project.environment.read`のPermissionDeniedになっていた。MCPは既存のtool定義で対応済み。未検証: 実環境での目視確認
- [x] 【完了 2026-10-17】`ListAvailableServices`（`project.service.read`）: IAMレジストリから`OPT_IN`のサービスを説明文・依存先つきで返す。説明文は各サービスの`ServiceLifecycleSpec.description`で申告（`trusted_system_services.description`。マイグレーション000018を直接編集したため既存の開発DBは作り直しが必要）。Servicesページの固定一覧を廃止。未検証: 実環境での目視確認

## Phase 9: 名前の変更（`UpdateProject` / `UpdateEnvironment`）【完了 2026-10-31】

作成後に名前を変えられなかったため、更新系RPCを足した。変更できるのは`name`だけ（`organization_id`・`cluster_id`は不変、ADR-0058・ADR-0097）。`description`などの属性は、必要になるまで足さない。

- [x] `ProjectService.UpdateProject(project_id, name)`: `project.project.update`（writer）で守る。`ACTIVE`のProjectだけ改名でき、`DELETE_REQUESTED`以降は`FAILED_PRECONDITION`、未知のIDは`NOT_FOUND`、空白だけの名前は`INVALID_ARGUMENT`（認可の後で検査し、認可前に存在や形式を漏らさない）。`state_version`は動かさない（ライフサイクル遷移ではなく、ProjectStateChangedを再発行しない）。Project名には一意制約がないため重複は許す。`db/projectrepo.ProjectRepository.UpdateName`は単一のUPDATE（`state = 'ACTIVE'`条件つき）
- [x] `ProjectService.UpdateEnvironment(project_id, environment_id, name)`: `project.environment.update`（writer）で守る。`GetEnvironment`と同じく、認可は呼び出し元が渡した`project_id`で先に行い、別Projectの環境は`NOT_FOUND`（改名による混同代理を防ぐ）。Project内の名前重複は`ALREADY_EXISTS`（`(project_id, name)`のUNIQUE違反を`projectrepo.ErrNameTaken`に写像）。Namespaceは`env-<environment_id>`なので改名で作り直されない
- [x] 監査: `UpdateProject`を`project.project.update`で記録（success／denied／error。metadataに新しい名前、256バイトで切り詰め）。`UpdateEnvironment`は、`CreateEnvironment`・`DeleteEnvironment`が記録されていないのに合わせて記録しない。通知は発行しない（知らせる対象がない）
- [x] 権限キー`project.project.update`・`project.environment.update`を`WritePermissionKeys`・`PermissionSpecs`に追加（`DescribeCatalog`経由でIAMのカタログに載る。`seed-iam-permissions`は`AllPermissionKeys`を使うため追加作業なし）
- [x] SDK（`UpdateProject`・`UpdateEnvironment`）、CLI（`minerva project update <id> --name`、`minerva project environments update <id> --project --name`）、MCP（protoの`(paas.mcp.v1.tool)`から自動生成）、Web Console（プロジェクト一覧・Environment一覧の「Rename」ダイアログ。`web/console/src/lib/rename-dialog.tsx`）、docs-portalの生成物
- [x] Environment CRDの注釈`paas.dev/environment-name`は改名に追従しない件（2026-10-31）: 表示専用で誰も読まないため、注釈そのもの（`AnnotationEnvironmentName`、`envensure`の付与、OrchestratorのNamespaceへの転記）を廃止した。Environment名の正本はProject Service。ADR-0059を更新
- [x] 【完了 2026-10-31】`CreateEnvironment`の既存の不整合を直した: 名前重複が`INTERNAL`になっていたのを`ALREADY_EXISTS`（`projectrepo.ErrNameTaken`。`UpdateEnvironment`と共通の`nameTakenError`）に、空・空白だけの名前が通っていたのを`INVALID_ARGUMENT`（権限チェックの後）にした
- [x] dev serverでのConsoleの目視は**不要**（2026-10-31、lon9の判断）。実Postgres以外（実IAM・実Traefik）を通した通しは、2026-10-31にKind stack（Helm導入）で手動で通った: `minerva`（テナントCLI）を`localhost:8000`（Traefik→ForwardAuth→実IAM）経由で使い、Organization・Project作成→`project services enable database`→Environment作成→Databaseの作成まで成功。**自動化したe2eテストは無い**（`e2e/devcluster`に上記の通しは無い）

---

## レビュー由来の項目（2026-11-17 追加）

Product Experience ReviewとWeb Consoleのデザインレビューから、本書の範囲に当たる項目。正本は [`docs/todo/review-followup-implementation-todo.md`](review-followup-implementation-todo.md) で、状態はそちらで管理する。ここは索引で、本書の既存の項目は変更していない。

- **DES-17** EnvironmentのAPIに状態を返すかを決める
- **DES-19** 上限と残量の見せ方を決める
- **IMP-35** 削除要求中のProjectへの作成を、原因の分かるエラーにする
- **IMP-43** 状態の共通形を実装する（要約、理由、削除中Projectの理由）
- **IMP-44** Environmentに状態を足す
- **IMP-48** Projectの上限と現在数を返すRPCとコマンドを足す
- **IMP-50** サービス有効化の直後に「有効でない」と拒否される遅れを無くす

## Architecture Review由来の未完了項目（索引）

正本は [`docs/todo/review-followup-implementation-todo.md`](review-followup-implementation-todo.md)。状態はそちらで管理し、ここは本書の範囲に当たる未完了項目への索引（2026-11-21、DOC-05）。本書の既存の項目は変更していない。

- TST-07 状態リレーの配送上限到達の再現（部品テストのみ。リレーから実IAMまでの通しは未了）
- INV-12 登録が外れたサービスの削除カスケード（2026-11-21にフェイルクローズで実装済み。`DeletionCascade.snapshot`）
