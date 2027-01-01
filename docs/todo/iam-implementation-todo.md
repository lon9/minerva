# IAM Service 実装 TODOリスト

[iam-service-design.md](../design/iam-service-design.md) を実装可能な単位に分解したもの。各フェーズはそれ自体でRED→GREEN→REFACTORのTDDサイクルを回せる粒度にしてある。上から順に依存関係があるため、基本的にはこの順で進める。

## Phase 0: 基盤セットアップ（コード生成が通る状態を作る）

- [x] `go.mod` 初期化(module `github.com/lon9/minerva`、proto の `go_package` と一致させる)
- [x] `buf.yaml` / `buf.gen.yaml` を追加し、`proto/paas/iam/v1/*.proto` からGoのサーバー/クライアントスタブを生成できるようにする
- [x] ディレクトリ構成を作成: `pkg/rbac`(コアロジック), `pkg/authz`(クライアントラッパー), `services/iam/admin`, `services/iam/authz`, `services/iam/nodeagent`, `db/migrations`
- [x] 生成したスタブがコンパイルできることを確認(テストはまだ書けないため、Phase 0はTDD対象外のセットアップ作業)

## Phase 1: RBAC権限解決コアロジック(外部依存なし・純粋関数)

設計3〜6章の中核ロジック。DB/Redis/gRPCに依存しないため最もテストしやすく、以降全フェーズの土台になる。

- [x] `permission_key` 文字列 → `bit_index` → ビットマスクの変換(`pkg/rbac`)
- [x] ビットマスク同士のOR演算による実効パーミッション合成(Role複数付与時)
- [x] Group入れ子のメンバーシップ再帰解決(User/ServiceAccount/Groupを辿る)
- [x] Group循環参照の検出(`group_members`追加前のバリデーションとして使う純粋関数)
- [x] RoleBinding一覧 + Group階層から実効パーミッションのビットマスクを計算する関数
- [x] 上記を`permission_key`ベースのbool判定に変換する関数(外部にビットマスクを漏らさない9章の方針の単体テスト)

## Phase 2: Postgresスキーマ + マイグレーション

- [x] 5章のテーブル定義(`users`, `user_external_identities`, `service_accounts`, `groups`, `group_members`, `roles`, `role_bindings`, `permissions`)をマイグレーションファイル化
- [x] `identity_providers`テーブル(3章)
- [x] 制約のテスト: `roles.project_id`とcustomロールの整合性、`role_bindings`のUNIQUE制約、`permissions`の`bit_index`/`permission_key`のUNIQUE制約
- [x] Repository層(`roles`/`role_bindings`/`groups`/`group_members`/`permissions`のCRUD、`WITH RECURSIVE`によるGroup階層取得クエリ)の統合テスト

## Phase 3: パーミッションカタログ管理(IAM Admin)

- [x] `RegisterPermission`(冪等・`bit_index`自動採番、再利用しない)
- [x] `RegisterPredefinedRole`(`permission_keys`→内部`bit_index`変換)
- [x] 基本ロール(Owner/Editor/Viewer)の初期データ投入ロジック

## Phase 4: IamAuthzService(認可チェック本体)

- [x] `CheckPermission` / `CheckPermissions`(L3 Postgresのみでまず実装。読み取り専用DBロール接続はPhase 8のGRANT設定で対応)
- [x] `ListEffectivePermissions`
- [x] L2 Redisキャッシュの読み書き(`iam:effective_perms:{project_id}:{principal_type}:{principal_id}`)
- [x] RoleBinding/group_members変更時のRedisキャッシュ即時無効化(IAM Admin側のフック)
- [x] フェイルセーフ: IAM Authz自体が到達不能な場合のfail-closed動作のテスト
- [x] ForwardAuth用HTTP検証エンドポイント(JWKS取得・署名/`iss`/`aud`/`exp`検証、`alg`許可リストで`alg: none`等を拒否)。認可(CheckPermission)とは別関心事のAuthN機能だが、同一プロセス(IAM Authz)にHTTPエンドポイントとして同居させる(3章)
- [x] 検証成功時に`principal_type`/`principal_id`をレスポンスヘッダへ載せる処理、および失敗時401を返す処理

## Phase 5: IamAdminService CRUD

- [x] User(`GetCurrentUser`/`ListUsers`。`GetUser`は2026-10-21に削除、`ListUsers`はOrganizationスコープ化、Operator向けは`IamPlatformAdminService.ListAllUsers`)
- [x] ServiceAccount(Create/Get/List/Delete/RotateKey) ※Hydra連携はPhase 6まで一旦モック
- [x] Group(Create/Get/List/Delete/AddMember/RemoveMember/ListMembers、循環検出をPhase1のロジックで再利用)
- [x] CustomRole(Create/Update/Delete/Get/List、project_idスコープの強制)
- [x] RoleBinding(Create/Delete/List)
- [x] trusted system service の ServiceAccount およびサービスグループ(ADR-0098、内部Projectのグループ)に対する RoleBinding は削除不可(DeleteRoleBinding が FailedPrecondition で拒否、ListRoleBindings が `system_managed` を返し、Web Console は削除ボタンを無効化)

## Phase 6: 認証(Hydra + Google OAuth)

- [x] Hydra login provider: `GET /iam/login`(login_challenge検証、Google認可URLへリダイレクト)
- [x] Hydra login provider: `GET /iam/login/callback`(IDトークン検証、`user_external_identities`検索、JITプロビジョニング、accept login request)
- [x] Hydra consent provider: `GET /iam/consent`(ファーストパーティのため無条件accept)
- [x] ServiceAccount作成時のHydra Admin API連携(Client Credentials用クライアント作成、`client_secret`は作成時一度だけ返却)
- [x] ServiceAccountのキー再生成・削除時のHydra側クライアント同期
- [x] Hydraのaccess token戦略を`jwt`に設定し、token hookで`principal_type`/`principal_id`(内部UUID)をclaimに注入
- [x] access token TTLを短く設定(目安5〜15分。即時失効ができないトレードオフの露出窓を抑えるため、3章)

## Phase 7: IAM Authz Node Agent(L1キャッシュ・DaemonSet)

- [x] UDS経由でgRPCを公開する`IamAuthzService`実装(IAM Authzと同一インターフェース)
- [x] L1インメモリキャッシュ(TTL 5秒 / LRU上限10万エントリ)
- [x] L1ミス時のIAM Authzへのフォワード(`CheckPermissions`のバッチ部分ヒット処理含む)
- [x] `pkg/authz`: UDS接続失敗時のIAM Authzへの直接gRPCフォールバック

## Phase 8: 運用・デプロイ・E2E

- [x] Helm/Kustomize: Node Agent DaemonSet、hostPathマウント、ソケットのGID/パーミッション設定
- [x] K8s NetworkPolicy: Hydra Admin APIへのアクセスをIAM AdminのPodラベルに制限
- [x] IAM Authz用の読み取り専用Postgresロール・GRANT設定
- [x] TraefikのForwardAuthミドルウェアをIAM AuthzのJWT検証エンドポイントへ向けて設定。クライアントが直接送った`X-Minerva-Principal-*`等のヘッダをTraefikが必ず上書き・除去してからForwardAuthの結果を載せるよう設定し、ヘッダ偽装によるなりすましを防ぐ(3章)
- [x] ForwardAuth(IAM Authz)到達不能時にTraefikが全リクエストを拒否する(fail-closed)ことの確認テスト
- [x] E2Eテスト: ユーザーがGoogleログイン→トークン取得→ProjectでのAction実行がCheckPermission経由で許可/拒否される一連の流れ

## Phase 9: Web Console向けのAPI公開層

[web-console-design.md](../design/web-console-design.md) / [ADR-0014](../adr/0014-connect-rpc-for-browser-api-access.md) の決定により、IAM Adminの公開層はConnectハンドラとして実装する。Web Console本体（`/web/console`）の実装タスクは[web-console-implementation-todo.md](./web-console-implementation-todo.md)で別途管理する。

