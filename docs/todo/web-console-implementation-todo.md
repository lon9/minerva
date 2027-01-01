# Web Console (Tenant Console) 実装 TODOリスト

[web-console-design.md](../design/web-console-design.md) を実装可能な単位に分解したもの。[iam-implementation-todo.md](./iam-implementation-todo.md) Phase 9で「Web Console本体の実装タスクは別途フロントエンド側で管理する」とされていた分がこのドキュメント。[cli-sdk-implementation-todo.md](./cli-sdk-implementation-todo.md)と同じ粒度感（各フェーズがそれ自体でRED→GREEN→REFACTORを回せる単位）にしてある。

対象は**Tenant Console**（`web/console`）のみ。Operator Console（`web/operator-console`）はバックエンド（Platform Operator機能）の設計が固まっていないため、アプリ分割自体はPhase 7（後述）で雛形化するに留め、画面実装はスコープ外としていた（[web-console-design.md](../design/web-console-design.md) 1章・11章）。**2026-09-09、バックエンド（`IamPlatformAdminService`、[ADR-0022](../adr/0022-iam-platform-admin-network-boundary.md)〜[ADR-0024](../adr/0024-extend-operator-guard-to-catalog-bootstrap-rpcs.md)）が固まったため、この制約は解消しPhase 9でOperator Console本体の画面実装を行った。**

> **2026-10-23 UI/UX刷新（[ADR-0124](../adr/0124-web-console-url-scoped-routing-and-vercel-style-ux.md)）による置き換え**: 下記Phaseの完了済み項目は当時の実装履歴である。Organization/Project/Environmentの選択（`CurrentProjectProvider`のsetter、`ScopeRequired`、`localStorage`による選択の保持）、左ナビのフラットな構成、各画面の1ページ集約は、URLスコープ（`/o/:org/p/:project/e/:env`）・スコープ付きナビ・一覧→詳細→タブへ置き換え済みで、旧実装は残っていない。現在の構成と残作業は[web-console-ux-renewal-plan.md](../design/web-console-ux-renewal-plan.md)を正とする。

## 前提: IAM側の未完了タスクへの依存

以下は[iam-implementation-todo.md](./iam-implementation-todo.md) Phase 9のタスクであり、本ドキュメントの一部フェーズをブロックする。着手前に状態を確認すること。

- [x] Web ConsoleのHydra public OAuth2クライアント登録 → 解消済み。2026-09-05に対応（[iam-implementation-todo.md](./iam-implementation-todo.md) Phase 9）。`cmd/iam-admin`起動時に`IAM_ADMIN_WEB_CONSOLE_CLIENT_ID`/`IAM_ADMIN_WEB_CONSOLE_REDIRECT_URLS`/`IAM_ADMIN_WEB_CONSOLE_POST_LOGOUT_REDIRECT_URLS`を設定すれば、実際のclient_idはこれらの値に従う（例として`web-console`）。Phase 1（認証フロー）はこれで着手可能
- [x] Traefikの同一オリジンルーティング（静的配信 + Connectプロシージャパス） → 解消済み。2026-09-05に対応（[iam-implementation-todo.md](./iam-implementation-todo.md) Phase 9）。静的配信バックエンドのURL（`deploy/helm/traefik/dynamic/routers.yml`の`web-console-static`サービス、`http://web-console-static.web.svc.cluster.local`）はPhase 5で`deploy/helm/web-console`チャートが実装され、そのServiceデフォルト名と一致することを確認済み（`web`ネームスペースへのインストールを前提）
- [x] `buf.gen.yaml`へのTypeScript向けplugin追加（`@bufbuild/protoc-gen-es` / `@connectrpc/protoc-gen-connect-es`） → 解消済み。`buf`導入後の2026-09-05に対応（[iam-implementation-todo.md](./iam-implementation-todo.md) Phase 9）。生成先は`web/console/src/gen`（ルート`package.json`にv1.x系で固定したcodegen pluginを追加）。Phase 0のAPIクライアント生成タスクはこれで着手可能
- [x] UI用権限取得RPCの`iam_admin.proto`追加可否の決定 → 解消済み。**決定(2026-09-05): YAGNI側（RPC追加なし、出し分けなし）**。UIは常に全操作を表示し、権限がない場合はサーバ側`CheckPermission`の`permission_denied`エラーをそのまま表示する。Phase 4はこれで着手可能（下記の「RPC追加を採る場合」の項目は不採用、削除）

## Phase 0: 基盤セットアップ

- [x] `/web/console`ディレクトリ作成（[web-console-design.md](../design/web-console-design.md) 7章の構成: `src/app/{shell,router.tsx,providers.tsx}`, `src/features/{auth,iam}`） — Done 2026-09-05
- [x] `/web/packages/{ui,auth,i18n}`パッケージ作成（Tenant Console/Operator Console間の共有パッケージ） — Done 2026-09-05
- [x] Vite + React + TypeScriptのプロジェクトセットアップ（`vite.config.ts`, `package.json`） — Done 2026-09-05
- [x] `buf.gen.yaml`のTypeScript pluginが生成したコードを`web/packages/api-client`に取り込み、Connectクライアントファクトリでラップする最小疎通確認（`GetCurrentUser`呼び出し1本） — `buf.gen.yaml`の出力先を`web/console/src/gen`から`web/packages/api-client/src/gen`へ変更し、`createApiClients(transport)`ファクトリ（`src/client.ts`）で`IamAdminService`/`IamAuthzService`をラップ
- [x] Tailwind CSS + Radix UI + Shadcn/uiのセットアップを`web/packages/ui`に導入（Button, Input コンポーネント作成、Tailwind 3.4.13 + PostCSS） — Done 2026-09-05
- [x] react-i18nextのセットアップと`t()`ラッパーの最小骨格（英語翻訳リソース） — Done 2026-09-05

