# Organization Service 実装 TODOリスト

[organization-service-design.md](../design/organization-service-design.md)を実装可能な単位に分解したもの。Notification/Audit実装TODOと同じ粒度感(各フェーズがそれ自体でRED→GREEN→REFACTORを回せる単位)にしてある。**2026-09-25時点で、ADR-0058([0058-organization-service-membership-and-mandatory-project-scope.md](../adr/0058-organization-service-membership-and-mandatory-project-scope.md))・設計ドキュメントの作成、Phase 0〜4(基盤・スキーマ+repo層・コアCRUD・内部限定RPC・`cmd/organization-admin`エントリポイント)、Phase 5(Project Service側の`organization_id`統合)、Phase 6全項目(Web Console UI・CLI/SDK・MCP確認・docs-portal再生成)が完了。2026-09-25、Dockerの実動作を`db/cache`で確認した上で`db/projectrepo`(`go test -count=1 ./db/projectrepo/...`、全PASS・23.7s)と`e2e`(`go test -count=1 ./e2e/...`、全PASS・123.8s)を実行時確認し、コンパイル時検証のみだった状態を解消。2026-09-25、Phase 1〜4に残っていた3件のチェックボックス(Docker前提確認・別リスナー公開テスト・dev-bootstrap.shのプラットフォームOrganization自動生成)を確認したところ実装は既に完了済みだったため、ドキュメントの記載漏れとしてチェック済みに更新。残るはPhase 7のみ**。

## 前提: 着手前に決めるべきこと