- [x] `buf.gen.yaml` に `protoc-gen-connect-go` を追加し、生成物がコンパイルできることを確認
- [x] `services/iam/admin` の各Service（既に素のGo型として実装済み）をConnectハンドラに束ねてHTTPで公開する層の実装。ForwardAuthが載せる `X-Minerva-Principal-*` ヘッダから呼び出し元Principalを解決する
- [x] Web ConsoleをHydraのpublic OAuth2クライアント（PKCE必須、`client_secret`なし、`redirect_uri` / post-logout redirect URI登録）として登録する手順・設定 — `hydralogin.HydraClient.RegisterPublicClient`(Hydra Admin APIの`PUT /admin/clients/{id}`、upsert-by-idの"Set OAuth2 Client"エンドポイント)として実装。`token_endpoint_auth_method: none`・`grant_types: [authorization_code, refresh_token]`・`scope: openid offline_access`で登録し、`cmd/iam-admin`起動時に`IAM_ADMIN_WEB_CONSOLE_CLIENT_ID`等の環境変数(未設定なら無効化、`IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL`と同じ流儀)経由で毎回冪等に呼び出す設計のため、別途の手動登録手順やseed jobは不要
- [x] Traefikルーティング: 同一オリジンで `/` を静的配信コンテナへ、Connectのプロシージャパスを各サービスへ振り分ける（[web-console-design.md](../design/web-console-design.md) 4.1章）。静的配信側はSPAのディープリンク用に未知パスを `index.html` へフォールバックさせる — `deploy/helm/traefik/dynamic/routers.yml`として実装。IamAdminServiceの実際のプロシージャパスprefix（`/paas.iam.v1.IamAdminService/`、`paas.iam.v1.`パッケージ全体ではない。9章の「IamAuthzServiceをブラウザに公開しない」方針を、同一オリジンに将来何か追加された場合でも壊れないようスコープを絞る形で担保）にマッチするAPIルーターと、`/`にマッチする静的配信の catch-all ルーターを明示的な`priority`で優先順位付け。静的配信バックエンドのURLはWeb Console本体が未実装のためプレースホルダ。実Traefikコンテナに対する結線テスト（`traefik/whoami`をダミーバックエンドに使用、`failclosed_test.go`と同じ手法）で実際のルーティング優先順位とForwardAuthの適用範囲を確認済み
- [x] （9章の出し分けを行う場合）UI用の権限取得RPCを `iam_admin.proto` に追加。**principalは引数に取らず、ForwardAuthヘッダ由来の呼び出し元に固定する**シグネチャにすること（`IamAuthzService` をブラウザに公開すると他principalの権限を照会できてしまうため。[web-console-design.md](../design/web-console-design.md) 9章） — **決定(2026-09-05)**: RPC追加は行わない(YAGNI側)。UI側での権限に応じた出し分けは実装せず、権限がない操作はサーバ側の`CheckPermission`が返す`permission_denied`エラーをそのままUIに表示するだけとする。理由: 出し分けRPCはUX向上に留まりコア機能ではなく、Web Console本体がまだ存在しない段階で先行実装する必要性が薄いため。実装タスクは[web-console-implementation-todo.md](./web-console-implementation-todo.md) Phase 4に記載(サーバ側エラーをUIで表示する共通ハンドラの実装のみが残る)
- [x] `buf.gen.yaml` にTypeScript向けplugin（`@bufbuild/protoc-gen-es` / `@connectrpc/protoc-gen-connect-es`）を追加し、`/web/console/src/gen` へ出力する — `buf`導入後の2026-09-05に実装。ルート`package.json`（v1.x系で固定: `@bufbuild/protoc-gen-es@1.10.1` / `@connectrpc/protoc-gen-connect-es@1.7.0`。v2系の`protoc-gen-es`には対応する`protoc-gen-connect-es`が未リリースのため）+ `buf.gen.yaml`への2plugin追加で実装

## Phase 10: Platform Operator権限とアクセス申請/承認フロー

[ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md) / [iam-service-design.md](../design/iam-service-design.md) 10章の決定に基づく。Tenant向けRBAC（Phase1〜9）には依存しない独立した実装単位。

(タスク1〜3。Docker復旧後の2026-09-05に`go test ./db/... -run TestPlatformOperator`/`go test ./db/repo/... -run TestPlatformOperatorRepository`で実ランタイムGREEN確認済み)、(タスク4。同じく実ランタイムGREEN確認済み)、(タスク5。`buf`導入後の2026-09-05に実装、実ランタイムGREEN確認済み)。

- [x] `platform_operators`テーブル(`user_id` + role enum)のマイグレーション
- [x] `IsPlatformOperator`判定ロジック(`CheckPermission`を経由しない専用の単純な関数) — `PlatformOperatorRepository.IsOperator`として実装
- [x] 初期Operatorのブートストラップ処理(環境変数 or 初期seedジョブ。通常のAPI経由のRBAC管理では解決できないchicken-and-egg問題のため特別扱いする) — `IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL`環境変数 + Hydraログインコールバック時の自動登録として実装
- [x] `project_access_requests`テーブル(申請者principal・対象project_id・希望ロール・ステータス・承認者等)のマイグレーション — `ProjectAccessRequestRepository`(Create/GetByID/Approve/Reject/ListByProject)も併せて実装
- [x] アクセス申請系RPCの追加(`IamAdminService`拡張): 申請作成・一覧・承認・却下。承認時に既存の`CreateRoleBinding`相当の処理を内部的に呼び出す — `AccessRequestService`(申請作成・一覧・承認・却下)+ `CreateAccessRequest`/`ListAccessRequests`/`ApproveAccessRequest`/`RejectAccessRequest`として実装。requester/deciderはForwardAuthヘッダ由来に固定

## Phase 11: Web Console 2アプリ分割

[ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md) / [web-console-design.md](../design/web-console-design.md) の決定に基づく。

- [x] `web/packages/`配下に共有パッケージ(デザインシステム、i18n基盤、Connect-RPC生成クライアント、認証/セッション処理)を切り出す — Phase 9-10インフラ完成、TypeScriptコード生成+@minerva/{ui,auth,i18n,api-client}で実装済み
- [x] `web/packages/ui`にShadcn/uiコンポーネントを導入(Radix UI + Tailwind CSSの上に構築、[ADR-0016](../adr/0016-oss-public-cloud-positioning-web-console.md)の決定を実装) — Button/Input/Badge/Dialog/Table実装済み、copy-inモデル
- [x] Operator Console(新規アプリ)のスキャフォールド。AppShellはインスタンス全体に紐づくナビゲーション(IdP設定・クォータ/課金ポリシー・ノード/クラスタ容量、対応するバックエンド実装後に画面追加) — `web/operator-console`作成、認証ルート + アクセス申請フォーム用意
- [x] Operator Console: Tenant Projectへのアクセス申請を提出する画面 — SubmitAccessRequestForm実装、6テスト全PASS。既知ギャップ: Project pickerなし(Projectサービス未実装)、Hydra client登録未実装
- [x] Tenant Console: 自分のProjectへのアクセス申請を確認・承認/却下する画面 — AccessRequestList実装 + `/iam/access-requests`ルート + AppShellナビゲーション追加、6テスト全PASS

## JWT audience未要求ギャップ（2026-09-07発見、2026-09-07解消）

Web Console Phase 6のE2E作業（[web-console-implementation-todo.md](./web-console-implementation-todo.md) Phase 6）で、`forwardauth.Verifier`の`Config.Audience: ""`（audience未設定）が正しく「チェック無効化」として動作しないバグを発見・修正した（golang-jwt/jwt/v5 v5.3+の`WithAudience`可変長引数化に起因）。

この修正自体はバグ修正として完了していたが、修正の過程で**より大きな設計ギャップ**が判明していた: `cmd/iam-authz`が必須とする`IAM_AUTHZ_JWT_AUDIENCE`(`cmd/iam-authz/config.go`)に実値を設定した瞬間、Web Console・CLIどちらのUser発行トークンも`aud`クレームが空になり、ForwardAuthが全ログインを拒否する状態だった。

**対応済み**(TDD、RED→GREEN、コミット履歴参照):
1. "gateway audience"の値は`minerva-gateway`固定値に決定（環境ごとに変えない — `hydralogin.GatewayAudience`）
2. `login.ts`の認可リクエストに`audience=minerva-gateway`を追加(`web/packages/auth/src/login.ts`)
3. `RegisterPublicClient`/`RegisterDeviceBridgeClient`がHydra側クライアントの許可audienceリストに`minerva-gateway`を設定(`services/iam/admin/hydralogin/hydra_client.go`)
4. CLIのdevice bridge(`devicegrant`の`VerifyHandler.Audience`。ADR-0166で削除済み)も同様に対応、`cmd/iam-admin/main.go`で`hydralogin.GatewayAudience`を配線
5. 値は環境変数ではなく`hydralogin.GatewayAudience`という単一のGo定数（TS側は`login.ts`内の`GATEWAY_AUDIENCE`定数、値は手動で同期）とし、複数の`cmd/`に環境変数を分散させる運用上のドリフトリスクを回避

