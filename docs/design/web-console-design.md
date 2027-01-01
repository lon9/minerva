# Web Console 設計

## 1. スコープ方針

- [control-plane-architecture.md](../architecture/control-plane-architecture.md) 2章で定義された Client Layer（CLI / SDK / Web Console）のうち、Web Console（ブラウザ向け管理画面）の設計を扱う。
- **想定利用者（[ADR-0016](../adr/0016-oss-public-cloud-positioning-web-console.md)）**: minervaはオンプレミス基盤上に「パブリッククラウド」を構築するためのOSSとして配布される。単一組織が運用する内製ツールではないため、Web Consoleを使うのは以下2つの異なる層になる。
  - **Platform Operator**: minervaを自分のオンプレミス基盤にデプロイし、そのインスタンス自体を運用する人（IdP設定、クォータ/課金ポリシー、ノード/クラスタ容量、ブランディング等）
  - **Tenant User**: Operatorが構築したインスタンス上でProjectを作り、実際にアプリケーションを動かす人
- **本ドキュメントは Tenant Console（Tenant User向けアプリ）の設計を扱う。** [ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md)の決定により、Platform Operator向けのアプリ（Operator Console）は別デプロイ物として分離した。理由は、2層のIA（情報設計）が根本的に異なること（Project配下の木構造 vs インスタンス全体の木構造）、Operator操作のブラスト半径がインスタンス全体に及ぶため公開範囲を独立制御したいこと、Operator向けバックエンドの成熟度がTenant向けと大きく異なることの3点。デザインシステム・i18n基盤・Connect-RPC生成クライアント・認証処理は両アプリの共有パッケージ（7章）にまとめ、コードの重複は避ける。
- Phase1時点でバックエンドは [iam-service-design.md](./iam-service-design.md) の IAM Admin/Authz のみ実装済みであり、Project/Application/Build等の他サービスは未実装。そのため **Phase1のTenant Consoleが対象とする画面はIAM Admin APIで提供可能な範囲（ログイン、自分のプロファイル確認、ServiceAccount/Group/Role/RoleBindingの管理）に限定する**。Operator Console側の画面は対応するバックエンド（Platform Operator機能、[iam-service-design.md](./iam-service-design.md) 10章）が未設計のため、Phase1では着手しない。
- Project/Application等の画面は、対応するバックエンドサービスの実装が進み次第、追加のPhaseとして拡張する。本ドキュメントのディレクトリ構成・ルーティング設計（7章）はその拡張を前提にしたfeatureモジュール単位の構造にする。

## 2. 全体構成

```
┌───────────────────────────────┐
│ Browser: Web Console (React SPA) │
└───────────────┬───────────────┘
                │ HTTPS (Connect Protocol, 4章)
┌───────────────▼───────────────┐
│ Edge Layer: Traefik            │
│  - TLS終端 / ForwardAuth(IAM Authz) │
└───────────────┬───────────────┘
                │ Connect/gRPC (mTLS想定, 未決定)
┌───────────────▼───────────────┐
│ Control Plane Services (Go)    │
│  IAM Admin / IAM Authz / ...   │
└─────────────────────────────────┘
```

- 通常のAPI呼び出し（データ取得・更新）はSPAからConnect Protocol経由でGatewayへ直接行う。SPAの静的アセット自体も同じTraefikの同一オリジンから配信する（4.1章）。
- ログイン（[iam-service-design.md](./iam-service-design.md) 7章）はAPI呼び出しではなく、ブラウザのフルページ遷移によるOAuth2 Authorization Code + PKCEフローであり、Hydra・IAM AdminのHTTPログインサーフェスへリダイレクトする。5章で詳細を扱う。

## 3. 技術選定

