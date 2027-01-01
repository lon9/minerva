# MCP Adapter 実装 TODOリスト

[mcp-adapter-design.md](../design/mcp-adapter-design.md)を実装可能な単位に分解したもの。[project-service-implementation-todo.md](./project-service-implementation-todo.md)と同じ粒度感(各フェーズがそれ自体でRED→GREEN→REFACTORを回せる単位)にしてある。転送・認証は[ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md)、ツール自動生成は[ADR-0035](../adr/0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)を参照。

## Phase 0: 基盤セットアップ(protomcpコア + Streamable HTTP + OAuth Resource Server)

- [x] `github.com/modelcontextprotocol/go-sdk` v1.7.0を`go.mod`に追加(2026-07-28仕様対応版)。`Server.AddTool(t *Tool, h ToolHandler)`の正確なシグネチャ(未型付けハンドラ・任意スキーマ注入対応)を確認する([ADR-0035](../adr/0035-mcp-tools-generated-from-proto-via-runtime-reflection.md) Risks) — 2026-09-15確認・使用開始
- [x] Hydra OSSがRFC 7591 Dynamic Client Registrationに対応しているか確認する。非対応ならMCP用のpublic OAuth2クライアントを1つ事前登録するフォールバックを設計する([ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md) Risks) — 2026-09-15、実Hydraコンテナ(v26.2.0)で確認: 既定で無効だった(discoveryに`registration_endpoint`無し、`/oauth2/register`・`/connect/register`とも404。2026-12-15に訂正: 有効にすると登録できる。[ADR-0165](../adr/0165-agents-register-their-own-oauth-clients-through-a-minerva-registration-endpoint.md))。前回記録した「Postgresボリュームがpg_ctlcluster形式非互換で起動しない」は実は`docker-compose.yml`側のバグ(ボリュームを`/var/lib/postgresql/data`に直接マウントしていた、postgres:18-alpineの新レイアウト要件と非互換)と判明——ボリューム削除ではなく`/var/lib/postgresql`への変更で解消(`postgres`/`hydra-postgres`両サービスに影響していた実環境バグ、今回修正)。フォールバックは`IAM_ADMIN_MCP_CLIENT_ID`/`IAM_ADMIN_MCP_REDIRECT_URLS`(`cmd/iam-admin/config.go`・`main.go`、既存`RegisterPublicClient`を再利用)としてTDDで実装
- [x] `proto/paas/mcp/v1/annotations.proto`: `(paas.mcp.v1.tool)` MethodOptions拡張を追加し、`buf generate`で生成する(design doc 2章) — packageは実装時に`paas.mcp.v1`へ補正(ADR-0035 Implementation Note参照)
- [x] `pkg/tokenverify`: `services/iam/authz/forwardauth.Verifier`をこのパッケージへ昇格する。既存テストを移設し、`services/iam/authz/forwardauth`側は`pkg/tokenverify`をimportするよう書き換える([ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md) Decision 2)
- [x] `services/mcp-adapter/protomcp`: `RegisterAll(server, cc, files)` — proto optionを持つRPCをreflectionで走査し、ツール名・JSON Schemaを機械的に導出して登録する(design doc 6.1章)
  - [x] ツール名導出(`name_override`優先、なければ`<service>_<method>`のsnake_case連結)
  - [x] リクエストメッセージからのJSON Schema構築(scalar/enum/message/repeated/map)
  - [x] `dynamicpb` + `grpc.ClientConnInterface.Invoke`による汎用RPC呼び出し
  - [x] `exclude=true`のRPCをスキップする