なお`ConsentHandler`(`services/iam/admin/hydralogin/consent_handler.go`)は元々「要求されたaudienceをそのまま許可」する実装だったため変更不要だった。

**本番デプロイ時の必須確認事項**: Phase 8相当の本番デプロイ設定で`IAM_AUTHZ_JWT_AUDIENCE`に実値を投入する際は、`hydralogin.GatewayAudience`と同じ値(`minerva-gateway`)を設定すること。値が食い違うと同じ「全ログイン機能停止」が再発する。

## Node Agentプロセスエントリポイントの不在（2026-09-07解消）

Phase 7/8では`services/iam/nodeagent.Server`(L1キャッシュ・フォワーディングロジック)と`pkg/authz.Dial`(UDS優先・フォールバック)のGoレベル実装・検証のみを対象とし、`cmd/iam-nodeagent`のプロセスエントリポイントは意図的にスコープ外とされていた。そのため本番のDaemonSet相当をローカル開発環境で動かす手段が存在せず、`pkg/authz.Dial`は常にフォールバック経路（IAM Authzへの直接gRPC）しか使えない状態だった。

**対応済み**(TDD、RED→GREEN、コミット履歴参照):
1. `cmd/iam-nodeagent`を新設: `config.go`(`IAM_NODEAGENT_BACKEND_ADDR`必須、`IAM_NODEAGENT_SOCKET_PATH`/`_CACHE_SIZE`/`_CACHE_TTL`はdesign doc 6.5のデフォルト値=TTL5秒/LRU10万エントリを踏襲した上で上書き可能)、`listener.go`(`newSocketListener`: 不正終了時の残留ソケットファイルを削除してから`net.Listen("unix", ...)`、design doc 6.4のモード`0660`を`os.Chmod`で設定)、`main.go`(`buildServer`が実バックエンドへのgRPC dial + UDSリスナー + `nodeagent.Server`を配線)
2. ローカル開発のデフォルトソケットパスは本番の`/var/run/minerva/authz.sock`(`deploy/helm/iam-nodeagent`の`socketDir`)ではなく`/tmp/minerva-iam-authz.sock`とした。非特権プロセスから前者への書き込みは通常できないため（本番と全く同じパスにしたい場合は`IAM_NODEAGENT_SOCKET_PATH`で上書き可能)
3. `Procfile`に`iam-nodeagent: go run ./cmd/iam-nodeagent`を追加、`.env.example`に`IAM_NODEAGENT_BACKEND_ADDR=localhost:9090`を追加し、`goreman start`だけでNode Agentも起動するようにした

**既知のギャップ**: リポジトリ内に`pkg/authz.Dial`を実際に呼び出すcontrol-planeサービスがまだ存在しない(grep調査済み、テスト以外の呼び出し元なし)。そのため今回の変更はNode Agentプロセス自体をローカルで起動可能にしただけであり、実際にリクエストがNode Agent経由で流れるのは、将来何らかのサービスが`pkg/authz`を採用してからになる。

## IAM Admin自身のRPCに認可チェック(CheckPermission)が一つも存在しない（2026-09-07発見、2026-09-07解消）

設計上の前提として`web-console-implementation-todo.md`のPhase 4決定事項・実装コメントは「UI側は権限に応じた表示制御を行わず、サーバ側の`CheckPermission`が唯一の認可判断である」ことを明記している（`web/console`の5画面の`handleActionError`に"CheckPermission on the server is the sole authorization check (web-console-design.md 9章)"というコメントあり）。

しかし実際に`services/iam/admin/connect_role_binding.go`・`connect_group.go`・`connect_role.go`・`connect_service_account.go`を確認したところ、`CreateRoleBinding`/`DeleteRoleBinding`/`CreateGroup`/`DeleteGroup`/`CreateCustomRole`/`UpdateCustomRole`/`DeleteCustomRole`/`CreateServiceAccount`/`DeleteServiceAccount`/`RotateServiceAccountKey`等、IAM自身のリソースを操作する全RPCは、呼び出し元principalの解決(`callerPrincipal`)すら行っておらず、`CheckPermission`も一切呼んでいなかった。結果として、ログイン済みの任意のユーザーが任意のProjectに対して`CreateRoleBinding`を呼び、自分自身に任意のロール(Owner含む)を付与できる状態になっていた。

**対応済み**(TDD、RED→GREEN、コミット履歴参照):
1. `services/iam/admin/permissions.go`に`iam.rolebinding.create`/`_.delete`、`iam.group.create`/`_.delete`/`_.member.add`/`_.member.remove`、`iam.role.create`/`_.update`/`_.delete`、`iam.serviceaccount.create`/`_.delete`/`_.rotatekey`の12個の`permission_key`定数を追加(`AllPermissionKeys`)
2. `connect_role_binding.go`/`connect_group.go`/`connect_role.go`/`connect_service_account.go`の該当RPCに`Server.requirePermission`(新設のヘルパー、`connect_server.go`)を追加: `callerPrincipal`をForwardAuthヘッダから解決し、対象`project_id`に対して`CheckPermission`を呼び、拒否または失敗(fail-closed、design doc 6.6準拠)なら`connect.CodePermissionDenied`を返す。`DeleteRoleBinding`/`DeleteGroup`/`AddGroupMember`/`RemoveGroupMember`/`UpdateCustomRole`/`DeleteCustomRole`/`DeleteServiceAccount`/`RotateServiceAccountKey`はリクエストに`project_id`を持たないため、対象リソースの既存Getで`project_id`を解決してから認可する(このため新規`RoleBindingRepository.GetByID`(db/repo)と`RoleBindingService.Get`/`roleBindingService.Get`を追加)
3. IAM Admin自身の`CheckPermission`呼び出しは`pkg/authz.Dial`(Node Agent UDS優先、IAM Authz直接gRPCへのフォールバック)経由とした(ユーザー確認済み — `authz.Service`直接importは不採用)。`cmd/iam-admin/main.go`に配線、`cmd/iam-admin/config.go`に`IAM_NODEAGENT_SOCKET_PATH`(他の`pkg/authz.Dial`呼び出し元と共有)/`IAM_ADMIN_AUTHZ_FALLBACK_ADDR`を追加
4. 既存の`GetCurrentUser`/`AccessRequest`系(自分自身の情報のみを扱う設計)は対象外のまま変更なし

**追加対応(ユーザー確認済み・スコープに含める)**: 上記のガードは、`iam.*` permission_keyが一件も登録されておらず、Owner/Editor基本ロールにも何も付与されていない既存環境では、fail-closed設計により「正当なOwnerも含め誰もIAM Admin書き込み系RPCを呼べなくなる」状態を引き起こす(このリポジトリではこれまでどのサービスも`RegisterPermission`/`RegisterBasicRole`を一度も呼んでいなかったため)。これを避けるため`admin.SeedIAMPermissions`を新設し、`AllPermissionKeys`を登録した上でOwner基本ロールに付与する。design doc 9の方針(「サービス起動時の自動登録は採用しない」)通り毎起動時には実行せず、`cmd/iam-admin --seed-iam-permissions`という一回限りのデプロイパイプライン相当のフラグとして実装した(`README.md`にローカル開発手順を追記)。

**未検証**: `web/e2e/tests/console-flow.spec.ts`のPlaywrightブラウザ実行(このセッションではブラウザ/Docker実行環境が使えず未実施)。ハーネス側(`e2e/web_console_test.go`)はログイン済みoperatorに実際のRoleBindingを事前投入するよう更新し、`go build`/`go vet`は通っているが、実際のブラウザ経由フローでの動作確認はできていない。