## Phase 1: 認証フロー（Authorization Code + PKCE）

[web-console-design.md](../design/web-console-design.md) 5〜6章の実装。`web/packages/auth`に置く。

- [x] `code_verifier`/`state`/`nonce`生成（暗号論的乱数生成）と`sessionStorage`への一時保存 — PKCE utilities complete (12 tests), generateState/generateNonce done.
- [x] `/login`: Hydraの`/oauth2/auth`へのフルページリダイレクト（PKCEの`code_challenge`生成を含む） — handleLogin done (4 tests), Vite env vars configured
- [x] `/auth/callback`: `state`照合 → 認可コード交換 → IDトークン検証（Hydra公開JWKSでの署名検証、`iss`/`aud`/`exp`/`nonce`検証） → `sessionStorage`の4項目削除 → 元のパスへ遷移 — handleCallback done (5 tests), jose@5.8.1 for JWT verification
- [x] トークンのメモリ内保持ストア（6章決定A。localStorage/sessionStorageへの永続化はしない） — InMemoryTokenStore done (15 tests verify never-persist guarantee)
- [x] `/logout`: メモリ上トークン破棄・TanStack Queryキャッシュクリア → Hydra revocationエンドポイント呼び出し → RP-Initiated LogoutへのフルページGET遷移（5.1章） — handleLogout done (6 tests), revocation and cache clearing verified
- [x] Connectインターセプタ: Bearer token injection、5.2章の全トリガー実装完了 — `exp`近接時の事前更新（プライマリ）＋`unauthenticated`応答時のフォールバック再試行（1回限定）、両方ともsingle-flight
- [x] 未認証アクセス時のリダイレクト（元のパスの相対パス検証によるオープンリダイレクト防止を含む） — validateSameOriginPath done (8 tests), reused in /login and /auth/callback
- [x] 認証ライブラリ決定: 自前実装PKCE採用（`oidc-client-ts`より簡潔、メモリ制約に適合） — Done: self-implemented + jose for JWT.
- [x] `/login`・`/auth/callback`・`/logout`への実ルート配線 — 上記`handleLogin`/`handleCallback`/`handleLogout`はPhase 1完了時点では`web/packages/auth`内でユニットテスト済みなだけで、実際のルート（`AuthFeature`）には配線されておらず未認証リダイレクトガードも存在しなかった（=ログイン不能な状態だった）。`LoginPage`/`CallbackPage`/`LogoutPage`（`web/console/src/features/auth`）と`RequireAuth`（`web/console/src/app/require-auth.tsx`）で配線。あわせて`handleCallback`が成功直後に`window.location.replace`でフルページ遷移していたバグ（メモリ内保持トークンを直後に自分で消してしまう）を修正し、`{redirectPath, currentUser}`を返してSPA側でクライアントサイド遷移する方式に変更

## Phase 2: AppShell・ルーティング基盤

[web-console-design.md](../design/web-console-design.md) 7章・7.1章・7.2章の実装。