| 項目 | 選定 | 理由 |
|---|---|---|
| 言語 | TypeScript | protoから生成する型付きクライアントとの親和性、Goバックエンドチームにも馴染みやすい静的型付け |
| フレームワーク | React + Vite | SSR不要（認証必須の管理コンソールでSEO要件がない、1章）なため、Next.js等のSSRフレームワークは過剰。Viteによる素のSPA構成でYAGNIを優先 |
| ルーティング | React Router | SPA構成での事実上の標準。feature単位のルート分割が容易 |
| サーバ状態管理 | TanStack Query | API呼び出しのキャッシュ・再検証・ローディング状態管理を自前実装しない |
| APIクライアント生成 | Connect-RPC (`@connectrpc/connect-web`) | 4章で詳細。bufで生成しprotoの変更に自動追従 |
| スタイリング | Tailwind CSS + Radix UI primitives + Shadcn/ui | OSS公開時のアクセシビリティ品質・コントリビューションのしやすさを重視し、ヘッドレスコンポーネント（Radix UI）に自前のTailwindスタイルを載せる構成に決定（[ADR-0016](../adr/0016-oss-public-cloud-positioning-web-console.md)）。その具体的な実装としてShadcn/ui（コピー型、npm依存ではなくソースをリポジトリにコピーして保持）を採用し、`web/packages/ui`としてTenant Console/Operator Console間で共有する（[ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md)） |
| i18n | react-i18next | OSSとして不特定多数の地域の運用者・利用者に配布される前提のため、Phase1から`t()`ラッパー経由の文字列管理を必須にする（翻訳リソース自体は英語のみで開始可、[ADR-0016](../adr/0016-oss-public-cloud-positioning-web-console.md)） |
| ブランディング設定 | 配信コンテナのランタイム設定注入 | プロダクト名・ロゴ・サポートリンク等はビルド時埋め込みにせず、コンテナ起動時に注入する。運用者が公式配布物（Dockerイメージ/Helm chart）をそのまま使いながらブランディングを変更できるようにするため（[ADR-0016](../adr/0016-oss-public-cloud-positioning-web-console.md)、11章） |
| 認証 | 自前実装（OAuth2 Authorization Code + PKCE、oidc-client-ts等の利用を検討） | 5〜6章 |

## 4. ブラウザ↔Gatewayの通信方式（Connect Protocol）