**意図的にスコープ外としたもの**（実装漏れではなく方針として除外、詳細は`services/iam/admin/permissions.go`のコメント参照）:
- ~~読み取り系RPC(`ListRoles`/`GetGroup`等)の認可は今回のガードに含めない~~ → 2026-09-07に別途解消(下記「IAM Adminの読み取り系RPC・AccessRequest決定系RPCに認可チェックが無い」参照)
- `RegisterPermission`/`RegisterPredefinedRole`(パーミッションカタログ自体の変更)は対象外 — グローバル・プロジェクト非スコープの操作であり、Tenant向けRBACよりもPlatform Operator権限([ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md))に近い可能性があるため、別途の設計判断が必要 → 2026-09-09に設計決定、[ADR-0022](../adr/0022-iam-platform-admin-network-boundary.md)参照(未実装)
- `iam.rolebinding.create`権限を持つ principal は、bit_index/permission_keyモデル上、その権限だけでは「自分より強い権限のロール(Ownerを含む)を他者やObjectに付与すること」自体は防げない(design doc 9のモデルの既存の性質であり、今回の4項目の対応方針には含まれていなかったため未対応)。今後の別課題として記録する

## IAM Adminの読み取り系RPC・AccessRequest決定系RPCに認可チェックが無い（2026-09-07発見、2026-09-07解消）

上記ガード導入時に意図的にスコープ外とした読み取り系RPC(`GetGroup`/`ListGroups`/`ListGroupMembers`/`GetRole`/`ListRoles`/`ListRoleBindings`/`GetServiceAccount`/`ListServiceAccounts`)は、実際には認可チェックが一切無いまま残っていた。加えてレビューの過程で、`ListAccessRequests`/`ApproveAccessRequest`/`RejectAccessRequest`(design doc 10.5)にも認可チェックが存在しないことが判明した。特に`ApproveAccessRequest`は内部で`CreateRoleBinding`相当の処理(`AccessRequestService.Approve`が`RoleBindingService.Create`を直接呼ぶ)を実行するため、上記ガードが塞いだはずの「任意のユーザーが任意のProjectに任意のロールを付与できる」経路を、アクセス申請キューを経由することで完全に迂回できる状態だった。

**対応済み**(TDD、RED→GREEN、コミット履歴参照):
1. `services/iam/admin/permissions.go`に読み取り用の`permission_key`を4個追加(`iam.group.read`/`iam.role.read`/`iam.rolebinding.read`/`iam.serviceaccount.read`、`AllPermissionKeys`に追加)
2. `GetGroup`/`ListGroups`/`ListGroupMembers`/`GetServiceAccount`/`ListServiceAccounts`/`ListRoleBindings`に対応する`_Read`権限のガードを追加。`GetGroup`/`ListGroupMembers`は対象リソースの既存Getで`project_id`を解決してから認可し(確認済み: **プロジェクト所属確認は`CheckPermission`自体が担う** — `resolveEffective`が`project_id`でスコープされた`role_bindings`のみからeffective permissionを再構築するため、そのProjectに一切RoleBindingを持たないprincipalは常にeffective permissionが空になり、`Allows`が`false`を返す。「所属しているか」を別建てでチェックする専用ロジックは無いが、CheckPermissionの計算モデル自体がそれを内包している)
3. `GetRole`/`ListRoles`は例外的に条件付き: basic/predefinedロール(`ProjectID`が`nil`、Ownerなどのグローバル定義)および`project_id`未指定の`ListRoles`呼び出しは認可チェックをスキップする — これらはTenant Projectのデータを一切含まないグローバルなカタログ情報のため(`db/repo/role_repository.go`の`List`docコメント参照)
4. `ListAccessRequests`/`ApproveAccessRequest`/`RejectAccessRequest`に`PermissionRoleBindingCreate`(新規権限は追加せず既存キーを再利用)のガードを追加 — design doc 10.5の「対象Projectで既にRoleBinding管理権限を持つ人（通常はOwner）が申請を確認し、承認する」という記述に基づく。`AccessRequestService`に`Get`メソッドを新設し、`accessRequestService`インターフェース(`connect_server.go`)にも追加して、Approve/Reject/List共通で対象requestの`project_id`を解決してから認可する。`CreateAccessRequest`はdesign doc通り誰でも申請できる設計のため対象外のまま
5. `e2e/web_console_test.go`の`seedWebConsoleE2EOperatorGrant`に`PermissionServiceAccountRead`/`PermissionRoleBindingRead`を追加 — Web Consoleのservice-accounts.tsx/role-bindings.tsxは作成成功後にReact Queryでリストを再取得するため、読み取り権限が無いとPlaywrightフローの表示確認が壊れる

**意図的にスコープ外としたまま**:
- `ListPermissions`/`RegisterPermission`/`RegisterPredefinedRole`(パーミッションカタログ自体)は対象外のまま — 上記と同じ理由([ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md)参照)。`RegisterPermission`/`RegisterPredefinedRole`(及びブートストラップ4操作)の扱いは2026-09-09に[ADR-0022](../adr/0022-iam-platform-admin-network-boundary.md)で決定済み(未実装)。`ListPermissions`は引き続き公開サーフェスに残す方針
- `GetCurrentUser`/`ListUsers`(User情報)は対象外のまま — Userはプロジェクトスコープのリソースではなく、認可モデルの適用対象として別途の設計判断が必要。この判断は2026-10-21にOrganizationスコープとして下した(`ListUsers`は`organization_id`必須でメンバーのみ返す、`GetUser`は削除、全件検索はOperator専用の`ListAllUsers`、[ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md)追記)

## Platform Admin API（カタログ登録・ブートストラップ操作の分離、2026-09-09設計決定）

[ADR-0022](../adr/0022-iam-platform-admin-network-boundary.md)により、`RegisterPermission`/`RegisterPredefinedRole`と、現状`cmd/iam-admin`のCLIフラグとしてのみ存在する4つのブートストラップ操作(`SeedIAMPermissions`/`BootstrapProjectServiceAccount`/`RotateProjectServiceAccountSecret`/`RehomeProjectServiceAccount`)を、`CheckPermission`を介さない別proto・別ポートの`IamPlatformAdminService`に分離する方針が決定し、2026-09-09に実装した。

- [x] `proto/paas/iam/v1/iam_platform_admin.proto`新設(`IamPlatformAdminService`)。`SeedIAMPermissions`/`BootstrapProjectServiceAccount`のリクエストは呼び出し元がパラメータを指定できない空リクエストにした(ADR-0022 Decision 4項、冪等性/権限セットの不変条件を壊さないため)。`RegisterPermission`/`RegisterPredefinedRole`は`IamAdminService`から移動済み(`ListPermissions`は読み取り専用のため残置)
- [x] `cmd/iam-admin`に第2の`http.Server`(`IAM_ADMIN_PLATFORM_HTTP_ADDR`、デフォルト`:8083`)を追加し、既存CLIフラグと同じGo関数(`admin.SeedIAMPermissions`等、`services/iam/admin/connect_platform_admin.go`の`PlatformServer`経由)を直接呼ぶ。CLIフラグ自体は変更なし(そのまま残る)
- [x] `deploy/helm/traefik/dynamic/platform-admin-routers.yml`を新設し、公開`web` entryPointとは別の`internal` entryPointにこのRPCをスコープした(K8s NetworkPolicyのPod間通信ではなく、ADR-0022 Alternative 4が却下した理由の通りOperator Console用にブラウザから直接到達できる境界)。`routers.yml`(公開ファイル)が`IamPlatformAdminService`を参照しないことをテストで保証(`deploy/helm/traefik/dynamic/platform_admin_routers_test.go`)。ただし`internal` entryPoint自体をTraefikの静的設定(バインドするインターフェース/ポート)にどう定義するかはこのリポジトリに前例がなく未着手 — デプロイ先ごとに、公開されない実インターフェースへバインドする設定を運用者が追加する必要がある。**2026-10-03: 設計済み、[ADR-0096](../adr/0096-traefik-internal-entrypoint-single-instance-and-cluster-dns-operator-hosts.md)**（1つのTraefikに`internal`を持たせ公開Serviceに載せない。`deploy/helm/traefik`のラッパーchartで実現する）。実装は未着手
- [x] Operator Console側(ADR-0017計画済み)がこのRPCを叩く際は個人ログイン(`platform_operators`/`IsOperator`)を要求する方式を確定 — 2026-09-09、[ADR-0023](../adr/0023-operator-only-rpcs-on-platform-admin-service.md)でForwardAuth(AuthNのみ、CheckPermissionは追加しない)を`IamPlatformAdminService`に追加する方針に決定。実装はPhase 12参照
- [x] **2026-09-10追記**: 上記「CLIフラグ自体は変更なし(そのまま残る)」は[ADR-0027](../adr/0027-separate-operator-cli-sdk-and-retire-bootstrap-cli-flags.md)により廃止した。`cmd/iam-admin/main.go`の4フラグ(`-seed-iam-permissions`等)と対応する`run()`内分岐を削除し、`minerva-operator bootstrap ...`(`docs/todo/operator-cli-sdk-implementation-todo.md`)/Operator Consoleの`/bootstrap`画面に一本化した。呼び出し先のGo関数(`admin.SeedIAMPermissions`等)・RPCハンドラ自体は無変更