- [x] `services/mcp-adapter/protomcp/confirm.go`: `ConfirmDestructive`ヘルパー([ADR-0033](../adr/0033-mcp-adapter-reuses-cli-sdk-auth-via-stdio-first.md) Decision 3、design doc 6.2章)。当初`services/mcp-adapter/confirm.go`(親パッケージ)を想定していたが、実装時にimport循環が判明し`protomcp`パッケージ内のexported関数に補正。さらにgo-sdk v1.7.0がMCPプロトコル2026-07-28で同期的な`session.Elicit()`呼び出しを禁止していることが判明し、`CallToolResult.InputRequests`/`InputResponses`によるmulti round-trip方式(SEP-2322)に再設計(ADR-0033 Implementation Note参照)
- [x] `protomcp`の破壊的操作パス: `destructive=true`のRPCで`confirm_field`の値を使い`ConfirmDestructive`を呼ぶ(design doc 6.2章)
- [x] elicitation非対応クライアントへのフォールバック(design doc 6.4章): 破壊的操作ツールをセッションのcapabilityで出し分け — 2026-09-15、`protomcp.RegisterAll`が`Server.AddReceivingMiddleware`で`tools/list`をフックし、セッションの`InitializeParams.Capabilities.Elicitation`が`nil`のクライアントには`destructive=true`ツールを返さないよう実装。`getServer`コールバックのタイミング問題は無関係だった——`AddReceivingMiddleware`はinitializeハンドシェイク完了後(tools/list呼び出し時点)に効くため、静的な`Server.AddTool`登録のままフィルタできる
- [x] `services/mcp-adapter/register.go`: `RegisterAll(server, cc)` — `protomcp.RegisterAll`を呼ぶ。Phase 0時点で手書きドメインパッケージが無いため、シグネチャは設計時想定の`(server, cc, client)`から`(server, cc)`に簡略化(design doc 6.3章、`client`引数はPhase 3以降の手書きパッケージ追加時に復活させる想定)
- [x] `cmd/mcp-adapter/main.go`:
  - [x] `/.well-known/oauth-protected-resource`でRFC 9728 PRMを配信する(`go-sdk/auth.ProtectedResourceMetadataHandler`)
  - [x] Bearerトークンを`pkg/tokenverify.Verifier`で検証し、失敗時は401 + `WWW-Authenticate: Bearer resource_metadata=...`を返す(`go-sdk/auth.RequireBearerToken`をそのまま利用)
  - [x] 検証済みトークンで`paas.WithTokenSource(...)`により`*paas.Client`を構築し、`mcp.NewStreamableHTTPHandler`でサーバーを起動する
- [x] `deploy/helm/traefik/dynamic/mcp-adapter-routers.yml`: TLS終端+リバースプロキシのみ(ForwardAuthチェーンなし)のルーターを追加(`platform-admin-routers.yml`と同系統)
- [x] `go build ./...`・`go vet ./...`・`go test ./pkg/tokenverify/... ./services/mcp-adapter/... ./cmd/mcp-adapter/...`がグリーンであることを確認 — 2026-09-15、リポジトリ全体の`go test ./...`(Docker連携のdb/e2eテスト含む)もFAILゼロを確認済み
- [x] `docs/design/mcp-adapter-design.md` 8章のIntegration層(実Hydraコンテナで実際のAuthorization Code + PKCEトークン取得〜接続)を確認する(Docker/WSL2制約下ではAGENTS.mdの代替フローに従う) — 2026-09-15、docker-compose.yml修正後に実施。実Postgres/Valkey/Hydra + `cmd/iam-admin`(MCP fallbackクライアント登録込み) + `cmd/mcp-adapter`を起動し、Hydra admin APIでlogin/consentを承認する形でAuthorization Code + PKCEを最後まで実行、実際に発行されたBearerトークン(`aud=minerva-gateway`)がmcp-adapterに受理されMCPセッションが確立することを確認

## Phase 1: 既存RPCへのproto option付与(IAM)

Goコードの追加は不要。`proto/paas/iam/v1/*.proto`の各RPCに`(paas.mcp.v1.tool)`を付与するだけで、Phase 0の`protomcp`が自動的にツール化する。

- [x] `IamAdminService.GetCurrentUser`（読み取り専用） — 2026-09-15
- [x] `IamPlatformAdminService.WhoAmI`（読み取り専用。`GetCurrentUser`とは別RPCとして別名で自動公開されることを確認する——design doc 6.1章が修正した命名衝突の回帰確認) — 2026-09-15、`TestRegisterAll_whoAmIDoesNotCollideWithGetCurrentUser`でリグレッション確認
- [x] ServiceAccount系: `ListServiceAccounts`/`CreateServiceAccount`（読み取り・非破壊）、`DeleteServiceAccount`（`destructive: true`） — 2026-09-15
- [x] RoleBinding系: `ListRoleBindings`/`CreateRoleBinding`（読み取り・非破壊）、`DeleteRoleBinding`（`destructive: true`） — 2026-09-15。`exclude=true`化は見送り、他の削除系RPCと同じ機械的なdestructive+confirm_fieldに統一(理由はproto側のコメント参照)
- [x] Group系: `ListGroups`/`CreateGroup`（読み取り・非破壊）、`DeleteGroup`（`destructive: true`）、`AddGroupMember`/`RemoveGroupMember`/`ListGroupMembers` — 2026-09-15(RPC名は単数形の`CreateGroup`/`DeleteGroup`。本チェックリストの旧記載は誤記)
- [x] Role系: `ListRoles`/`CreateCustomRole`/`UpdateCustomRole`（読み取り・非破壊）、`DeleteCustomRole`（`destructive: true`） — 2026-09-15