- **課題**: [control-plane-architecture.md](../architecture/control-plane-architecture.md) 4.1章でEdge GatewayにTraefikを採用しているが、TraefikにはEnvoyのような gRPC-Web ⇄ gRPC のネイティブ変換ミドルウェアがない。素のgRPC-Webをブラウザから使う場合、変換用プロキシを別途運用する必要が生じる。
- **決定**: 各Control Plane ServiceのGo実装は [`connectrpc.com/connect`](https://connectrpc.com/) でハンドラを実装する。Connectプロトコルは同一エンドポイントでgRPC / gRPC-Web / Connect（プレーンHTTP/JSON or HTTP/protobuf）の3プロトコルを自動判別して処理できるため、Traefik側は特別な変換ミドルウェアを挟まず、通常のHTTPリバースプロキシとして経路を通すだけでよい。
- ブラウザ側はbufで生成したTypeScriptクライアント（`@connectrpc/connect-web`）を用いる。既存の `buf.gen.yaml`（bufによるproto lint/breaking-change検知/コード生成の統一管理、[control-plane-architecture.md](../architecture/control-plane-architecture.md) 6章）にTypeScript向けplugin（`@bufbuild/protoc-gen-es` / `@connectrpc/protoc-gen-connect-es`）を追加し、CLI/SDK（Go）と同じprotoから生成する。サーバ側も `protoc-gen-connect-go` の追加が必要になる点は [ADR-0014](../adr/0014-connect-rpc-for-browser-api-access.md) に記載する。
- **却下した選択肢**:
  - **grpc-web + Envoyサイドカー**: 変換用に新規コンポーネント（Envoy）を追加運用する必要があり、Traefik採用時の「エッジを薄く保つ」方針（[control-plane-architecture.md](../architecture/control-plane-architecture.md) 4.1章）と逆行する。
  - **grpc-gateway経由のREST**: protoからREST APIを別途生成する構成は選択肢として存在するが、gRPC-Web相当のprotoベース型付けクライアントをTypeScript側にそのまま持ち込めるConnectの方が、フロントエンド側の型安全性・保守コストで優位。

### 4.1 配信オリジンとCORS/プリフライト

Connectクライアント（`@connectrpc/connect-web`）は全リクエストに `Connect-Protocol-Version` 等のカスタムヘッダを付与するため、**クロスオリジンで呼ぶ場合はブラウザのCORSプリフライト（`OPTIONS`）が必ず発生する**。一方、GatewayのForwardAuth実装（`services/iam/authz/forwardauth/handler.go`）は `Authorization: Bearer` が無いリクエストを一律401にする（fail-closed、[ADR-0012](../adr/0012-fail-closed-authz-with-node-agent-fallback.md)）。ブラウザはプリフライトに `Authorization` を付けないため、**素朴にクロスオリジン構成にすると全API呼び出しがプリフライト段階で401になり動作しない**。

- **決定（Phase1）**: Web Consoleの静的アセットとControl Plane APIを**同一オリジン**（Traefikの同一ホスト）で配信する。`/` 配下は静的ファイル、`/paas.<service>.v1.*`（Connectのプロシージャパス）配下はControl Plane Servicesへルーティングする。同一オリジンであればプリフライト自体が発生せず、ForwardAuthのfail-closed方針に一切例外を作らずに済む。
- **やむを得ずオリジンを分ける場合の必須要件**（将来CDN配信等に切り替える場合はこの3点をセットで満たすこと。満たさないまま分離してはならない）:
  1. Traefik側でAPIルートの `OPTIONS` をForwardAuthより手前で処理する（プリフライトはForwardAuthに通さない）。認証情報を含まないプリフライトのみを対象とし、実リクエストのfail-closedは維持する。
  2. CORS応答ヘッダで `Authorization` / `Connect-Protocol-Version` / `Connect-Timeout-Ms` / `Content-Type` の許可と、`Grpc-Status` / `Grpc-Message` の `Access-Control-Expose-Headers` 公開を行う。
  3. Hydraのトークンエンドポイントは5章の通りブラウザから直接POSTするため、Hydra側（`deploy/dev/compose/hydra/hydra.yml` の `serve.public.cors`）でもWeb Consoleのオリジンを許可する。

## 5. 認証フロー（Authorization Code + PKCE）

Web ConsoleはHydraに対する **public OAuth2 client**（client_secretを持たない、PKCE必須）として登録する。

0. 未認証状態でのアクセス（初回アクセス、または6章のメモリ内保持トークンがリロード等で失われた状態）を検知したら、以下の**4つ**を `sessionStorage` に一時保存する。`/oauth2/auth` へのフルページ遷移でSPA自体が一度破棄されるため、これらはメモリ変数ではなく `sessionStorage`（同一タブでのページ遷移をまたいで残る）に置く必要がある（6章参照。これはaccess/refresh tokenの永続化とは別軸の話であり、[ADR-0015](../adr/0015-spa-token-storage-without-bff.md)の対象外）。

   | キー | 用途 |
   |---|---|
   | `code_verifier` | PKCE。トークンエンドポイントで `code_challenge` との対応を証明する |
   | `state` | 認可レスポンスがこのタブで開始したリクエストへの応答であることの照合（CSRF/リクエスト取り違え対策）。暗号論的乱数で生成し、コールバックで**完全一致しなければ処理を中止**する |
   | `nonce` | 発行されたIDトークンがこの認可リクエストに紐づくことの照合（IDトークンのリプレイ対策）。同じく乱数で生成し、IDトークンの `nonce` クレームと照合する |
   | 元のパス | 例: `/iam/groups`。ログイン後の復帰先。オープンリダイレクト防止のため、復帰時に**自アプリ内の相対パスであることを検証**する |

1. `/login` がHydraの `/oauth2/auth` エンドポイントへフルページリダイレクトする（`code_challenge` はPKCEで生成し、`state`・`nonce` もクエリに載せる）。
2. Hydraがlogin_challengeを発行 → [iam-service-design.md](./iam-service-design.md) 7章の IAM Admin ログインプロバイダ（`GET /iam/login`）にリダイレクトされ、Googleへの認可コードフローを経てJITプロビジョニング/既存User解決が行われる。
3. Hydraがconsent_challengeを処理（Phase1はファーストパーティクライアントのみのため同意画面はスキップ）した後、Web Consoleの `redirect_uri`（例: `/auth/callback`）へ認可コードを付けてリダイレクトする。
4. Web Consoleが `/auth/callback` で、まず受け取った `state` を `sessionStorage` の値と照合する（不一致・欠落なら認可コードを交換せずエラー画面へ）。一致した場合のみ、認可コードと `code_verifier` をHydraのトークンエンドポイントに直接POSTし、access token / refresh token / ID tokenを取得する。IDトークンは**Hydraの公開JWKSで署名を検証し、`iss` / `aud`（自クライアントID） / `exp` / `nonce` を検証**したうえでユーザー表示情報として使う（認可判断には使わない。認可は常にサーバ側の `CheckPermission`。9章）。取得直後に `sessionStorage` の4項目をすべて削除し、検証済みの元のパスへ遷移する（`history.replaceState`等でURL上に認可コードを残さない）。
5. 以降のAPI呼び出しは `Authorization: Bearer <access_token>` ヘッダを付与してConnect Protocol経由でGatewayへ送る。GatewayのForwardAuth（IAM Authz）がJWTを検証する（[iam-service-design.md](./iam-service-design.md) 3章）。

### 5.1 ログアウト

トークンをメモリから捨てるだけでは**ログアウトにならない**。Hydra側のログインセッションが残っているため、直後に再度 `/oauth2/auth` へ行けば無言で再認可され、共有端末では前のユーザーのセッションが継続してしまう。そのためログアウトは以下を行う。

1. メモリ上のaccess/refresh tokenを破棄し、TanStack Queryのキャッシュをクリアする（他ユーザーに前ユーザーのデータが見えないようにする）。
2. Hydraのrevocationエンドポイント（`/oauth2/revoke`）でrefresh tokenを失効させる。
3. HydraのRP-Initiated Logout（`/oauth2/sessions/logout`、`id_token_hint` に保持中のIDトークンを付与）へフルページ遷移し、Hydra側セッションを終了させる。

なお、access token（JWT）は失効させても`exp`まで検証を通り続ける（[iam-service-design.md](./iam-service-design.md) 3章の既知のトレードオフ）。ログアウトはあくまでブラウザ側の状態とHydraセッションを断つ操作であり、発行済みaccess tokenの即時無効化ではない点をUI文言でも誤解させないようにする。

### 5.2 access tokenの更新（リフレッシュ）

`deploy/dev/compose/hydra/hydra.yml` の設定は access token 10分 / refresh token 24時間であり、管理コンソールをタブに開きっぱなしにする使い方では**access tokenの期限切れは例外ではなく通常運用**として必ず起きる。以下の方針とする。

- 更新処理はConnectの**インターセプタに一箇所だけ実装**する。各画面・各featureがリフレッシュを意識しない構造にする（feature数が増えても重複しない。7章の方針と同じ理由）。
- 発火条件は「トークンの `exp` が近い場合の事前更新」を基本とし、`unauthenticated`（HTTP 401相当）応答を受けた場合のフォールバック再試行を1回だけ許す。再試行は同一リクエストにつき1回に限定し、リフレッシュ失敗時は再ログイン（5章のフロー）へ誘導する。
- 画面初期表示では複数RPCが並列に飛ぶため、**リフレッシュはsingle-flight（進行中のリフレッシュがあれば後続はその結果を待つ）** とし、refresh tokenの多重使用を避ける。Hydraでrefresh tokenのrotationを有効にした場合、多重使用は再利用検知による一括失効を招きうる。
- refresh tokenもメモリ内保持であり（6章）、リロードで失われる。リロード後は5章の認可フロー再実行に戻る。

## 6. トークンの保持方針

| 案 | 概要 | 備考 |
|---|---|---|
| **A: メモリ内保持（採用）** | access/refresh tokenをJSのメモリ変数にのみ保持。ページリロードで消え、リフレッシュトークンによるサイレント再認証もリロード時は行わない（再ログインへ誘導） | 追加コンポーネント不要 |
| B: BFFパターン | サーバサイドコンポーネントがトークン交換・保持を代行し、ブラウザにはhttpOnly cookieのセッションのみ渡す | XSS耐性は高いが新規コンポーネントの運用コストが増える |

**決定: A（メモリ内保持）**。

- IAM Admin/Authzの設計は既にbearerトークン + 短命TTL（5〜15分、[iam-service-design.md](./iam-service-design.md) 3章）+ fail-closedを前提にしている。BFFを追加すると、新規コンポーネントの運用コストに加え、Web Console独自のセッション状態とHydraのトークン状態という二重の認証状態管理が発生する。
- Phase1はYAGNIでシンプルさを優先し、既存方針（access token TTLを短く保つ）でXSSによるトークン露出窓を限定する。localStorage/sessionStorageへの永続化は行わない（XSS時に永続窃取されるリスクを避けるため）。
- **既知のトレードオフ**: メモリ内保持のみのため、ページリロードのたびに再ログイン（Hydra側にセッションがあれば透過的に再認可されるため、体感上は一瞬のリダイレクトで済む想定）が発生する。XSSに対する完全な防御にはならない（BFF/httpOnly cookie案ほど強固ではない）。将来XSSリスクが許容できないと判断された場合はBFF化を再検討し、ADRとして記録する。
- **本方針の対象範囲**: ここで「永続化しない」と決めているのはaccess/refresh token（bearer権限を持つ認証情報）に限る。5章の`code_verifier`・元のパスのような、単発のログイン往復でのみ有効で権限を持たない値まで一律にメモリ限定にすると、フルページ遷移をまたぐ認証フロー自体が成立しない。これらは`sessionStorage`に一時保存し、コールバック処理完了直後に削除する（タブを閉じれば消え、他タブとも共有されない）。

## 7. ディレクトリ構成

[ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md)の決定により、Tenant Console（本ドキュメントの対象）とOperator Console（別途設計）は別アプリとして分割し、共有パッケージを`web/packages/`にまとめる。

```
/web/
  console/                  # Tenant Console（本ドキュメントの対象）
    src/
      app/
        shell/              # AppShell（左ナビ, Projectスイッチャー等の横断UI。7.2章）
        router.tsx          # ルーティング定義（feature単位でlazy import、7.1章）
        providers.tsx       # QueryClient, Authコンテキスト等
      features/
        auth/              # /login, /auth/callback のハンドリング
        iam/               # service-accounts, groups, roles, role-bindings 画面
    vite.config.ts
    package.json
  operator-console/          # Operator Console。Tenant Consoleと同じシェル・デザインシステムで実装済み
                              # （シェル部品は packages/shell を共有）
  packages/                  # Tenant Console/Operator Console間の共有パッケージ
    ui/                      # Shadcn/uiコンポーネント（Radix UI + Tailwind CSS上に構築、3章）
    api-client/              # buf生成コード（@connectrpc/connect-web）+ Connectクライアントファクトリ
    auth/                    # PKCEフロー・トークンストア等の認証処理（5〜6章）
    i18n/                    # react-i18nextラッパー
```

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 6章のリポジトリ構成に `/web`（Tenant Console/Operator Console/共有パッケージを含む）を追加する（Client Layerの実体）。

### 7.1 ルート単位の遅延ロード

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 3章の通り、Control Plane ServicesはIAM/Project/Application/Build/Release/Orchestrator/Routing/Config/Metering/Audit/Notificationの11サービスまで拡張される想定であり、`features/`配下も将来同数規模まで増える。全featureを1つのバンドルに含めると、サービスが増えるたびに初期ロードが線形に悪化する。そのため**ルーティングは最初からfeature単位の`React.lazy` + dynamic importで遅延ロードする**構造にしておく（Phase1のfeatureが`iam`のみの段階でも、この構造自体は先に作る）。ユーザーは実際に開いた画面のfeatureのコードだけをダウンロードすればよい。

### 7.2 アプリシェル（横断ナビゲーション）

スコープ（Organization/Project/Environment）は**URLパスが唯一の真実**とする（[ADR-0124](../adr/0124-web-console-url-scoped-routing-and-vercel-style-ux.md)。実装計画は[web-console-ux-renewal-plan.md](./web-console-ux-renewal-plan.md)）。個々のfeatureが「現在のProject」を独自に扱うと重複・不整合が生じるため、スコープの解決と横断UIは共通のAppShell（`app/shell/`）が担い、featureモジュールはShellの内側にルートを登録するだけにする。

- **トップバー**: Organization → Project → Environmentのパンくず兼スイッチャー、通知ベル、テーマ（light/dark/system）・言語切替、ユーザーメニュー。Environmentの切替は、現在のリソース種別の一覧（`/e/:newEnv/applications`等）へ遷移する。
- **左ナビ**: Compute / Data / Messaging / Access / Observability / Settings の6グループに折りたたみ式でまとめる（現行の約30項目のフラットな一覧は廃止）。`/e/:env`が無いルートではEnvironmentスコープの項目を無効表示にせず、Environment選択を促す。
- **コマンドパレット（⌘K）**: 画面遷移とリソース検索。
- **スコープ解決**: URLの`:org`/`:project`/`:env`を`<name>-<完全なID>`の末尾のIDで解決し、正規形でなければ`replace`する。権限なし・存在しないURLは専用の403/404画面を出し、そこからOrg/Projectを切り替えられる。`localStorage`は`/`のリダイレクト先の記憶にだけ使う。
- **モバイル幅**: 左ナビはドロワーにする。
- ルーター共通のSuspenseフォールバックとError BoundaryをShellに置く（7.1章の遅延ロードを維持）。

**Instance scope / Project scopeの分離方針の変更（[ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md)）**: [ADR-0016](../adr/0016-oss-public-cloud-positioning-web-console.md)は当初、単一AppShell内でInstance scope（Platform Operator向け）とProject scope（Tenant User向け）のナビゲーションを分離する方針だったが、この方針は撤回した。2つの利用者層のIA（Project配下の木構造 vs インスタンス全体の木構造）が根本的に異なること、Operator操作のブラスト半径がインスタンス全体に及ぶため公開範囲を独立制御したいことから、**Instance scope画面はTenant Consoleとは別のOperator Console（7章）として分離する**。そのため本AppShell（Tenant Console用）はProject scopeのナビゲーションのみを前提にしてよく、Instance scope用のプレースホルダやルートprefix予約は不要になった。

## 8. 画面構成

スコープはパス、状態（フィルタ・検索語・期間・ページ番号）はクエリで表す。詳細は**一覧 → 詳細 → タブ（子ルート）**の階層にし、長い作成フォームは`/new`、短いものはダイアログにする。破壊的操作は`settings`タブに集約する。URL設計の全体と根拠は[ADR-0124](../adr/0124-web-console-url-scoped-routing-and-vercel-style-ux.md)・[計画](./web-console-ux-renewal-plan.md)を正とし、ここでは構造だけを示す。

| パス | 内容 |
|---|---|
| `/login` `/auth/callback` `/logout` | 認証フロー（5章）。変更なし |
| `/` | 最後に使ったOrg/Projectへリダイレクト。記憶が無ければOrg/Project選択画面 |
| `/o/:org` | Organization概要（Project一覧）。`members` `settings`を子ルートに持つ |
| `/o/:org/p/:project` | Projectダッシュボード（Environment横断の状態一覧）。`environments`を子ルートに持つ |
| `/o/:org/p/:project/e/:env/...` | Environmentスコープ: applications / functions / databases / builds / releases / configs / git-credentials / custom-domains。詳細はタブを子ルートに持つ（例: `applications/:app/{releases,logs,metrics,settings}`） |
| `/o/:org/p/:project/storage/:bucket/*` | Storage（オブジェクトパスもURLに含める）。registry / pubsubも`e/:env`の外 |
| `/o/:org/p/:project/iam/{members,roles,service-accounts,groups,graph,access-requests}` | IAM管理。下記の権限選択UI方針はこのうちrolesに適用 |
| `/o/:org/p/:project/{audit,usage,notifications}` | 監査ログ・使用量・通知 |

旧URL（`/iam/service-accounts`等）のリダイレクトは作らない（pre-releaseの互換性ポリシー）。

`iam/`配下の各画面は [`iam_admin.proto`](../../proto/paas/iam/v1/iam_admin.proto) のRPCに1:1で対応する。

**権限選択UIの設計方針**: [iam-service-design.md](./iam-service-design.md) 9章の通り、`permission_key`は各サービスが `RegisterPermission` で登録していく累積カタログであり、将来的にサービス数の増加に伴い数百件規模になりうる。`iam/roles` のカスタムロール作成・編集画面は、フラットな一覧ではなく **登録元サービス（`RegisterPermissionRequest.service`）ごとにグルーピングし、検索・絞り込みができるパーミッションピッカー** を最初から前提とする。

## 9. 権限に応じたUI制御

「操作ボタンを見せる/隠す」ためにUI側でも権限を知る必要があるが、**Web Consoleから `IamAuthzService` を直接呼ぶ構成は採らない**。理由は2つある。

- **principalがリクエストパラメータであり、認証済み呼び出し元に固定されない**: [`iam_authz.proto`](../../proto/paas/iam/v1/iam_authz.proto) の `CheckPermission` / `CheckPermissions` / `ListEffectivePermissions` はいずれも `Principal` を引数に取る。これは「呼び出し元が信頼された内部サービスであり、ForwardAuthが検証したヘッダからprincipalを組み立てて渡す」という前提（[iam-service-design.md](./iam-service-design.md) 3章・6.3章）に立った契約である。この契約のままブラウザに公開すると、**任意の認証済みユーザーが他人の`principal_id`を指定して権限を照会でき**、特に `ListEffectivePermissions` は他principalの実効権限一覧をそのまま漏らす。
- **ホットパスを外部トラフィックに晒さない**: IAM AuthzをIAM Adminと別プロセスにしている意図は、外部依存を持つ低頻度の管理系が高頻度の認可ホットパスを塞がないようにすることである（[iam-service-design.md](./iam-service-design.md) 2章）。ブラウザからの直接呼び出しはこの分離の前提を崩す。

**決定**: UI用の権限取得は **IAM Admin側のRPCとして提供し、principalはForwardAuthヘッダ由来の呼び出し元自身に固定する**（呼び出し元が引数でprincipalを指定できないシグネチャにする）。IAM Adminは内部では `pkg/authz` 経由でNode Agent → IAM Authzを呼び、[iam-service-design.md](./iam-service-design.md) 6.3章の経路から外れない。

- 画面ごとに必要な`permission_key`はまとめて1回で問い合わせる（1ボタン1RPCにしない）。バッチの部分ヒットはNode AgentのL1キャッシュが扱える（[iam-service-design.md](./iam-service-design.md) 6.3章）ため、まとめても解決コストは増えない。
- 他principalの権限を表示する画面（RoleBindingの確認等）が必要になった場合は、`ListEffectivePermissions` をそのまま公開するのではなく、**閲覧側に相応の`permission_key`（IAM管理権限）を要求する別RPC**として明示的に設計する。
- このRPCは現時点の [`iam_admin.proto`](../../proto/paas/iam/v1/iam_admin.proto) に存在しないため、proto追加が必要（11章・[iam-implementation-todo.md](../todo/iam-implementation-todo.md) Phase 9）。**Phase1でこのRPCを実装しない場合は、権限によるボタンの出し分け自体を行わず、サーバ側が返す`permission_denied`をUIでエラー表示するだけに留める**（YAGNI側に倒す）。中途半端にブラウザから`IamAuthzService`を叩く構成だけは採らない。
- いずれの場合も、**実際の防御は常にサーバ側**（各Control Plane Service → IAM Authz）が行う前提を崩さない。UI側の権限情報は表示制御のためのヒントに過ぎず、これをもってサーバ側チェックを省略しない。

## 10. 今後のフェーズ拡張

Project/Application/Build/Release/Routing/Config等のバックエンドサービスが実装され次第、`features/` 配下に同様のfeatureモジュールを追加する。ルーティング・ナビゲーションはfeatureモジュール単位で疎結合に追加できる構造を7章の時点から維持する。

## 11. 未決定・要検討事項

- ~~認証部分を `oidc-client-ts` 等に寄せるか自前実装か~~: **決定済み・実装済み**。自前実装のPKCEと`jose`（ID tokenの署名・`iss`・`aud`・`exp`・`nonce`の検証）を採用した（`web/packages/auth`、[web-console-implementation-todo.md](../todo/web-console-implementation-todo.md) Phase 1）。トークンをメモリのみに保持する構成（6章、[ADR-0015](../adr/0015-spa-token-storage-without-bff.md)）に適合し、`oidc-client-ts`より簡潔なため
- ~~UI用権限取得RPC（9章）の最終形: IAM Adminに `permission_key` のバッチ判定を返すRPCを追加するか、Phase1は出し分け…~~: **解決済み**。2026-09-05に決定: RPCは追加せず、出し分けもしない（サーバ側の`permission_denied`をエラー表示するだけ。[web-console-implementation-todo.md](../todo/web-console-implementation-todo.md) Phase 4）
- ~~E2Eテスト戦略~~: **解決済み**。Playwright（`web/e2e`）で実装済み（Phase 6）
- ~~Web Consoleの配信コンポーネント: **同一オリジン配信という方針は4.1章で決定済み**。残る論点は実体の選定で、Traefik自体は静的ファイ…~~: **解決済み**。nginxの軽量コンテナで、未知パスを`index.html`へフォールバックさせる設定を実装済み（`deploy/images/web-console/nginx.conf`、Phase 5）
- ~~ランタイム設定注入（[ADR-0016](../adr/0016-oss-public-cloud-positioning-web-console.md)、3…~~: **解決済み**。起動時に`config.json`を生成してSPAがfetchする方式を実装済み（Phase 5）
- サービスメッシュ導入（[control-plane-architecture.md](../architecture/control-plane-architecture.md) 10章、未決定）に伴うGateway↔内部サービス間通信のmTLS化方針。決定してもConnect Protocolの採用（4章）自体には影響しない
- **サービス横断の集約表示層（BFF/GraphQL等）の要否**: Phase1時点はIAM単体のため、ブラウザから各サービスへ直接呼び出す現方式（[ADR-0014](../adr/0014-connect-rpc-for-browser-api-access.md)）のままYAGNIとする。ただし、Project概要画面のようにApplication/Build/Release/Routing等の状態を1画面に集約する必要が出た場合は再検討する。**再検討のトリガー**: (a) 1画面で3サービス以上への並列呼び出しが常態化する、(b) 高レイテンシ環境での体感速度が問題として顕在化する、のいずれか
- **モノレポ/マイクロフロントエンド分割の要否**: Phase1〜当面は単一チーム・単一SPA（`/web/console`）を前提とする。フロントエンド開発を複数チームが独立に担当するようになった場合にのみ、feature単位でのマイクロフロントエンド分割を再検討する
- **Operator Consoleの画面設計**（7章・7.2章、[ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md)）: Operator Consoleは実装済みで、2026-10-23のUI/UX刷新（[web-console-ux-renewal-plan.md](./web-console-ux-renewal-plan.md) Phase 6）でTenant Consoleと同じシェル（トップバー・グループ化ナビ・⌘K・ドロワー）とDataTable＋ダイアログ＋Toast＋i18nの型に揃えた。Operatorにはスコープ階層が無く、ルートはフラット（`/access-requests`、`/operators`、`/trusted-system-services`、`/identity-providers`、`/services/graph`、`/project-deletions[/:projectId]`、`/orphaned-resources`、`/custom-domains`、`/databases`、`/usage`、`/notifications`、`/audit`）。クォータ/課金ポリシー、ノード/クラスタ容量等の画面は、対応するバックエンドの実装後に着手する
- **Tenant Console側のアクセス申請承認画面**（[iam-service-design.md](./iam-service-design.md) 10.5章）: OperatorがTenant Projectへのアクセスを申請し、Project Ownerが承認/却下する画面。`project_access_requests`のRPCが未設計のため、バックエンド確定後に着手する
- ~~**Organization導入時期の前倒し要否**（[ADR-0004](./adr/0004-flat-user-project-no-organiza…~~: **解決済み**。[ADR-0021](../adr/0021-organization-as-separate-service.md)・[ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md)でOrganization Serviceとして導入が決まっている