## Phase 12: Operator Console — アクセス申請/Operator管理RPCの配置修正・実装

[ADR-0023](../adr/0023-operator-only-rpcs-on-platform-admin-service.md) / [iam-service-design.md](../design/iam-service-design.md) 10.6〜10.7章の決定に基づく。Phase 10で`IamAdminService`に実装した`CreateAccessRequest`等のうち、実際の利用者がOperator Consoleしかいないものを`IamPlatformAdminService`側へ移設し、複数Operator運用を可能にする。Operator Console本体(フロントエンド)の実装タスクは[web-console-implementation-todo.md](./web-console-implementation-todo.md)で別途管理する。

**DB/repo**
- [x] `db/migrations`: `project_access_requests.status`のCHECK制約に`'withdrawn'`を追加(up/down) — `000013_add_withdrawn_access_request_status`
- [x] `db/repo/project_access_request_repository.go`: `Withdraw(ctx, id, requesterID)`(CAS: `status='pending' AND requester_principal_id=$2`のときのみ`withdrawn`へ)、`ListByOperatorRequester(ctx, pageSize, pageToken)`(`platform_operators`とJOINしrequesterがOperator登録済みの行のみを全件返す)
- [x] `db/repo/platform_operator_repository.go`: `Revoke(ctx, userID)`、`List(ctx, pageSize, pageToken)`、`Count(ctx)`(最後の1人ガード用)

**services/iam/admin**
- [x] `AccessRequestService`に`Withdraw`メソッド追加(本人確認込み、リポジトリのCASに委譲)。あわせて`ListForOperators`(Operator横断リスト)も追加
- [x] `PlatformOperatorService`新設: `Grant`(対象user_idの存在確認込み、`UserService.GetUser`経由)/`Revoke`(登録Operatorが0人になる場合は`ErrLastPlatformOperator`で拒否。対象が非Operatorの場合はcount確認自体をスキップするno-op)/`List`/`IsOperator`委譲
- [x] `connect_platform_admin.go`(既存ファイル)に`requireOperator`ヘルパー(`IsOperator`ベース、CheckPermissionは呼ばない)、および`CreateAccessRequest`/`WithdrawAccessRequest`/`ListAccessRequests`(project_id無し版)/`WhoAmI`/`GrantOperator`/`RevokeOperator`/`ListOperators`ハンドラを追加。**設計判断**: ADR-0023 Decision 2の記述は7 RPC全てを`IsOperator`でガードすると読めるが、`WhoAmI`は「非Operatorであることを本人に伝える」目的(Operator Consoleのログインゲート)と矛盾するため、`WhoAmI`のみ`requireOperator`を通さずcaller自身のidと`is_operator`を常に返す設計とした
- [x] `services/iam/admin/connect_access_request.go`から`CreateAccessRequest`ハンドラを削除(`IamAdminService`からの削除。`ListAccessRequests`/`ApproveAccessRequest`/`RejectAccessRequest`は変更しない)。あわせて`accessRequestService`インターフェースから未使用になった`Create`を削除

**proto**
- [x] `proto/paas/iam/v1/iam_platform_admin.proto`に上記7 RPCを追加。`AccessRequest`/`CreateAccessRequestRequest`/`ListAccessRequestsResponse`は`iam_admin.proto`からimportして再利用(重複定義しない)。project_id無し版のリクエストは新規`ListPlatformAccessRequestsRequest`として定義。あわせて`common.proto`の`AccessRequestStatus`に`ACCESS_REQUEST_STATUS_WITHDRAWN`を追加
- [x] `proto/paas/iam/v1/iam_admin.proto`から`CreateAccessRequest`のRPC定義を削除(メッセージ型`CreateAccessRequestRequest`自体は再利用のため残置)
- [x] `buf generate`でスタブ再生成(Go/TS両方)、`buf breaking --against '.git#branch=main'`で意図した破壊的変更(`IamAdminService.CreateAccessRequest`の削除のみ)であることを確認

**インフラ**
- [x] `deploy/helm/traefik/dynamic/platform-admin-routers.yml`の`iam-platform-admin-api`ルーターに`middlewares: [minerva-forwardauth-chain]`を追加。ファイル冒頭のコメントを「CheckPermissionは持たないがForwardAuthは持つ」(ADR-0023 Decision 1)に修正
- [x] `deploy/helm/traefik/dynamic/platform_admin_routers_test.go`にForwardAuthミドルウェアが実際に適用されていることを確認するテスト(`TestPlatformAdminRouters_RouterHasForwardAuthMiddleware`)を追加

**ドキュメント/テスト**
- [ ] `e2e/`にOperator Console相当のハーネス追加(ログイン→アクセス申請作成→取り下げ→ログアウト)。既存`e2e/web_console_test.go`と同型。**アクセス申請フローは未着手**（ハーネス自体は`e2e/web_console_operator_test.go`にあるが、プロジェクト削除タスクの再試行/スキップのみ） — Operator Console本体(フロントエンド)は2026-09-09に実装されたが([web-console-implementation-todo.md](./web-console-implementation-todo.md)側)、ブラウザ/Docker実行環境を要するe2eハーネスは引き続き未着手。バックエンドRPCレベル・フロントエンドコンポーネントレベルの検証は`services/iam/admin`のユニットテストと`web/operator-console`のVitestテストでカバー済み
- [x] Operator Console実装に伴い、`RegisterPermission`/`RegisterPredefinedRole`/`SeedIAMPermissions`/`BootstrapProjectServiceAccount`/`RotateProjectServiceAccountSecret`/`RehomeProjectServiceAccount`にも`requireOperator`ガードを追加(2026-09-09、[ADR-0024](../adr/0024-extend-operator-guard-to-catalog-bootstrap-rpcs.md)) — これらは元々ForwardAuth(AuthNのみ)としか保護されておらず、Operator ConsoleのUI経由でログイン済みの任意のユーザーが実行できてしまう状態だった
- [x] 本セクション完了後、本Phaseの各チェックボックスを`[x]`に更新しTDD evidenceへのリンクを追記(DB/repo・services/iam/admin・proto・インフラは完了。e2eハーネスのみ未着手として残す)

## Phase 13: 信頼済みシステムサービスレジストリ + CreateTrustedRoleBinding(ADR-0020をsupersede)

[ADR-0025](../adr/0025-trusted-system-service-role-binding-registry.md)の決定に基づく。ADR-0020の「新規project作成時、対象project_idのRoleBindingが0件の場合のみ」という狭いバイパスを撤廃し、Operator管理の信頼済みServiceAccountレジストリ + 専用RPC(`CreateTrustedRoleBinding`)に置き換える。

**DB/repo**
- [x] `db/migrations/000014_create_trusted_system_services`: `trusted_system_services(service_account_id UUID PK REFERENCES service_accounts(id), granted_by UUID NOT NULL REFERENCES users(id), granted_at TIMESTAMPTZ NOT NULL DEFAULT now())`
- [x] `db/project/migrations/000003_seed_internal_project`: 固定ID`00000000-0000-0000-0000-000000000000`の内部用Project行をseed(`projects`テーブルへのスキーマ変更なし、一覧に出ても実害なしというYAGNI判断 - ADR-0025 Decision 1)。この固定IDはcmd/iam-adminの既存`bootstrapProjectServiceAccountPlaceholderProjectID`定数と元々一致していたため、Project ServiceのServiceAccountは本マイグレーション以前から実質この内部Projectの所有物だった
- [x] `db/repo/trusted_system_service_repository.go`: `IsTrusted`/`Register`(冪等、ON CONFLICT DO NOTHING)/`Revoke`(冪等)/`List`(keysetページネーション、`platform_operator_repository.go`と同型)
- [x] ADR-0020専用だった`db/repo/role_binding_repository.go`の`CountByProject`、`services/iam/admin/rolebinding.go`の同名メソッド、`connect_server.go`の`roleBindingService`インターフェースの同メソッドを削除(他に呼び出し元がないことを確認済み)