## Phase 2: 既存RPCへのproto option付与(Project)

同様にGoコード追加は不要。

- [x] `ListProjects`/`GetProject`/`CreateProject`（読み取り・非破壊） — 2026-09-15
- [x] `DeleteProject`（`destructive: true`, `confirm_field: "project_id"`） — 2026-09-15
- [x] Environment系: `ListEnvironments`/`CreateEnvironment`（読み取り・非破壊）、`DeleteEnvironment`（`destructive: true`） — 2026-09-15
- [x] Service系: `ListEnabledServices`/`EnableService`/`DisableService` — 2026-09-15。いずれも非destructive(`DisableService`はenablementレコード削除のみでRoleBinding自体は残るため、他のDelete系と区別)

Phase 1/2完了時点の検証: `go build ./...`・`go vet ./...`・`go test ./services/mcp-adapter/... ./cmd/mcp-adapter/...`がグリーン(services/mcp-adapterはcoverage 100%、protomcpは93.2%)。`go test ./...`もe2eの`TestCLIDeviceLoginToServiceAccountLifecycle`1件を除き全てグリーン——このe2e失敗はPhase 1/2の変更を`git stash`した状態でも再現する既存の環境起因の失敗であり、本セッションの変更とは無関係(AGENTS.mdのDocker/WSL2制約を参照)。追加したRED/GREEN/refactorの一連はservices/mcp-adapter配下の3コミット(test→feat→refactor)を参照。

## Phase 2.5: Tenant向け/Operator向けリスナー分割([ADR-0036](../adr/0036-mcp-adapter-tenant-operator-audience-split.md))

利用者からの要望(「テナントRPCのみ操作できるユーザ向けのMCPサーバ」と「テナントRPCおよびオペレータRPCを呼び出せるオペレータ向けMCPサーバ」を分ける)を受けて追加。Goコードは`services/mcp-adapter`/`cmd/mcp-adapter`に閉じ、Phase 1/2で付与済みのRPCオプションには影響しない。

- [x] `proto/paas/mcp/v1/annotations.proto`: `ToolOptions`に`bool operator_only = 5;`を追加 — 2026-09-15
- [x] `IamPlatformAdminService.WhoAmI`に`operator_only: true`を付与(Operator向けRPCの既定ルール) — 2026-09-15
- [x] `services/mcp-adapter/protomcp`: `Audience`型(`AudienceTenant`/`AudienceOperator`)を追加し、`RegisterAll`に引数として渡す。`AudienceTenant`は`operator_only=true`を除外、`AudienceOperator`は全RPCを登録 — 2026-09-15
- [x] `services/mcp-adapter.RegisterAll`に`audience`引数を追加し`protomcp.RegisterAll`へ透過 — 2026-09-15
- [x] `cmd/mcp-adapter`: 同一プロセス内に2つ目のStreamable HTTPリスナー(Operator向け、`MCP_ADAPTER_OPERATOR_LISTEN_ADDR`既定`:8444`、`MCP_ADAPTER_OPERATOR_SELF_URL`必須)を追加。`cmd/iam-admin`のIamPlatformAdminService第2リスナーと同じ「同一プロセス・別ポート・goroutineで並行起動」パターン — 2026-09-15
- [x] `deploy/helm/traefik/dynamic/mcp-adapter-operator-routers.yml`を`platform-admin-routers.yml`と同型で追加(内部限定`internal` entryPointのみ、ForwardAuthなし)。回帰テスト`deploy/helm/traefik/dynamic/mcp_adapter_operator_routers_test.go`で「公開`web` entryPointに乗らない」「公開ファイルからOperatorリスナーが参照されない」「Tenant/Operatorリスナーのバックエンドポートが異なる」ことを確認 — 2026-09-15
- [x] `.env.example`/README.mdにOperatorリスナーの設定・接続先URLを追記 — 2026-09-15
- [x] `go build ./...`・`go vet ./...`・`go test ./services/mcp-adapter/... ./cmd/mcp-adapter/... ./deploy/helm/traefik/dynamic/...`がグリーンであることを確認 — 2026-09-15

## Phase 2.6: MCPツールDescription欠落の解消

`/claude-api prompt-audit`によるプロンプト監査で発見。`protomcp.go`の`ToolDescriptor.Description`/`mcp.Tool.Description`が、実際の説明文ではなく生の`method.FullName()`(例: `paas.project.v1.ProjectService.DeleteProject`)にフォールバックしており、37個のMCPツール全て(うち破壊的操作6件)が呼び出し元LLMに使い方・注意点を一切伝えられていなかった。