- [x] Organization自体の認可モデル: IAMのRBACスコープを拡張せず自己完結型メンバーシップとする([ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md))
- [x] 階層構造: フラットのみ、サブOrganizationは作らない([ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md))
- [x] Project⇔Organizationの関係: 必須の1対1、Project Service側の`organization_id`列で表現する([ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md))
- [x] Organization Service停止時のフェイルモード(fail-closed vs 縮退運用)を決める([organization-service-design.md](../design/organization-service-design.md) 8章、Phase 5着手前に決定する)。2026-09-25、fail-closedに決定([ADR-0058の追記](../adr/0058-organization-service-membership-and-mandatory-project-scope.md#2026-09-25-追記-phase-5実装時の確定事項))
- [x] Docker前提の確認(AGENTS.md「Docker/WSL2 caveat」): Phase 1着手前に`go test ./db/cache/...`で確認する。Phase 1着手時点でDocker正常動作を確認済み(全17テストがtestcontainers実Postgresに対してGREEN)。2026-09-25、`go test ./cmd/organization-admin/... -race`でもtestcontainers実Postgresへの接続を再確認

## Phase 0: 基盤セットアップ

- [x] `proto/paas/organization/v1/organization.proto`(公開`OrganizationService`)・`organization_platform.proto`(内部限定`OrganizationPlatformAdminService`)の新規作成。`buf lint`・`buf breaking`を通す(2026-09-24)
- [x] `buf generate`配線の確認(既存の`buf.gen.yaml`は新規ディレクトリを自動的に拾うはずだが、生成物が正しく`proto/paas/organization/v1/`配下・`organizationv1connect/`に出力されることを確認)(2026-09-24)
- [x] `db/organization/`ディレクトリ雛形(`migrate.go`の`embed.FS`配線、`db/project/migrate.go`と同型)(2026-09-24)

## Phase 1: スキーマ+マイグレーション+repo層

- [x] `db/organization/migrations/000001_create_organizations.up.sql`/`down.sql`(2026-09-24)
- [x] `db/organization/migrations/000002_create_organization_members.up.sql`/`down.sql`(2026-09-24)
- [x] `db/organizationrepo/organization_repository.go`: Create/Get/List(TDD、`db/projectrepo/project_repository.go`と同型)。design doc 3.1節の「呼び出し元principalが所属するOrganizationのみ返す」を満たすため、Listに加えて`ListByIDs`(id集合によるフィルタ)を実装(2026-09-24)
- [x] `db/organizationrepo/member_repository.go`: AddMember/RemoveMember/ListMembers/IsMember/ListOrganizationIDsForPrincipal(TDD)。RemoveMemberの最後の1人のowner保護はcheck-then-delete分離ではなく単一の条件付きDELETE文で実装し、並行削除に対するレース窓を作らない(2026-09-24)
- [x] testcontainers-goによる統合テスト。Docker正常動作を確認、全17テストがtestcontainers実Postgresに対してGREEN(2026-09-24)
- [x] カバレッジ確認: `db/organizationrepo`79.2%(既存`db/projectrepo`の55.7%を上回る。未到達分岐はDBエラー時のラップ処理・SQL側ガードにより到達不能な防御的フォールバックのみ)

## Phase 2: コアCRUD(自己完結型認可)

- [x] `services/organization/organization_service.go`: `CreateOrganization`(作成者を`organization_members`にownerとして同時insert)/`GetOrganization`/`ListOrganizations`(呼び出し元principalの所属分のみ)(2026-09-24)。`CreateOrganization`の失敗時補償は`project_service.go`の`CreateProject`と同型(owner追加失敗時にOrganization行を補償削除)
- [x] `services/organization/member_service.go`: `AddMember`/`RemoveMember`(owner限定、最後の1人のowner削除を拒否)/`ListMembers`(2026-09-24)。owner限定・最後の1人のowner保護は`db/organizationrepo`側で実装済みのものをそのまま伝播
- [x] `services/organization/connect_server.go`: 公開`OrganizationService`のConnectハンドラ。認可チェックは3.1節の通り`organization_members`参照のみ(IAM `CheckPermission`を呼ばない)(2026-09-24)
- [x] カバレッジ確認: `services/organization`88.6%(2026-09-24)

## Phase 3: 内部限定RPC(Project Service連携用)

- [x] `services/organization/platform_server.go`: `OrganizationPlatformAdminService`の`CheckMembership`/`ListOrganizationIDsForPrincipal`。ガードは`requireTrustedSystemService`相当([ADR-0049](../adr/0049-platform-status-via-access-token-claims.md)のclaimベース判定、既存の`pkg/caller`を再利用)(2026-09-24)
- [x] 公開`OrganizationService`とは別リスナーで公開されることを確認するテスト(`cmd/organization-admin`側、Phase 4)。`cmd/organization-admin/http_mux_test.go`の`TestNewHTTPMux_DoesNotServeOrganizationPlatformAdminService`/`TestNewPlatformHTTPMux_DoesNotServeThePublicOrganizationService`で実装済み、2026-09-25に`go test ./cmd/organization-admin/...`でGREEN確認(Phase 4完了時点で実装されていたが本チェックボックスの更新が漏れていた)
- [x] カバレッジ80%以上を確認: `services/organization`88.7%(2026-09-24)
- [x] （記録漏れの追記、2026-09-25）`OrganizationPlatformAdminService`(`PlatformHTTPAddr`)はTraefikのpublic/internalどちらのentryPointからもルーティングしない設計であることを確認。到達経路はProject Admin/IAM Adminからの固定addr直接gRPC dialのみ(上記のためTraefikルーター定義自体が存在せず、`deploy/helm/traefik/dynamic/*.yml`に追加すべき項目はない)。実装は完了済みでバグではないが、`docs/architecture/control-plane-architecture.md` 2.1節の図レビューで気づいた際にこのTODOへの記載が無いことが判明したため、追跡漏れ防止のため転記する

## Phase 4: `cmd/organization-admin`エントリポイントと運用配線

- [x] `cmd/organization-admin/main.go`/`config.go`(2026-09-24)。`cmd/project-admin`とは異なり公開`HTTPAddr`(既定`:8093`)と内部限定`PlatformHTTPAddr`(既定`:8094`)の2リスナーのみで、`ServiceOperatorHTTPAddr`は持たない: Organization ServiceはIAMの per-project `EnableService`フローの対象に一度もならない(ADR-0058—ProjectそのものよりMastersに位置し、Projectが1つも無い段階から使われる)ため、`cmd/notification-admin`と同じ理由で`ServiceOperatorService`自体は実装しない。Organization Serviceは`IamPlatformAdminService`もIAM Authzの`CheckPermission`も一切呼ばない(ADR-0058の自己完結型メンバーシップ)ため、必須env varは`ORGANIZATION_ADMIN_DATABASE_URL`のみ
- [x] `cmd/organization-admin/audit.go`/`notification.go`(2026-09-24)。`pkg/auditlog`/`pkg/platformevents`のRecorder配線は`cmd/project-admin`の同名ファイルと同型。`services/organization/audit.go`/`notification.go`でOrganization作成・メンバー追加/削除の監査ログ・通知イベントを発行する(監査イベントはOrganizationに紐づくtenant projectが無いため、`cmd/audit-admin`と同じ`ORGANIZATION_ADMIN_INTERNAL_PROJECT_ID`(既定は seeded internal Project)にスコープする。通知イベントはPRINCIPAL scopeで対象principalへ発行)
- [x] Makefile `DEV_PROCS`・`Procfile`・`.air/organization-admin.toml`への追加(2026-09-24)。当初は`DEV_PROCS`本体には含めず、`audit-writer`/`audit-admin`と同じ opt-in 扱い(`make dev-organization`)とした: Phase 4時点ではOrganization Serviceを無条件に呼び出す既存コードが無いため(Phase 5でProject ServiceのCreateProjectが`organization_id`必須になって初めて必須依存になる)。2026-09-25 追記: Phase 5完了後もこの opt-in 扱いのまま取り残されており、`make dev`だけではCreateProject/ListProjectsがfail-closedで落ちる状態になっていた(Procfileのnotification-worker同様の必須依存のドキュメント更新漏れ)。`organization-admin`を`DEV_PROCS`本体に追加して`notification-worker`と同格の必須プロセスとし、`dev-organization`ターゲットは削除、Procfileのコメントも修正して解消。なお`cmd/project-admin/dialOrganizationPlatformAdmin`はproject-admin既存の信頼済みServiceAccount資格情報を再利用するだけで別registrationは不要なため、`scripts/dev-bootstrap.sh`側の変更は不要と確認済み
- [x] `scripts/dev-bootstrap.sh`: 専用の「プラットフォームOrganization」自動生成を追加([organization-service-design.md](../design/organization-service-design.md) 7章、内部用Projectの割当先)。2026-09-25、Phase 6で解消: 当初の想定(本項目が書かれた時点の`dev-bootstrap.sh`からのCLI呼び出し)は調査の結果誤りと判明し、`dev-bootstrap.sh`側の変更は不要だった。実際の解決策はPhase 6参照: プラットフォームOrganizationはマイグレーションでシード(`db/organization/migrations/000003_seed_platform_organization`)、ブートストラップOperatorのメンバー登録はIAM Adminのログイン時granter(`OrganizationPlatformAdminService.EnsurePlatformOrganizationMembership`)で冪等に行う
- [x] `.env.example`に`ORGANIZATION_ADMIN_DATABASE_URL`等を追加(2026-09-24)。`deploy/dev/compose/postgres-init/004-create-organization-database.sql`も新規追加

## Phase 5(Project Service側の変更を含む) 【完了 2026-09-25】

- [x] `projects`テーブルに`organization_id TEXT NOT NULL`列を追加するマイグレーション(Project Service側リポジトリ、`db/project/migrations/000005`)。既存の唯一の行(固定ID内部Project)は予約済み固定UUID`00000000-0000-0000-0000-000000000001`(プラットフォームOrganization、[ADR-0058の2026-09-25追記](../adr/0058-organization-service-membership-and-mandatory-project-scope.md#2026-09-25-追記-phase-5実装時の確定事項))にバックフィル
- [x] `CreateProjectRequest`に`organization_id`必須フィールドを追加し、`OrganizationPlatformAdminService.CheckMembership`を呼んでから作成するようハンドラを変更(`services/project.Service.CreateProject`、`ErrNotOrganizationMember`は`CodePermissionDenied`にマップ)。`CheckMembership`エラー時はfail-closed(拒否)
- [x] `ListProjects`のSQLを`OrganizationPlatformAdminService.ListOrganizationIDsForPrincipal`で得たID一覧による絞り込みに変更([project-service-design.md](../design/project-service-design.md) 5章の「全件返却」というYAGNI方針を解消)。`ListOrganizationIDsForPrincipal`エラー時もfail-closed(空リストへの縮退はしない)
- [x] 内部用Project([ADR-0057](../adr/0057-internal-project-core-service-enablement.md)の固定ID)をプラットフォームOrganizationへ割り当てる(上記マイグレーションで実施。Organization Service側の実データ作成はPhase 6待ちだが、実害がないことをADR-0058の2026-09-25追記で確認済み)
- [x] `docs/design/project-service-design.md`・`docs/todo/project-service-implementation-todo.md`をこの変更内容で更新する
- [x] このフェーズの完了後、[ADR-0025](../adr/0025-trusted-system-service-role-binding-registry.md)の2026-09-22追記(内部用Projectが全テナントに露出している既知のギャップ)が実質的に解消されることを確認し、同ADRに追記する

。`services/project`・`cmd/project-admin`・`sdk/go/project`・`cli/pkg/project`は実行時GREEN確認済み(Docker不要)。`db/projectrepo`・`e2e`は2026-09-25にDockerの実動作を確認した上で実行時GREEN確認済み(`go test -count=1 ./db/projectrepo/...`・`go test -count=1 ./e2e/...`、いずれも全PASS)。

## Phase 6【全項目完了 2026-09-25】

- [x] Web Console: Organization切り替えUI・Organization作成/メンバー管理画面(2026-09-25)。`OrganizationSwitcher`(サイドバー、`ProjectSwitcher`と同型でその上位に配置)・`OrganizationList`(一覧+作成)・`OrganizationMembers`(追加/削除/一覧、`useCurrentOrganization`でスコープ)を追加、`/organizations`・`/organizations/members`にルーティング。実装中に発覚した実バグとして、`ProjectList`が`CreateProjectRequest.organization_id`(Phase 5で必須化)を一度も送っていなかった(コンパイルは通っていたが実行時にfail-closedで拒否される状態)ため、`useCurrentOrganization`経由で送るよう修正。dev server上での目視確認は未実施(`npm run build`・`vitest run`・`tsc --noEmit`のみ)
- [x] CLI/SDK: `minerva organizations`サブコマンド(2026-09-25)。`sdk/go/organization`(Create/Get/ListOrganizations、AddMember/RemoveMember/ListMembers)を`paas.Client.Organization`に配線、`cli/pkg/organization`(`minerva organizations create/get/list`・`members add/list/remove`)を`rootcmd.NewRootCommand`に配線
- [x] MCP Adapter統合確認(2026-09-25)。想定通り、proto annotationからの自動生成の仕組み(`protomcp.RegisterAll`のreflection、ADR-0035)がそのまま`organization.proto`の既存annotationを拾うことを`services/mcp-adapter/register_organization_test.go`で確認。サービス固有の追加実装は不要だった
- [x] docs-portal向けのリファレンス生成対象への追加(2026-09-25)。`make docs`は完全自動(サービス一覧を持つ設定ファイルが存在しない)のため、追加設定なしで`minerva organizations`・`sdk/go/organization`・MCP toolsが反映されることを確認。ついでにPhase 5で反映漏れだった`minerva project create`の`--organization-id`フラグも追いついた
- [x] プラットフォームOrganizationの自動生成、およびブートストラップOperator(`IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL`)のそのメンバー登録(2026-09-25)。当初の想定(`scripts/dev-bootstrap.sh`からCLI経由で作成・IAMのemail→principal_id lookup RPCが必要)は調査の結果誤りと判明: 実際のブロッカーはOrganization Serviceの自己完結型メンバーシップモデルが生む鶏と卵問題(新規Organizationにはownerが1人もいないため公開`AddMember`では誰も追加できない)であり、`scripts/dev-bootstrap.sh`側の変更は不要だった。採用した設計は[ADR-0058の2026-09-25追記](../adr/0058-organization-service-membership-and-mandatory-project-scope.md#2026-09-25-追記-プラットフォームorganization自体の作成とブートストラップoperatorのメンバー登録)の通り: (1)プラットフォームOrganization(固定UUID`00000000-0000-0000-0000-000000000001`)はマイグレーションでシード(`db/organization/migrations/000003_seed_platform_organization`、内部用Projectと同じパターン)、(2)`OrganizationPlatformAdminService.EnsurePlatformOrganizationMembership`を新設(`MemberRepository.EnsureMember`という、ownerの存在を前提にしないblind idempotent upsertを呼ぶ)、(3)IAM Admin(`hydralogin.CallbackHandler`)の既存の`Operators`/`ProjectAdmins`granterパターンに3つ目の`OrganizationMembers`granterを追加し、ブートストラップOperatorのログイン時に毎回冪等に付与する

2026-09-25 追記(実`make dev`実行で発覚したバグの修正): 上記実装を実際にログインさせたところ、`EnsurePlatformOrganizationMembership`が`rpc error: code = Unauthenticated desc = caller: missing X-Minerva-Principal-Id header`で常に失敗した。原因は`OrganizationPlatformAdminService`(:8094)がTraefikを経由しない直接dial設計(ADR-0049 Decision 3が指す「Traefikを経由しないサービス」、audit-writer/mcp-adapterと同じ分類)であるにもかかわらず、`PlatformServer`の3RPC(`CheckMembership`・`ListOrganizationIDsForPrincipal`・`EnsurePlatformOrganizationMembership`)がForwardAuthヘッダー前提の`caller.FromHeaders`を使っていたこと。Phase 5のe2e/dbテストがGREEN判定だったのは、e2eハーネスが`project.organizationMembership`を`noOpOrganizationMembership`で差し替えており、この認可経路自体を一度も実地で通していなかったため(単体テストも`connect.Request.Header()`にForwardAuthヘッダーを直接セットしていたため同様に気づけなかった)。修正: `services/organization/platform_auth.go`を新設し、`services/audit.NewIngestAuthInterceptor`/`services/notification.NewIngestAuthInterceptor`と同型のConnectインターセプタ(`NewPlatformAuthInterceptor`)でBearerトークンを自前検証、検証済み`Caller`をcontext経由でRPCへ渡す形に変更(`platform_server.go`はcontextから読むだけに変更)。`cmd/organization-admin`に`ORGANIZATION_ADMIN_JWKS_URL`/`_JWT_ISSUER`/`_JWT_AUDIENCE`(必須、`minerva-gateway`固定)を追加。ついでに無関係だが同時に発見した既存の壊れたテスト(`cmd/project-admin`の`TestRunServesThenShutsDownCleanlyWhenTheContextIsCancelled`が`PROJECT_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR`未設定で落ちていた、5e1dfcaから未追従)も修正。`go test ./services/organization/... ./cmd/organization-admin/... ./cmd/project-admin/...`で確認済みGREEN。

## Phase 7(将来・本ドキュメントのスコープ外)

- [ ] `DeleteOrganization`(所属Projectが残っている場合の整合性チェックを含む設計、[ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md) Decision 7)
- [ ] Organization間でのProject再配置(`UpdateProjectOrganization`相当)
- [ ] Billing/Metering連携([ADR-0021](../adr/0021-organization-as-separate-service.md)のYAGNI方針を継続)
- [x] `OrganizationPlatformAdminService.ListMemberPrincipalIDs`(2026-10-21): IAM Adminの`ListUsers(organization_id)`がメンバー判定とID一覧に使う。`services/organization/platform_server.go`。