**services/iam/admin**
- [x] `TrustedSystemServiceService`新設: `Register`(対象service_account_idの存在確認込み、`ServiceAccountService.Get`経由)/`Revoke`/`List`/`IsTrustedSystemService`委譲。`PlatformOperatorService`と同型だが、「最後の1件」floor制約は無し(ADR-0025は言及していない)
- [x] `connect_platform_admin.go`に`RegisterTrustedSystemService`/`RevokeTrustedSystemService`/`ListTrustedSystemServices`(いずれも`requireOperator`ガード、`granted_by`は常に呼び出し元principal)と`CreateTrustedRoleBinding`(新規`requireTrustedSystemService`ガード: 呼び出し元principalがServiceAccount型かつ`trusted_system_services`登録済みであることを要求。CheckPermissionもRoleBinding件数チェックも一切行わない)を追加
- [x] `services/iam/admin/connect_role_binding.go`の`CreateRoleBinding`からADR-0020バイパス分岐を削除し、常時`requirePermission`のみを通す通常ロジックに戻した。`connect_server.go`から`bootstrapBypassAllowed`/`trustedProjectServiceClientID`フィールドを削除、`NewServer`のシグネチャからも該当引数を削除

**proto**
- [x] `proto/paas/iam/v1/iam_platform_admin.proto`に`RegisterTrustedSystemService`/`RevokeTrustedSystemService`/`ListTrustedSystemServices`/`CreateTrustedRoleBinding`の4 RPCを追加。`CreateTrustedRoleBinding`は`iam_admin.proto`の`CreateRoleBindingRequest`/`common.proto`の`RoleBinding`をそのまま再利用(重複定義しない)
- [x] `buf generate`でスタブ再生成(Go/TS両方)

**Project Service連携**
- [x] `services/project/iam_owner_granter.go`の`iamRoleBindingClient`インターフェースを`IamAdminServiceClient.CreateRoleBinding`から`IamPlatformAdminServiceClient.CreateTrustedRoleBinding`へ切り替え
- [x] `cmd/project-admin`: `PROJECT_ADMIN_IAM_ADMIN_ADDR`(Traefik公開`web` entryPoint、`:8000`)を`PROJECT_ADMIN_IAM_PLATFORM_ADMIN_ADDR`(Traefik `internal` entryPoint、`:8001`)に置き換え、`dialIAMAdmin`を`dialIAMPlatformAdmin`(`IamPlatformAdminServiceClient`を返す)に変更
- [x] Project ServiceのServiceAccountを`trusted_system_services`へ実際に登録する手順は、意図的にCLIフラグ化していない(ADR-0025 Consequences: 自己登録の仕組みを作らない)。Operator Console側の登録用UI画面はPhase 14で追加した(`web/operator-console`の`/trusted-system-services`)

**ドキュメント/テスト**
- [x] `db/repo/trusted_system_service_repository_test.go`(RED→GREEN、Postgres実物)、`services/iam/admin/trusted_system_service_test.go`・`connect_platform_admin_test.go`(RED→GREEN、フェイク)
- [x] 既存`db/projectrepo/project_repository_test.go`の`TestProjectRepository_ListReturnsAllPagesWithoutDuplicatesOrGaps`が内部Project seed行の追加でRED化 → `total+1`件を期待するよう修正しGREEN化(ADR-0025 Decision 1の「一覧に出ても実害なし」判断をテスト側にも反映)
- [x] `services/iam/admin/connect_role_binding_test.go`のADR-0020バイパス専用テスト3件を、ServiceAccount呼び出し元でも常にCheckPermissionを要求することを確認する1件に置き換え
- [x] `e2e/web_console_test.go`(Playwright向けサーブモードハーネス、`MINERVA_E2E_SERVE=1`時のみ実行)を、`PlatformServer.CreateTrustedRoleBinding`経由の新フローに書き換え(トラステッドServiceAccountの`trusted_system_services`への事前登録を追加)
- [x]

## Phase 14: 内部ServiceAccount作成/一覧の汎用化(ADR-0026)

[ADR-0026](../adr/0026-generalize-internal-service-account-creation.md)の決定に基づく。`BootstrapProjectServiceAccount`が"project-service"専用に固定されているため、Project Service以外の将来の内部システムサービス(Audit Log Service等)のServiceAccountをOperator Consoleから作る手段が無かった。また`ListTrustedSystemServices`(ADR-0025)にフロントエンド実装が一つも無く、内部Project配下のServiceAccount・その信頼登録状態を確認する手段自体が無かった。

**services/iam/admin**
- [x] `bootstrap_project_service_account.go`: `BootstrapProjectServiceAccount`内の「名前で検索し無ければ作成」ロジックを`createOrFindServiceAccountByName(ctx, accounts, projectID, name)`に切り出し、`BootstrapProjectServiceAccount`はこれを`name="project-service"`固定で呼ぶ薄いラッパーに変更(外部契約は不変)。同ヘルパーを呼び出し元指定の`name`で呼ぶ`CreateInternalServiceAccount`を追加(空名は拒否)
- [x] `connect_platform_admin.go`に`CreateInternalServiceAccount`/`ListInternalServiceAccounts`(いずれも`requireOperator`ガード、対象Projectは既存の`bootstrapProjectServiceAccountPlaceholderProjectID`固定値を再利用)を追加

**proto**
- [x] `proto/paas/iam/v1/iam_platform_admin.proto`に`CreateInternalServiceAccount`/`ListInternalServiceAccounts`の2 RPCとメッセージを追加、`buf generate`でスタブ再生成(Go/TS両方)

**web/operator-console**
- [x] 新規`/trusted-system-services`画面: `CreateInternalServiceAccountPanel`(名前入力→作成、一度きりのclient secret表示)+ `ListInternalServiceAccounts`と`ListTrustedSystemServices`をservice_account_idでクライアント側joinした一覧テーブル(Register/Revokeボタン付き)
- [x] `app/router.tsx`/`app/shell/index.tsx`にルート・ナビリンクを追加

**ドキュメント/テスト**
- [x] `services/iam/admin`: `bootstrap_project_service_account_test.go`/`connect_platform_admin_test.go`にRED→GREENでテーブル駆動テスト追加(`go test ./services/iam/admin/... -race -cover` → PASS、coverage 88.4%)
- [x] `web/operator-console`: `features/trusted-system-services/{index,create-internal-service-account-panel}.test.tsx`追加(`npx vitest run` → 全57件PASS)、`npx tsc --noEmit`エラーなし
- [x]

## Phase 16: サービスグループ宛のRoleBinding自己付与（ADR-0098）

[ADR-0098](../adr/0098-service-group-role-grants-with-declared-grantable-roles.md)の決定に基づく。信頼済みサービスの自己申告RoleBindingを、呼び出し元SAではなく「サービスグループ」宛にし、付与できるロールをサービスが`DescribeCatalog`で宣言する。互換性は不要（AGENTS.md）なので、個別の`Grant*Role`と`CreateTrustedRoleBinding`は置き換えずに削除した。