- [x] `proto/paas/mcp/v1/annotations.proto`: `ToolOptions`に`string description = 6;`を追加 — 2026-09-24
- [x] `services/mcp-adapter/protomcp`: `resolveToolEntries`が`opts.GetDescription() == ""`を検出したRPCを登録前にエラーで拒否するバリデーションを追加。`ResolveTools`/`registerTool`の`Description`組み立て元を`method.FullName()`から`opts.GetDescription()`へ変更 — 2026-09-24
- [x] `services/mcp-adapter/protomcp/testdata/testpb/test.proto`: fixture4RPC(`GetWidget`/`CreateWidget`/`DeleteWidget`/`OperatorWidgetOp`)に説明文を追加し`protoc`で再生成 — 2026-09-24
- [x] `proto/paas/{iam,project,organization,audit}/v1/*.proto`: `(paas.mcp.v1.tool)`付き全37RPCに実際の説明文(何をするか・いつ使うか・何を返さないか)を追記し`buf generate` — 2026-09-24
- [x] `go build ./...`・`go vet ./...`・`go test ./services/mcp-adapter/... ./cmd/mcp-adapter/...`がグリーンであることを確認(services/mcp-adapterはcoverage 100%、protomcpは92.6%) — 2026-09-24
- [x] パラメータ単位(リクエストメッセージの各フィールド)の説明文 — 2026-09-28完了。`proto/paas/mcp/v1/annotations.proto`に`google.protobuf.FieldOptions`を拡張する`(paas.mcp.v1.field)`(`message FieldOptions { string description = 1; }`)を追加。`ToolOptions.description`と異なり空文字を許容し`resolveToolEntries`は検証しない(段階的に埋められるようにするための意図的な緩和)。`services/mcp-adapter/protomcp/name.go`に`fieldOptionsFor`、`schema.go`の`messageSchema`ループにDescription設定を追加(repeated/mapフィールドの説明はitemsではなく配列/object自体に付与)。TDD: `schema_test.go`に3ケース追加、うち2件がRED→実装後GREEN確認。(paas.mcp.v1.tool)付き全38 RPC(IamAdminService 17、IamPlatformAdminService.WhoAmI 1[リクエスト無フィールド]、AuditService 4、ProjectService 10、OrganizationService 6)のリクエストメッセージ全84フィールドに説明文を追記し`buf generate`・`make docs`(`web/packages/docs-content/generated/mcp/{tenant,operator}.json`に反映)まで実施。`buf lint`・`buf breaking --against main`・`go build/vet/test ./...`(Docker連携のdb/e2e含め全件)グリーン確認

## Phase 2.7: Platform Admin RPCの残りをOperatorリスナーへ公開

- [x] 未公開だったPlatform Admin RPCのうち32件に`operator_only`の`(paas.mcp.v1.tool)`を付与(IAM 16、Organization 4、Routing 5、Storage 3、Project 2、Pub/Sub 2)。Operatorリスナーのツールは32件から64件、全体のMCP公開は183件から215件 — 2026-10-24。権限付与・シークレット返却・信頼済みサービスのレジストリ変更・乱用対応・IdP登録/更新の17件は`destructive` + `confirm_field`で確認つき
- [x] 信頼済みシステムサービス専用のRPC(12件)も公開。OperatorリスナーはクライアントのBearerトークンをそのまま下流へ渡すため、信頼済みシステムサービスのトークンで接続すれば使える(人間のOperatorの資格情報はサーバー側guardが拒否する)。descriptionにその旨を明記し、`register_platform_admin_remaining_test.go`で固定
- [x] `cmd/mcp-adapter/platform_admin_routing.go`の内部entryPoint一覧にOrganization/Routing/StorageのPlatformAdminServiceを追加
- [x] ツール名が64文字を超える1件(Organization `EnsurePlatformOrganizationMembership`)と、`IDs`/`IAM`が`i_ds`のように分割される3件(Organization 2、IAM `SeedIAMPermissions`)に`name_override`を付与し、全ツール名が64文字以内であることをテストで固定
- [x] `CreateIdentityProvider`/`UpdateIdentityProvider`も`destructive` + `confirm_field=id`で公開 — 2026-10-24。以前は`client_secret`が入力としてLLMのコンテキストを通るため意図的に非公開にしていた(`docs/todo/iam-implementation-todo.md`の2026-10-20の項)が、クライアント側のツール権限設定に任せる方針に改め、descriptionでシークレットが会話ログに載ることを明記。`minerva-operator identity-providers ... --client-secret-file`ならLLMを通さずに済む。ADR-0120本文はMCPからの登録・更新を許可する書き方で、変更不要
- 非公開のまま: streaming 2件(`ExportUsage`、Notification `WatchNotifications`はMCPがserver streamを扱えない)