- [x] `app/router.tsx`: feature単位の`React.lazy` + dynamic importによるルート定義 — Done: createBrowserRouter with routes: /, /login, /auth/callback, /logout, /iam/*, lazy AuthFeature & IamFeature
- [x] `app/shell/`: 左ナビゲーション + Projectスイッチャー（プレースホルダ、Phase 5） — Done: AppShell with nav links + disabled project switcher placeholder
- [x] `app/providers.tsx`: `QueryClientProvider` + `AuthProvider` + i18n init — Done: Providers wrapper in console app
- [x] SPAのディープリンク確認（`/iam/groups`直接アクセス・リロードでのフォールバック動作。Phase 5の配信側フォールバック設定と合わせて検証） — Phase 5で解消。`deploy/images/web-console/nginx.conf`の`try_files $uri /index.html`実装後、実際にDockerイメージをビルド・起動して`/iam/groups`に直接アクセスした際`/`と同一のindex.htmlが返ることをtestcontainers-goで確認済み

## Phase 3: IAM画面実装

[web-console-design.md](../design/web-console-design.md) 8章。各画面は[`iam_admin.proto`](../../proto/paas/iam/v1/iam_admin.proto)のRPCに1:1対応する。

- [x] `/` ダッシュボード（`GetCurrentUser`の表示） — `CurrentUserDashboard`実装（id/email/created_at表示、loading/error状態あり）+ `DashboardFeature`を`/`のindexルートに配線。3テスト全PASS
- [x] `/iam/service-accounts`: 一覧・作成・削除・キーローテーション — `ServiceAccountList`実装（一覧/作成/削除/キーローテーション、client_secretはワンタイム表示）+ `/iam/service-accounts`ルート配線。7テスト全PASS
- [x] `/iam/groups`: 一覧・作成・メンバー管理 — `GroupList`実装(一覧/作成/削除/メンバー追加・削除、PrincipalType選択UI)+ `/iam/groups`ルート配線。9テスト全PASS
- [x] `/iam/roles`: カスタムロールの一覧・作成・編集・削除（basic/predefinedは読み取り専用）。登録元サービス（`RegisterPermissionRequest.service`）ごとにグルーピングし検索・絞り込みができるパーミッションピッカー（8章の権限選択UI設計方針） — `RoleList`実装(一覧/作成/編集/削除、サービスごとにグルーピングされた検索可能な権限ピッカー)+ `/iam/roles`ルート配線。ピッカーに必要な`ListPermissions` RPCが`iam_admin.proto`に存在しなかったため新規追加(`pkg/rbac.CatalogEntry`に`Service`フィールド追加、`PermissionRepository.List`のSQL更新、`buf generate`)。9テスト全PASS(Go側2テスト含む)
- [x] `/iam/role-bindings`: 一覧・作成・削除 — `RoleBindingList`実装(一覧/作成/削除、principal type選択UI)+ `/iam/role-bindings`ルート配線。7テスト全PASS
- [x] 各画面のコンポーネントテスト(React Testing Library、Connectクライアントはモック) — Phase 3の全画面(dashboard/service-accounts/groups/roles/role-bindings)でRTL + モックConnectクライアントによるコンポーネントテストを実装済み。計42テスト全PASS(`npx vitest run`)

## Phase 4: 権限に応じたUI制御

[web-console-design.md](../design/web-console-design.md) 9章。**決定(2026-09-05): YAGNI側**（UI用権限取得RPCは追加しない、出し分けなし。[iam-implementation-todo.md](./iam-implementation-todo.md) Phase 9参照）。

- [x] サーバ側の`permission_denied`をUIでエラー表示するだけの共通ハンドラ実装 — `web/packages/api-client/src/errors.ts`に`getErrorMessage(error, fallback)`を新規実装。ConnectErrorの`Code.PermissionDenied`のみ固定の親しみやすい文言に差し替え、それ以外は`rawMessage`をそのまま表示（サーバの実際のエラー内容を隠さない）。5画面(`service-accounts`/`groups`/`roles`/`role-bindings`/`access-requests`)で重複していた`error instanceof Error ? error.message : "..."`という同一パターンをこの共通ハンドラに置き換え
- [x] UI側は権限に応じた表示制御を行わないため、サーバ側チェック（`CheckPermission`）が唯一の認可判断であることをコードコメント/レビュー観点として明記 — 上記5画面の`handleActionError`それぞれに「UI-side error handling only surfaces the server's decision; CheckPermission on the server is the sole authorization check (web-console-design.md 9章)」とのコメントを追加

## Phase 5: 配信・デプロイ

[web-console-design.md](../design/web-console-design.md) 4.1章・11章。前提のTraefikルーティング完了に依存する。

- [x] 静的ビルド成果物を配信する軽量コンテナ（nginx等）の実装。未知パスを`index.html`へフォールバックさせる設定必須（ディープリンク対応） — `deploy/images/web-console/nginx.conf`実装（`nginxinc/nginx-unprivileged`ベース、`try_files $uri /index.html`によるSPAフォールバック、`index.html`/`config.json`は`no-store`・content-hashされた`/assets/`は`immutable`長期キャッシュ）。testcontainers-goで実際にDockerイメージをビルド・起動して確認
- [x] ランタイム設定注入の実装方式決定（起動時`config.json`生成 + fetch、または`index.html`テンプレートへのinject）と実装（[ADR-0016](../adr/0016-oss-public-cloud-positioning-web-console.md)） — 前者（config.json生成+fetch方式）を採用。`deploy/images/web-console/docker-entrypoint.d/40-generate-runtime-config.sh`が`WEB_CONSOLE_*`環境変数から起動時に`config.json`を生成（必須変数欠如時はfail-fast、ダブルクォートエスケープ済み）、`web/console/src/lib/runtime-config.ts`がSPA起動時にfetchし、失敗時はVite環境変数にフォールバック（ローカル`vite dev`向け）
- [x] 配信コンテナの公式Dockerイメージ化・Helm chart化（OSS配布物としての前提条件） — `deploy/images/web-console/Dockerfile`（pnpm workspaceビルドステージ + 非rootなnginx配信ステージ）と`deploy/helm/web-console`（Deployment/Service、`WEB_CONSOLE_*`環境変数をvaluesから`required`で必須化、`runAsNonRoot`）。Serviceのデフォルト名は`deploy/helm/traefik/dynamic/routers.yml`の既存プレースホルダ`web-console-static`に合わせた

このフェーズの実装中に、`web/console`と`web/operator-console`の両方で本番ビルド（`vite build`）が一度も実行されたことがなく、2つのバグが埋もれていたことが判明・修正された: (1) `postcss.config.js`が`tailwindcss`/`autoprefixer`を要求するのに両アプリの`package.json`が依存として宣言しておらず（`@minerva/ui`パッケージ経由の依存ホイスティングでローカルでは偶然動いていた）Dockerのfiltered installで初めて顕在化、(2) `index.css`の`@apply border-border`に対応する`border`カラートークンが`tailwind.config.ts`/CSS変数のどちらにも定義されていなかった。両アプリの

## Phase 6: E2E・仕上げ

- [x] E2Eテスト戦略の確定（Playwright想定、11章の未着手事項） — **決定(2026-09-06): Playwright + 既存`e2e/`パッケージ（testcontainers-go）の再利用**。ブラウザ操作はPlaywright、裏側の実Postgres/Redis/Hydra起動は新規Node実装を作らず`e2e/iam_login_flow_test.go`等と同じGoヘルパー（`startHydra`/`newMockGoogleServer`等）を再利用する方式とした（重複実装を避けるため）。詳細は次項。
- [x] E2Eテスト: ログイン → ServiceAccount作成 → RoleBinding付与 → ログアウトの一連の流れ（実Hydra/実Control Plane Servicesに対して） — `web/e2e`（Playwright）を新規実装。`e2e/web_console_test.go`の`TestServeWebConsoleForPlaywright`（Playwrightの`webServer`として起動される、通常の`go test ./e2e/...`では`MINERVA_E2E_SERVE=1`未設定のためskipされ無害）が実Postgres/Redis/Hydra + IAM Adminの実HTTPハンドラ（login/consent/logout/token-hook/Connect、+ TraefikのForwardAuthを模したミドルウェア）+ 実`web/console`本番ビルドを同一オリジンで起動し、`web/e2e/tests/console-flow.spec.ts`がブラウザ経由で一連の流れを操作する。Googleのみモック（当初`page.route()`で試みたが、Hydra→IAM Admin→Googleの多段クロスオリジンリダイレクト連鎖の2段目以降でFetchドメインの割り込みが効かないというこのサンドボックス特有の問題があり、`--host-resolver-rules`で`accounts.google.com`をローカルの実HTTPSサーバへ付け替える方式に変更）。**最終的に`npx playwright test`が実際にDockerコンテナ（Postgres/Redis/Hydra）+実ブラウザで完全PASSすることを確認した**（1 passed）。この過程で6件の実バグを発見・修正: (1) HydraのRP-Initiated Logoutを受け取る`/iam/logout`ハンドラが存在しなかった → `hydralogin.LogoutHandler`等を新規実装。(2) `AppShell`のナビゲーションリンクが素の`<a href>`でフルページリロードが発生する実用上のバグ → `Link`に置き換え。(3) トークン交換リクエストに`redirect_uri`が欠落しHydraが`invalid_grant`で拒否 → RFC 6749 4.1.3通り送信するよう修正。(4) IDトークンの`iss`検証が末尾スラッシュを許容していなかった → 両形式を許容するよう修正。(5) `forwardauth.Verifier`の`Config.Audience: ""`が正しく「チェック無効化」として動作しない実バグ（golang-jwt/jwt/v5 v5.3+の`WithAudience`可変長引数化が原因）を発見・修正 — **この修正の過程で、Web Console・CLIともにHydra認可リクエストでaudienceを一切要求/付与していないという、本番デプロイで`IAM_AUTHZ_JWT_AUDIENCE`に実値を設定した瞬間に全ログインを機能停止させる、より大きな未解決課題が判明した(Web Console単体のスコープを超えるため今回は未着手、詳細と対応要件は[iam-implementation-todo.md](./iam-implementation-todo.md)「既知の重大な未解決課題」に記録)**。(6) ログアウトが3重に壊れていた: `post_logout_redirect_uri`未送信 → Hydra側`urls.self.issuer`の話ではなくHydraが独自フォールバック画面に飛ぶ、`AppShell`のLogoutリンクが(2)の修正で意図的に素の`<a>`のまま残されていたためフルリロードでトークンストアが失われる、`LogoutPage`が`auth.clearAuth()`を`handleLogout()`より先に呼びトークンを読む前に消していた、の3点をそれぞれ修正。加えてGo側: HydraのCORS設定（`serve.public.cors`）未設定を発見・修正（`corsAllowedOrigin`引数追加）（全修正のRED→GREENエビデンス、および未解決課題の詳細を記載）。
- [x] READMEにWeb Consoleの起動手順・開発環境セットアップを追記 — ルート`README.md`に「Web Console development」節（`vite dev`起動手順、ランタイム設定のVite env varフォールバック、コンポーネントテスト実行方法、E2E実行への導線）を追加。E2Eの詳細手順は`web/e2e/README.md`に切り出した。

## Phase 7: Web Console 2アプリ分割・Operator Console雛形

[iam-implementation-todo.md](./iam-implementation-todo.md) Phase 11と同一内容。管理主体を一本化するため、進捗はそちらで追跡し、本ドキュメントでは重複記載しない。

## Phase 8: Project Service機能の統合

[project-service-implementation-todo.md](./project-service-implementation-todo.md) Phase 6と同一内容。管理主体を一本化するため、進捗はそちらで追跡し、本ドキュメントでは重複記載しない（`features/projects`の一覧・作成画面、Project Switcherの実装まで完了。role-bindings等のProject ID選択UI化とE2Eテストが次に着手すべき事項として残っている）。

## Phase 9: Operator Console本体の画面実装

`web/operator-console`はPhase 7でスキャフォールドとアクセス申請提出フォームのみ実装されていた（認証はプレースホルダ）。バックエンド側の`IamPlatformAdminService`が固まった（[ADR-0022](../adr/0022-iam-platform-admin-network-boundary.md)〜[ADR-0024](../adr/0024-extend-operator-guard-to-catalog-bootstrap-rpcs.md)）ことを受け、以下を実装した。

- [x] 実ログイン機能（プレースホルダの置き換え） — Tenant Consoleの`runtime-config.ts`/`features/auth/*`/`app/require-auth.tsx`パターンを移植（`@minerva/auth`共有パッケージをそのまま再利用）。`platformApiBaseUrl`（`IamPlatformAdminService`用の別ベースURL、ADR-0022）を`RuntimeConfig`に追加
- [x] `WhoAmI`ベースのOperatorゲート（`app/require-operator.tsx`）— `RequireAuth`の内側、`AppShell`の外側にネストし、非Operatorには遮断画面を表示
- [x] ブートストラップ操作画面（`/bootstrap`）— Seed IAM Permissions・Bootstrap/Rotate/Rehome Project Service Accountの4パネル
- [x] Operator管理画面（`/operators`）— Grant/Revoke/一覧
- [x] アクセス申請キュー（`/access-requests`）— 既存の申請提出フォームに加え、全Operator横断の申請一覧・取り下げを追加。この過程で既存`SubmitAccessRequestForm`が型エラー状態（`IamAdminService.createAccessRequest`はADR-0023で`IamPlatformAdminService`へ移設済みのため存在しない）だったことが判明し修正した
- [x] 共有`@minerva/api-client`に`OperatorApiClients`/`createOperatorApiClients`（2トランスポート構成）を追加。既存の`ApiClients`/`createApiClients`（Tenant Console用）は変更なし
- [x] ローカル開発: Traefikに`internal`エントリポイント（`:8001`）を追加し、`IamPlatformAdminService`をForwardAuth経由で疎通できるようにした（`Procfile`、`deploy/dev/traefik/local/platform-admin-routers.yml`）。これまでローカルでは`IamPlatformAdminService`に到達する手段が存在しなかった

**既知のギャップ（解消済み: Phase 12でOperator用ハーネスを追加、2026-10-23にa11y・ビジュアルリグレッションも追加。[web-console-ux-renewal-plan.md](../design/web-console-ux-renewal-plan.md) Phase 6）**: Operator Console向けのPlaywright/ブラウザE2Eハーネスは未着手（Phase 6がTenant Console向けに構築したものとは別物が必要で、ブラウザ/Docker実行環境を要するため今回のスコープ外とした）。バックエンドRPCレベル・フロントエンドコンポーネントレベルの検証はGoユニットテスト・Vitestでカバー済み。

## Phase 10: 内部ServiceAccount作成/一覧画面（ADR-0026）

Phase 9の`/bootstrap`画面は"project-service"専用の`BootstrapProjectServiceAccount`のみを呼んでおり、Project Service以外の将来の内部システムサービス（Audit Log Service等）のServiceAccountを作る手段がコンソールに無かった。また`ListTrustedSystemServices`（ADR-0025で追加済みのRPC）を呼ぶ画面が一つも無く、内部Project配下のServiceAccountとその信頼登録状態を確認する手段が無かった。

- [x] 新規`/trusted-system-services`画面（`features/trusted-system-services`）— `CreateInternalServiceAccountPanel`（任意の名前でServiceAccountを冪等に作成、一度きりのclient secret表示）+ `ListInternalServiceAccounts`と`ListTrustedSystemServices`をservice_account_idでクライアント側joinした一覧テーブル（信頼済み表示、Register/Revokeボタン）
- [x] `/bootstrap`画面自体は変更しない（`BootstrapProjectServiceAccount`は"project-service"専用のまま、ADR-0026 Decision）
- [x] `app/router.tsx`に`trusted-system-services`ルート、`app/shell/index.tsx`にナビリンクを追加

## Phase 11: IAM RBACグラフエディタ(ノードベースUI)

テナントユーザから「IAMサービスの各操作をノードベースのUI上で実施できるようにしてほしい」との要望を受け実装。スコープはユーザとの対話で確認: User/ServiceAccount/Group/Roleをノード、GroupMembership/RoleBindingをエッジとして描画・編集するRBACグラフエディタ(Node-REDのようなワークフロー自動化キャンバスではない)。AccessRequestsと`IamPlatformAdminService`(Operator Console)系操作は対象外。

- [x] `@xyflow/react`(React Flow) v12を新規依存として追加(`npm view`でレジストリ到達性と現行バージョンを確認済み、リポジトリ内に既存のノードグラフライブラリなし)
- [x] `features/iam/graph/graph-model.ts` — フレームワーク非依存の純粋関数。IAMエンティティ一覧をノードに、GroupMembership/RoleBindingをエッジに変換し、キャンバス上のconnect/delete操作が意味するRPCを解決する(`resolveConnectionAction`/`resolveEdgeDeleteAction`/`resolveNodeDeleteAction`)。28テスト全PASS
- [x] `features/iam/graph/graph-actions.ts` — 上記の解決結果から実際に`ApiClients.iamAdmin`のRPC(AddGroupMember/CreateRoleBinding/RemoveGroupMember/DeleteRoleBinding/DeleteGroup/DeleteServiceAccount/DeleteCustomRole)を呼び出す薄い非同期層。11テスト全PASS
- [x] `features/iam/graph/iam-graph.tsx`(`IamGraph`) — 5つのlist RPC(+グループ数分の`ListGroupMembers`)をTanStack Queryで取得しキャンバスを描画、ノード/エッジのconnect/delete操作をgraph-actionsに配線、Group/ServiceAccount/カスタムRole(権限なしで作成、既存`/iam/roles`で編集)の作成フォームをツールバーに実装。6テスト全PASS。実装中に発見した実バグ: `useQueries()`が値不変でも毎レンダー新しい配列参照を返すため、それを`useEffect`の依存配列に直接使うと無限レンダーループが発生 → `dataUpdatedAt`ベースのフィンガープリント文字列に変更して解消
- [x] `/iam/graph`ルート配線(既存の`iam/*`ワイルドカードルートでカバー済みのためrouter.tsx変更不要)+ AppShellへの「IAM Graph」ナビリンク追加。5テスト全PASS
- [x] `npx vitest run`(146テスト全PASS)・`npx tsc --noEmit`・`npx vite build`で確認

**既知のギャップ**: (1) 実キャンバス上でのドラッグによるconnect/disconnect操作自体はjsdom/RTLの制約上自動テスト対象外(意思決定ロジックは`graph-model`/`graph-actions`側で100%分岐カバー済み、実バックエンドに対する手動確認は本セッションのスコープ外)。Playwrightでの追加(`web/e2e/tests/console-flow.spec.ts`と同様の手法)が次の課題。(2) 権限編集(`ListPermissions`/`UpdateCustomRole`)・キーローテーション(`RotateServiceAccountKey`)・単一エンティティ参照(`GetUser`/`GetCurrentUser`/`GetRole`)はグラフ画面のスコープ外のまま意図的に据え置き、既存の`/iam/roles`・`/iam/service-accounts`画面が引き続き担当。

## Phase 12: Operator Console — サービス依存グラフ・Project削除状況（ADR-0077）

前提: バックエンドの[project-service-implementation-todo.md](./project-service-implementation-todo.md) Phase 8a（`ListRegisteredServices`）・8e（Operator向けRPC）が先に必要。各項目はRED→GREENで進める（純関数はVitest、画面はコンポーネントテスト）。

- [x] 【完了 2026-09-29】`web/operator-console`に`@xyflow/react`・`@dagrejs/dagre`を追加（Tenant Consoleと同じ版）。ルート単位の遅延ロードに含め、初期バンドルを増やさない（`vite build`で`project-deletions/detail`チャンクに収まり、初期バンドルは増えないことを確認）
- [x] 【完了 2026-09-29】`@minerva/api-client`の`OperatorApiClients`に、`ProjectPlatformService`（`ListProjectDeletions`・`GetProjectDeletion`・`RetryProjectDeletionTask`・`SkipProjectDeletionTask`）と、`ListRegisteredServices`を追加
- [x] 【完了 2026-09-29】`features/service-graph`のモデル（純関数、100%分岐カバー）: `ListRegisteredServices`の応答→ノード・辺、`HARD`実線・`SOFT`破線、IAMへの辺の畳み込みトグル、削除カスケードの段（依存の逆トポロジカル順）の番号付け、Project選択時の有効/無効サービスのハイライト
- [x] 【完了 2026-09-29。Project選択は、そのProjectの`ListEnabledServices`をOperatorが呼べる場合のみ有効（公開`ProjectService`はProject権限で認可しており、Operator向けの参照RPCは無い。権限が無ければ権限エラーを画面に表示する）】`/services/graph`画面: dagreでレイアウトし、xyflowで読み取り専用に描画。`ALWAYS_ON`と`OPT_IN`を色または形で区別。Project選択（任意）、IAM辺のトグル
- [x] 【完了 2026-09-29】`features/project-deletions`のモデル（純関数）: タスク→DAG、状態（`PENDING/IN_PROGRESS/DONE/FAILED/SKIPPED`）→色・ラベル、猶予期間の残り時間の計算
- [x] 【完了 2026-09-29】`/project-deletions`一覧画面: 状態フィルタ、進捗の集計、`FAILED`を含むProjectの強調
- [x] 【完了 2026-09-29。ただし「スキップした運用者と理由」は`ProjectDeletionTask`に載っておらず（`last_error`・`attempts`は失敗の履歴として残る）、監査ログ側にのみ記録されるため未表示】`/project-deletions/:projectId`詳細画面: タスクのDAGと、ノード選択時のパネル（`last_error`・`attempts`・スキップした運用者と理由）。`DELETING`の間は5秒間隔でポーリングし、それ以外では止める
- [x] 【完了 2026-09-29】`FAILED`ノードの操作: 再試行ボタン、スキップ（確認ダイアログ＋理由の入力必須）。実行後に一覧・詳細を再取得する
- [x] 【完了 2026-09-29。i18nは未対応: 既存のOperator Console画面（access-requests・trusted-system-services等）も英語固定のため、それに揃えた】ルーター・ナビゲーションへの追加（`require-operator`の内側）。i18n（日本語・英語）
- [x] 【判断済み 2026-09-29: 切り出さない】共通化の判断: Tenant Consoleのグラフ部品と重複する場合は、読み取り専用の部品を`web/packages/ui`へ切り出す（Tenant ConsoleのIAMグラフは編集可能・IAM固有のレイアウト（グループ→メンバーの層配置）で、こちらは読み取り専用の汎用DAGのため重複は実質無い。`operator-console/src/components/dag`に置き、共有化は2つ目の利用側が現れてから）
- [x] 【完了 2026-09-29。`/services/graph`は未カバー】Playwright E2E（`web/e2e/tests/operator-console-flow.spec.ts`）: ハーネス（`e2e/web_console_operator_test.go`）がOperator Consoleを2つ目のオリジン（既定4181）で配信し、ブラウザのログインユーザーをプラットフォームOperatorに登録、実`DeletionCascade`を偽の時計で回してstorageが`FAILED`のまま`DELETING`に残るProjectを2件seedする。一覧の`FAILED`強調と進捗 → 詳細のDAG → `Retry`で`PENDING`、`Skip`は空白のみの理由では確定不可・理由入力で`SKIPPED`、を実Postgres/Hydra/`ProjectPlatformAdminService`越しに確認。変異確認済み（Retryの呼び出し・理由の必須チェックを外すとRED）。依存グラフはハーネスでは`cascadeRegistry`固定で、IAMの`ListRegisteredServices`越しではない

## Phase 13: Tenant Console — Project削除・復元（ADR-0074）

前提: バックエンドの`DeleteProject`（論理削除）・`UndeleteProject`は完了済み（[project-service-implementation-todo.md](./project-service-implementation-todo.md) Phase 8）。

- [x] 【完了 2026-09-29】`features/projects/project-list`: 行ごとの削除ボタン。`project_id`の再入力で確認（一致するまで確定ボタンは無効）、猶予期間の説明つき。権限の出し分けはせず、サーバの`permission_denied`を表示する（2026-09-05の決定どおり）
- [x] 【完了 2026-09-29】状態バッジ（`DELETE_REQUESTED`=Pending deletion・`DELETING`・`DELETED`）と、`DELETE_REQUESTED`のみの復元ボタン（`UndeleteProject`）。`DELETING`/`DELETED`は操作なし
- [x] 【完了 2026-09-29】内部用Projectの削除ガード: バックエンドが`FAILED_PRECONDITION`で拒否し（`ErrInternalProject`）、UIは削除ボタンを出さない
- [x] 【完了 2026-09-29】猶予期間の満了: `Project.grace_period_expires_at`（`DELETE_REQUESTED`のみ）を追加（proto・`buf generate`済み）し、一覧に「restorable until YYYY-MM-DD」（UTC）を表示
- [x] 【完了 2026-09-29】※2026-11-18に確認の入力はIDから名前に変更（DES-22、IMP-54）。以下は当時の記録: Playwright E2E（`web/e2e/tests/console-flow.spec.ts`）: Project作成 → 誤ったIDでは「Confirm delete」が無効 → 正しいID再入力で削除 → 「Pending deletion (restorable until YYYY-MM-DD UTC)」表示・Deleteボタン消滅 → Restoreで元に戻る、を実Postgres/Hydra/Project Service越しに確認。変異確認済み（バッジ文言を壊すとRED）。ゲートウェイ・NATSによる状態マスク（ADR-0090）越しではない

## Phase 14: Tenant Console — 実行基盤・サービス有効化・Storage（2026-10-07）

各機能の詳細・テスト証跡は所管サービスのTODOに記載。ここは画面の所在だけを示す。

- [x] 【完了 2026-10-07】Servicesページ（`features/services`）: OPT_INサービスの有効化・無効化。詳細: [project-service-implementation-todo.md](./project-service-implementation-todo.md)（[ADR-0100](../adr/0100-service-enablement-masks-effective-permissions-with-distinct-deny-reason.md)）
- [x] 【完了 2026-10-07】Environment作成・Build起動・Release作成フォーム（`features/environments`・`builds`・`releases`）。詳細: [application-execution-implementation-todo.md](./application-execution-implementation-todo.md) Phase 7
- [x] 【完了 2026-10-07】Storageのオブジェクト一覧・ダウンロード・アップロード・削除（`features/storage`、`lib/storage-s3.ts`。ConsoleがS3クライアントとして動作）。配信側は`deploy/images/web-console`が起動時に`config.json`を生成し、TraefikのS3 ingressルータ（`deploy/helm/traefik/dynamic/storage-s3-ingress-routers.yml`）を経由する。詳細: [storage-service-implementation-todo.md](./storage-service-implementation-todo.md)（[ADR-0101](../adr/0101-web-console-browses-buckets-as-an-s3-client-with-per-access-credentials.md)）

## Phase 15: Tenant Console — プロビジョニング進捗の反映（[ADR-0102](../adr/0102-provisioning-progress-ui-uses-get-as-truth-and-notifications-as-refetch-signal.md)、accepted）

進捗の正本は所有サービスの`Get`。通知は再取得の合図にとどめ、通知センターは進捗の知識を持たない。揮発イベント・Watch RPC・個人宛て通知は本Phaseの対象外。

- [x] 【完了 2026-10-12】`notification-bell`の`WatchNotifications`購読に、バックオフつきの再接続を入れる（現状はストリームが切れると次回マウントまでライブ更新が止まる）。再接続時に、購読側へ「再取得」の合図を出す
- [x] 【完了 2026-10-12、`lib/live-refetch.ts`のバス。ベルが`payload`をpublishし、画面側が`notificationKeys`で購読】通知の`payload`（`application_id`/`release_id`/`build_id`/`environment_id`）から、該当リソースのクエリをinvalidateする仕組み（通知センターのコンポーネントは汎用の`invalidateAll()`のまま。リソース画面側が必要なクエリを購読する）
- [x] 【完了 2026-10-12、`useLiveRefetch`。画面を開いた時・フォーカス復帰はreact-query標準】リソースの一覧・詳細画面（Environment・Build・Release・Bucket・Application・Job）の再取得契機（共通フックとして1か所に実装し、各画面が使う）: (1) 画面を開いた時、(2) 該当リソースの通知を受けた時、(3) ストリーム再接続時・タブのフォーカス復帰時、(4) 非終端状態の間のポーリング（1〜2秒から開始し、上限30〜60秒のバックオフ。作成・更新の直後に短い間隔で始める）。終端状態では(4)を止める
- [x] 画面ごとの適用（各リソースの非終端状態の定義を、共通フックへ渡す）:
  - [x] Build一覧（`features/builds`）: `Pending`/`Running`
  - [x] Release一覧（`features/releases`、詳細画面は無し）: `Pending`/`RollingOut`
  - [x] Bucket一覧（`features/storage`）: `Ready`が未成立（作成直後）。通知キーは`bucket_name`（Storage側の送信元は未実装、送信時にキー名を合わせる）
  - [x] Application一覧（`features/applications`、停止中は終端扱い）: `Ready`が未成立、`Degraded`
  - [x] 【対象外 2026-10-12】Environment（`features/environments`）: CRDが遅延生成でProject Serviceが返せないため、進捗表示の対象外（ADR-0102 3.1）。Namespaceの待ちは最初のリソース作成時の`UNAVAILABLE`再試行が担う
  - [x] Job一覧・詳細（`features/jobs`）: 一覧・詳細とも`useLiveRefetch`（`isJobPending`、通知キーは`job_id`）。実行履歴タブは`job-runs-tab.tsx`。
  - [x] 【完了 2026-11-23】Jobの作成・更新・削除（`features/jobs`）: 一覧の「Create job」ダイアログ（名前・表示名・成功したBuild・スケジュール・並行ポリシー・command/args/環境変数・Config・期限・再試行）、詳細の「Settings」タブ（`UpdateJob`はetag付き・`settings.*`の更新マスク、`resources`は対象外で現状維持）、削除は表示名の入力確認。フォーム変換は`job-form.ts`、テストは`job-manage.test.tsx`。未確認: dev serverでの目視、実クラスタでの通し確認、`resources`（CPU/メモリ）の編集UI。
- [x] 【完了 2026-10-12】 上記の振る舞いのコンポーネントテスト（通知受信→再取得、ストリーム切断→再接続→再取得、終端状態でポーリング停止、フォーカス復帰で再取得）
- [ ] Playwright E2E: Release作成→終端通知でUIが「完了」に更新されることを、実サービス越しに確認。**保留（2026-10-12）**: 現行の`web/e2e`ハーネスはIAM Admin構成（Postgres/Redis/Hydra）だけで、Releaseを終端にするorchestrator・Flagger・k8sを含まない。実クラスタ側のE2E基盤（`make dev FEATURES=application`）に載せる形での拡張が要る。再取得の振る舞いはコンポーネントテストで固定済み
- [ ] 数秒のポーリングで体験が足りない箇所があれば、Watch RPC（最初の候補はビルドログの追従）または揮発イベントを別ADRで検討する（本Phaseのスコープ外）

---

各フェーズ内のタスクは`tdd-workflow`のRED→GREEN→REFACTORサイクル（コンポーネントテスト/E2Eテストが対象）で1タスクずつ進める想定。Project/Application等の新サービスが実装され次第、Phase 3相当のfeatureモジュール追加タスクをこのリストに追記する（[web-console-design.md](../design/web-console-design.md) 10章）。
- [x] 【完了 2026-10-17】Environmentをサイドメニュー「Workloads」の独立ページ(`/environments`)に切り出し。一覧・作成・削除（ID入力確認）。作成フォームをApplicationsから移動。`NamespaceReady`相当の状態はProject ServiceのEnvironmentが返さない（遅延生成、ADR-0102 3.1）ため一覧に出していない。環境選択の画面間共有（スイッチャー化）は未着手。
- [x] 【完了 2026-10-17】ServiceAccountのWorkload Identity画面でFunctionにもBindingを作成できるようにした。「Workload kind」(Application/Function)の選択を追加し、Functionは`CreateWorkloadIdentityBindingRequest.function_id`で送る(`application_id`と排他)。subjectはIAMがサーバー側で組み立てる。
- [x] 【完了 2026-10-17】Environment選択の画面間共有。`CurrentProjectProvider`がenvironmentIdを保持（Project切替でクリア）、`useCurrentEnvironment`が一覧に対して解決（無効/未選択は先頭にフォールバック）、サイドバーに`EnvironmentSwitcher`。Applications/Functions/Builds/Releasesの個別ドロップダウンは廃止。
- [x] 【完了 2026-10-17】組織/プロジェクト/環境の選択が必要なページの明示。各ページの未選択表示は`lib/scope-required.tsx`の`ScopeRequired`に統一（サイドメニュー項目自体には表示を付けない）。組織未選択時は`ProjectSwitcher`が一覧を取得せず「Select an organization first」を表示（空の`organization_id`は所属全組織のProjectを返すサーバー仕様のため）。組織が未選択/切替になった時は保存済みProjectを破棄。Roles画面もProject未選択ではロール一覧を取得・表示しない。
- [x] 【完了 2026-10-19】サービス未有効のページ表示。OPT_INサービスのページ（Applications/Builds/Releases/Functions/Databases/Pub/Sub/Repositories/Buckets）は`features/services/service-gate.tsx`の`ServiceGate`で包み、Projectで未有効なら「未有効」の案内とServicesページ(`/services`)へのリンクを出す。`listEnabledServices`をServiceListと同じクエリキーで共有するため、有効化すると再読み込みなしで反映。取得失敗・Project未選択時はページをそのまま描画し、拒否の判断はサーバー（`FailedPrecondition`、ADR-0100）に委ねる。サイドメニューの項目自体には付けていない。

---

## レビュー由来の項目（2026-11-17 追加）

Product Experience ReviewとWeb Consoleのデザインレビューから、本書の範囲に当たる項目。正本は [`docs/todo/review-followup-implementation-todo.md`](review-followup-implementation-todo.md) で、状態はそちらで管理する。ここは索引で、本書の既存の項目は変更していない。

既存の記録との関係: Phase 13の「Project削除は `project_id` の再入力」はDES-22で見直す。Phase 15の「画面ごとの適用」（Applicationの `Degraded`）は、状態の判定がHEADの `application-status.tsx` に入っておらず、IMP-57で扱う。Phase 15の「ビルドログの追従」はIMP-67、「実サービス越しのPlaywright」はTST-15で扱う。

- **DES-22** Consoleの削除確認で入力させる値を決める
- **DES-23** ConsoleのUI規約（状態の色、行アクション、保存、時刻、Releasesタブ）を決める
- **IMP-53** Applicationの停止とDatabaseの停止に確認を挟む
- **IMP-54** 削除の確認で、消えるものを示し、入力を名前に統一する
- **IMP-55** 狭い幅でのはみ出しと、隠れるEnvironment表示を直す
- **IMP-56** 見出しの構造、画面遷移の通知、ページタイトル、自動検査のWCAG違反を直す
- **IMP-57** 状態の意味と色の対応を1か所に置き、Applicationの失敗を「準備中」と出さない
- **IMP-58** `LoadError` をエラーの種類で分ける
- **IMP-59** 行アクション、表内リンク、フォームダイアログ、ID・時刻のセルの型を足す
- **IMP-60** `DataTable` に件数、状態のフィルタ、詰めた行の高さ、作成時刻を足す
- **IMP-61** 障害調査の導線を直す（Application詳細、Builds、Releases）
- **IMP-62** ダッシュボードに「対応が必要なもの」を出す
- **IMP-63** ナビでEnvironment単位とProject単位を区別する
- **IMP-64** 設定の保存の型を揃え、Auto-activateの現在値を見せる
- **IMP-65** 通知・監査ログの一覧から、対象のリソースへ移動できるようにする
- **IMP-66** 空状態に主アクションを置き、チェックリストと数量の表示を直す
- **IMP-67** ログ画面に期間・Podの選択・追従・ダウンロードを足す
- **TST-14** ConsoleのCIの検査範囲を広げる（axe、ビジュアル、状態のFixture）
- **TST-15** 実バックエンドで、未検証の利用者シナリオを確かめる（CLI・Console）