- [x] **完了（2026-10-08）** DB: `trusted_system_services.service_group`（SAの所属サービス。`service_name`と別で重複可）と`grantable_roles`（JSONB）を既存マイグレーション000017/000018へ追加。`GroupRepository.EnsureByName`（冪等作成）、`AddMember`を冪等化
- [x] **完了（2026-10-08）** proto: `ServiceLifecycleSpec.grantable_roles`、`RegisterTrustedSystemServiceRequest`/`TrustedSystemService.service_group`、`GrantRoleToServiceGroup`。`CreateTrustedRoleBinding`と`GrantNotificationFanoutRole`・`GrantEnvironmentReaderRole`・`GrantBuildPublisherRole`・`GrantBuildTagCleanerRole`・`GrantStorageBucketReaderRole`・`GrantStorageDataWriterRole`を削除（`GrantProjectAdminRole`はプロジェクト作成者宛のため残す）
- [x] **完了（2026-10-08）** IAM: `ServiceGroupService`（内部プロジェクトに`<service>-controllers`グループ。Ensure/Join/Leave）。`RegisterTrustedSystemService`が`service_group`を受けてグループへ参加させ、別サービスへの付け替え・Revokeで外す。`GrantRoleToServiceGroup`は呼び出し元SAの所属サービスのグループへ、そのサービスの`grantable_roles`に含まれる**事前定義ロール**だけを付与（基本ロールは宣言しても拒否、ロール未登録は`FailedPrecondition`、未宣言は`PermissionDenied`）。拒否も監査に記録
- [x] **完了（2026-10-08）** `pkg/svcoperator.GrantRolesToServiceGroup`と、application/build/config/release/workloadobs/notification/auditの付与呼び出しの置き換え。各サービスは`DescribeCatalog`の`lifecycle.grantable_roles`で付与するロールを宣言
- [x] **完了（2026-10-08）** SDK/CLI/Operator Console: `RegisterTrustedSystemService`に`service_group`（`--service-group`、Consoleの列）。`scripts/dev-bootstrap.sh`が各サービスを`--service-group`付きで登録
- [x] **完了（2026-10-08）** 検証: ADR Risksの(a)内部プロジェクトのグループ経由のRoleBindingが`CheckPermission`で評価されること、(b)メンバー追加でテナントProjectのキャッシュが無効化されること、を`e2e/service_group_grant_test.go`（実Postgres・実Valkey）で確認。(c)内部プロジェクトも同じRPCで付与され、追加の対応は不要
- [x] **見送り（2026-10-09）** 新ロールの再同期は実装しない。ロール名を増やさず、既存ロールへ権限キーを足す運用で足りる（再登録だけで有効化済み全Projectへ反映。[ADR-0098](../adr/0098-service-group-role-grants-with-declared-grantable-roles.md) §4）

## Phase 15: Project削除連携・サービス申告契約（ADR-0074/0075/0077）

前提: [project-service-implementation-todo.md](./project-service-implementation-todo.md) Phase 8。各項目はTDD（RED→GREEN）で進める。

- [x] 【完了】`trusted_system_services`のマイグレーション: `enablement`・`depends_on`（`service_name`と`kind`=`HARD/SOFT`の組の配列）・`handles_project_deletion`列を追加（ADR-0075 Decision 2・5）（db/migrations 000019）
- [x] 【完了】`InitializeServiceCatalog`: `lifecycle`を保存し、`HARD`・`SOFT`の全ての辺に対して**依存の循環を拒否する**（未登録の依存先は許可）
- [x] 【完了】`ListRegisteredServices`: ライフサイクル宣言つきの一覧。ガードは、信頼済みシステムサービスまたはOperator（ADR-0077 Decision 1）
- [x] 【完了 2026-09-29】IAM自身のライフサイクル申告: `enablement=ALWAYS_ON`、`depends_on`は空、`handles_project_deletion=true`。**全サービスがIAMに`HARD`依存する**ため、IAMは依存グラフの末端＝最後の段になる（`admin.ServiceOperatorServer.DescribeCatalog`。IAM専用の登録経路は設けず、他サービスと同じ`register`＋`InitializeServiceCatalog`で取り込む。`operator_endpoint`のHostは`iam-operator.internal`/`iam-operator.localtest.me`で、Traefik内部entryPointのHostルータ→iam-adminの内部Platformリスナー。`dev-bootstrap.sh`・RUNBOOKに手順追記済み。**本番ではこの`register`＋`init-catalog`を実施しない限りIAMの申告がレジストリに載らない**）
- [x] 【完了 2026-09-29】IAM自身の`ServiceOperatorService.OnProjectDeleted(project_id)`: RoleBinding・CustomRole・グループ・グループメンバーシップ・AccessRequest・ServiceAccount（Hydraクライアント含む）を冪等に削除し、`DONE/FAILED`を返す（ADR-0074の追記(a)。専用の`DeleteProjectAuthorizationData`直接RPCは設けない）（`ProjectDeletionService`＋`db/repo.ProjectDataRepository.DeleteAuthorizationData`（単一ステートメントで原子的）。呼び出し元は信頼済みシステムサービスのみ。IAMの削除は1回の呼び出しで完結するため`IN_PROGRESS`は返さない。`project_states`の行はDELETEDトゥームストーンとして残す）
- [x] 【完了 2026-09-29】同じ処理の中で、`project_id`を含むキャッシュを無効化する（調査の結果、L2は既存の`InvalidateProject`で足りるため新設なし。L1（Node Agent）は明示的には無効化しない: ADR-0090によりDELETING以降は全判定が拒否にマスクされ、L1は数秒で失効するため。無効化失敗はエラーとして返しカスケードが再試行する）
- [x] 【完了 2026-09-29】テスト: 削除後に、キャッシュ済みの許可判定が残らず`CheckPermission`が拒否されること（L1・L2の両方）（`e2e/project_deletion_cache_test.go`。実Postgres・Valkey＋実Authz＋Node Agent。L2は`InvalidateProject`で即時に拒否、L1は明示無効化せずTTL経過後に拒否。`InvalidateProject`を外すと両方REDになる変異確認済み）

## Phase 17: ログインIdPの汎用化（汎用OIDC＋GitHub、DB管理）（ADR-0120）

[ADR-0120](../adr/0120-login-identity-providers-generalized-oidc-github-db-managed-envelope-encrypted-secrets.md)の決定に基づく（2026-10-19、accepted）。Phase 6のGoogle固定ログインを置き換える。互換シムは作らない（`IAM_ADMIN_GOOGLE_*`は廃止）。各項目はTDD（RED→GREEN）で進める。

### Phase 17a: コア（ログインの汎用化）