## Phase 3: 運用・配布

- [x] `minerva-mcp-adapter`バイナリのビルド・配布方法 — 2026-10-03決定: 配布しない。MCP AdapterはStreamable HTTPのサーバーとして動かす前提(ADR-0034)で、デプロイの対象はコンテナイメージとHelmのみ。バイナリ配布はstdio転送(下の項目)と一緒に、需要が出てから設計する
- [x] MCPホスト設定例(Claude Code/Claude Desktop向け、Streamable HTTPエンドポイント指定)をREADMEまたは`docs/`に追記 — 2026-09-15、GitHub Copilot(VS Code `.vscode/mcp.json`)向け設定例を追加。あわせて`Procfile`/`.air/mcp-adapter.toml`を追加し`goreman start`(`make dev`)でmcp-adapterもair配下のホットリロード対象として起動するよう配線(それまでREADMEの「`goreman start`後に`http://localhost:8443`へ」という記述が実際には満たされていなかったギャップ)
- [x] ツール呼び出し監査ログとAudit Serviceとの連携方式 — 決定済み(2026-09-21、[design doc](../design/mcp-adapter-design.md)の未決事項の項、[audit-log-design.md](../design/audit-log-design.md) 7章)で、`client_id`のmetadata記録まで実装済み(2026-10-03確認)。MCP Adapter自身はイベントを送らず、バックエンドがユーザー本人の操作として記録する。`client_id`から「MCP用」への分類は意図的に行わない
- [ ] stdio転送を追加する場合の実装(ADR-0033は0034で転送方式がStreamable HTTPに置き換わり、stdioは未実装。design doc 4章、需要が出てから着手。`protomcp`・`confirm.go`はtransport非依存のためそのまま再利用できる想定)

## Phase 4: ステートレス化（Issue #227）

- [x] `Stateless: true`にし、`*mcp.Server`とControl Planeへの接続をlistenerごとの起動時の生成にする（[ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md)の2026-12-31の更新） — 2026-12-31
- [x] 2つのhandlerにまたがるテスト（新旧プロトコル、トークンの混ざり、read scope）。`cmd/mcp-adapter/stateless_test.go`
- [x] チャートを2レプリカにする（Kindのdevスタックは1のまま）
- [x] ツール登録の時間を計測: 1 listenerあたり約11 ms・18 MB（Tenant）、約13 ms・23 MB（Operator）を起動時に1回（Ryzen 7 7800X3D）。リクエストは`ping`が約0.1 ms、`tools/list`が約6 ms・210 KB
- [x] Kindで2レプリカにして、Traefik越しに実クライアントから確認する — 2026-12-31。Tenant listenerにClaude Code（ServiceAccountの`client_credentials`トークン、`Host: mcp.minerva.example`を指定）で接続してツールを実行し、セッションの途中でそのPodを削除しても次の呼び出し（代わりのPodがReadyになった後）が通ることを確認した。削除中の呼び出しは試していない。並列の`tools/list` 10件は両方のPodの送信バイト数を増やした。Operator listenerは401と、Operatorでないトークンへの403のみ確認（Operatorの資格情報での実行は未確認）
- [ ] Kindのdevスタックで、人のサインイン（OAuth）ができるようにする。観測: (1) Tenantは`selfURL`が`http://localhost:8000/`だがrouterは`Host(mcp.minerva.example)`で、Hostなしの`/.well-known/oauth-protected-resource`はWeb Consoleが返る。(2) 広告する`authorization_servers`がクラスタ内の名前`https://hydra-public.hydra.svc.cluster.local:4444/`（Operator listenerで確認）。このためTenant・Operatorとも、ホストからのサインインは失敗すると推測する（サインインは試していない）

---

## レビュー由来の項目（2026-11-17 追加）

Product Experience ReviewとWeb Consoleのデザインレビューから、本書の範囲に当たる項目。正本は [`docs/todo/review-followup-implementation-todo.md`](review-followup-implementation-todo.md) で、状態はそちらで管理する。ここは索引で、本書の既存の項目は変更していない。

- **DES-11** MCPクライアントに渡す権限の範囲を決める（決定と実装は[ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md)の更新。実装は2026-12-13）
- **IMP-33** MCPツールの `readOnlyHint` を正す
- **IMP-34** MCPツールの失敗を結果で返し、必須の引数と確認文を整える