- [x] 【完了 2026-10-19】`pkg/secretref`: `Resolver`。`env:NAME`・`file:/path`を解決し、未設定・空・不正な参照は失敗。エラーに値（誤って貼られたsecret含む）を出さない。`Register(scheme, fn)`で`kms:`を後から追加できる
- [x] 【完了 2026-10-19】`pkg/secretbox`: AES-256-GCM（`Keyring`）。暗号文・nonce・`key_id`（`key_id`はAADにも束縛）。`LoadKeyring`が`IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF`（`<key_id>=<ref>[,...]`、先頭が現行鍵）を解決。改ざん・鍵世代違い・未知の`key_id`のテストあり
- [x] 【完了 2026-10-19】DB: `identity_providers`（`db/migrations/000002`を直接編集。旧`provider/config`形式は未使用だった）。`source=config`は`secret_ref`、`source=api`は暗号文を持つ（CHECK制約で排他）。`GitHub Enterprise Server`用に`base_url`列を追加。`db/repo.IdentityProviderRepository`（`UpsertFromConfig`は再seedでも`enabled`を保持、`DeleteConfigExcept`で設定から消えた行を掃除）
- [x] 【完了 2026-10-19】`DBProviderRegistry`: DBからの読み込みと30秒キャッシュ、`Invalidate()`で即時反映（Operator API実装時に呼ぶ）。`Validate`は起動時に全有効プロバイダを検証して失敗なら起動中止。実行時は1件の不調で他を隠さず、DB障害時は直前のキャッシュを返す。`GoogleAuthorizer`/`GoogleConfig`/`googleProvider`は削除
- [x] 【完了 2026-10-19】設定seed: `IAM_ADMIN_LOGIN_PROVIDERS`（JSON。`client_secret`キーは値を出さず拒否、`client_secret_ref`のみ、未知フィールド・重複id・不正なissuer等を拒否）を起動時にupsert。`source=config`行の編集・削除不可はOperator API側（17b）で強制する
- [x] 【完了 2026-10-19】汎用OIDCアダプタ（`OIDCProvider`）: discoveryは遅延実行（`https`のみ、接続時の解決済みIPでプライベート/ループバック/リンクローカル宛を拒否、discoveryの`issuer`一致確認）、Authorization Code＋PKCE(S256)＋`nonce`、ID Token検証（署名・`iss`・`aud`・`exp`必須・`nonce`。HMAC/noneは不許可）、`client_secret_post`/`client_secret_basic`の自動選択、`email_verified`は真偽値・`"true"`文字列に対応
- [x] 【完了 2026-10-19】GitHubアダプタ（`GitHubProvider`）: code exchange（HTTP 200＋`error`も失敗扱い）、`/user`の数値id＝`subject`、`/user/emails`のprimary＋verifiedのみ。`base_url`上書き（GHESは`<base>/api/v3`）。PKCE challengeも送る
- [x] 【完了 2026-10-19】`LoginHandler`/`CallbackHandler`: `/iam/login?provider=<id>`（省略時は有効が1つならそれ、複数ならIAM Adminが選択画面を返す）。**state設計はADRの「stateにprovider idを含めて署名」から変更**: `state`はランダム値とし、provider id・login_challenge・nonce・PKCE verifierはAES-GCMで封印した短命クッキー`iam_login_state`（HttpOnly・SameSite=Lax・10分・callbackで消去）に置く。verifier/nonceをフロントチャネルに出さず、callbackをログイン開始したブラウザに束縛できるため。`user_external_identities.provider`にはprovider idを入れる。Operator bootstrapは`email_verified=true`が必須
- [x] 【完了 2026-10-19】ログイン画面: 選択画面はIAM Adminがサーバー側で描画（HTMLエスケープ済み・`no-store`・CSP）。公開エンドポイント`GET /iam/login/providers`は`id`/`type`/`display_name`のみ返す。Web ConsoleのSPAはHydraへ直接リダイレクトするだけでIdP固有の画面を持たないため、SPA側の変更は不要（CLIのdevice flowも同じ画面を通る）
- [x] 【完了 2026-10-19】`IAM_ADMIN_GOOGLE_*`の廃止: `cmd/iam-admin/config.go`・`main.go`・`.env.example`・`docs/CONTRIBUTING.md`・`docs/guides/RUNBOOK.md`・`docs/design/iam-service-design.md`・`scripts/dev-*.sh`を更新（新設: `IAM_ADMIN_LOGIN_REDIRECT_URL`・`IAM_ADMIN_LOGIN_PROVIDERS`・`IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF`（必須）・`IAM_ADMIN_LOGIN_ALLOW_INSECURE_IDP`（開発・テスト用））。起動時のseed・検証にDBが要るため`cmd/iam-admin/main_test.go`は実Postgresを使う
- [x] 【完了 2026-10-19】監査: ログイン成功・JITプロビジョニング・失敗の`provider`を`LoginAudit`に記録（state不正は`unknown`、reason=`invalid_login_state`）
- [x] 【完了 2026-10-19】テスト: `pkg`単体（secretref 100%・secretbox 89%・hydralogin 88%）、`db/repo`統合、e2e（`e2e/mock_google_test.go`は実OIDC issuer＋authorizeエンドポイントを持つモックIdPに拡張し、ドライバがauthorize→callbackを辿る。PKCE・nonceも実際に通る。`web/e2e`のTSモックと`--host-resolver-rules`は不要になり削除）。GitHubアダプタはスタブサーバーの単体テストに加え、2026-10-20にHydra経由のe2e（`e2e/github_login_flow_test.go`、`mock_github_test.go`。GHES互換の`base_url`上書き・PKCE検証子の照合・primary＋verifiedメールの選択・`user_external_identities`に`github`＋数値idで記録されること）を追加。e2eハーネスは`loginIdP`インターフェースでGoogle/GitHubモックを差し替え可能

### Phase 17b: Operator API・Console・CLI/SDK/MCP

- [x] 【完了 2026-10-20】proto: `IamPlatformAdminService`に`CreateIdentityProvider`/`UpdateIdentityProvider`/`SetIdentityProviderEnabled`/`DeleteIdentityProvider`/`ListIdentityProviders`。secretは書き込み専用で、レスポンスに含めない。`buf generate`。`admin.IdentityProviderService`（検証は`hydralogin.ValidateProvider`をconfig seedと共有、secretは`secretbox`で封印、変更後に`DBProviderRegistry.Invalidate`）。`WithPlatformIdentityProviders`未設定時はUnimplemented
- [x] 【完了 2026-10-20】ガード: Operatorのみ。最後の有効なプロバイダは無効化・削除できない（FailedPrecondition）。`source=config`の行は編集・削除を拒否（`SetEnabled`のみ可）。最後の有効なプロバイダの検査と書き込みは同一トランザクションではない（Operatorの手動操作は低頻度で、競合しても有効0件になるだけで再有効化か再起動seedで戻せるため）。`Invalidate`は当該レプリカだけで、他レプリカは最大30秒のキャッシュTTLで反映
- [x] 【完了 2026-10-20】監査ログ: `iam.identity_provider.{create,update,enable,disable,delete}`（platform scope）。メタデータはcreateが`type`/`enabled`、updateが`secret_changed`のみで、secretの値は記録しない。一覧は読み取りなので記録しない
- [x] 【完了 2026-10-20】Operator Console: `web/operator-console/src/features/identity-providers`（ナビ「Identity Providers」）。一覧・登録・編集・有効/無効・削除。secretは`type=password`の入力のみで、編集時は空なら現行値を維持、送信後にstateから消す。`source=config`の行には Edit/Delete を出さず有効/無効のみ。削除は`window.confirm`。最後の有効プロバイダのガード（FailedPrecondition）はサーバーのメッセージをそのまま表示
- [x] 【完了 2026-10-20】Operator CLI/SDK/MCP annotation: `sdk/go/platformadmin`（5メソッド、`ListIdentityProviders`は非ページング）、`minerva-operator identity-providers create|update|enable|disable|delete|list`。`client_secret`はフラグ値で受けず`--client-secret-file`（`-`で標準入力）のみ。`update`はRPCが全項目置換のため`List`で現在値を取得し、指定フラグだけ上書きして送る。MCPは`list`/`enable|disable`/`delete`のみ`operator_only`で公開し（enable/disableとdeleteは`destructive`・`confirm_field=id`）、`create`/`update`はsecretがLLMコンテキストを通るため当初は意図的に非公開としたが、2026-10-24に`destructive`・`confirm_field=id`で公開に改めた(descriptionにsecretが会話ログに載る旨を明記。`docs/todo/mcp-adapter-implementation-todo.md` Phase 2.7)。`docs/guides/operator-cli-guide.md`・`operator-cli-sdk-design.md`・`mcp-adapter-design.md`を更新（`mcp-guide.md`は`iam_platform_admin_*`の包括記述で足りるため変更なし）
- [x] 【完了 2026-10-20】マスター鍵のローテーション: `iam-admin rotate-secret-key`（`IAM_ADMIN_DATABASE_URL`と`IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF`だけで動くサブコマンド、`cmd/iam-admin/rotate_secret_key.go`）。中核は`admin.ReencryptIdentityProviderSecrets`で、`source=api`の全行を先頭の現行鍵へ再暗号化する。冪等で稼働中も安全: 行ごとに`db/repo.RewrapSecret`が読み取った(`key_id`,`nonce`)でのCAS更新を行い、並行したOperator編集を上書きしない（その行は`skipped`として報告）。開けない行（鍵がリングに無い・改ざん）は触らず、他の行は続行して最後にエラーでまとめて報告。出力に秘密値は含めない。手順（新鍵を先頭に足して全レプリカへ展開→実行→旧鍵削除）は`docs/guides/RUNBOOK.md`の「Login IdP master-key rotation」

### 将来

- [ ] KMS: `SecretResolver`に`kms:`を追加し、マスター鍵のラップ元をKMSへ切り替える（`key_id`単位で再ラップ）。API・Console・スキーマは変えない
- [ ] Phase 2（GitHub Appによるprivateリポジトリのデプロイ）は[ADR-0121](../adr/0121-github-app-private-repository-deploy-installation-tokens-and-git-credential-api.md)で起こし（accepted）、`application-execution-implementation-todo.md`に置く

## Architecture Review由来の未完了項目（索引）

正本は [`docs/todo/review-followup-implementation-todo.md`](review-followup-implementation-todo.md)。状態はそちらで管理し、ここは本書の範囲に当たる未完了項目への索引（2026-11-21、DOC-05）。本書の既存の項目は変更していない。

- IMP-28 作成系の途中停止（ServiceAccountの `CreateClient` と `SetHydraClientID` の間でプロセスが止まると、Hydraクライアントと行が回収されない）
- TST-03 Platform遮断時のワークロード側の挙動の計測（IAM Authz不通時のfail-closedと30秒猶予、ADR-0142。マルチクラスタ環境が要る）
- INV-07 全RPCのガード列挙テスト（IAM Adminと IAM Platform は固定済み。Workload Identityは別の仕組みで未固定）
