# IAM Service 設計

実装TODO（進捗の正本）: [iam-implementation-todo](../todo/iam-implementation-todo.md)

[control-plane-architecture.md](../architecture/control-plane-architecture.md) で定義した IAM Service（ユーザー/ServiceAccount、RBAC、トークン発行・検証）の詳細設計。Phase1「認証が通しで動く」を実現するための設計方針をまとめる。

## 1. スコープ方針

| 階層 | Phase1での扱い |
|---|---|
| Organization | **作らない**。フラットな User → Project 構造とする。請求統合が必要になる Phase5 あたりで後付けする |
| Project | RBACの唯一のスコープ。すべての RoleBinding は Project 単位 |
| Environment | 権限スコープなし。Project の権限がそのまま Environment にも及ぶ |

このスコープ方針は**Tenant向け**のRBAC（4章のビットマスクRBAC）にのみ適用される。minervaインスタンス自体を運用するPlatform Operatorの権限は、[ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md)の決定により本表・本章のRBACエンジンには一切統合せず、独立した仕組みとして10章で扱う。

Organization復活時（Phase5）の既存Project/RoleBindingへの移行設計は、意図的に未着手のまま保留する。Organizationの要件（課金統合の具体的な形）自体がまだ確定しておらず、現時点で移行設計を先取りしても前提から崩れる可能性が高い（YAGNI）。Phase5着手時に改めて検討する。

### Project作成

- 認証済みユーザーであれば誰でも Project を作成できる（Organization membership 等の事前条件なし）
- 作成者には作成と同時に、そのProjectに対する Strategos ロールの RoleBinding が自動付与される

## 2. サービス構成（プロセス分離）

IAM は当初1プロセスとして構想していたが、認可チェック（`CheckPermission`）は**全サービスのgRPCインターセプタから高頻度に呼ばれるホットパス**であり、User/Role管理などの低頻度な管理系操作とは可用性・スケーラビリティ要件が大きく異なる。そのため実装は2プロセスに分離する（呼称は本ドキュメント内の便宜上のもので、実際のDeployment名は実装時に確定）。

| プロセス | 責務 | 特性 |
|---|---|---|
| **IAM Admin** | User/ServiceAccount/Group/Role/RoleBindingのCRUD、パーミッションカタログへの登録API、Hydra login/consent providerのHTTPエンドポイント（7章） | 低頻度・書き込み中心。Hydra Admin API・Google OAuthなど外部依存を持つ |
| **IAM Authz** | `CheckPermission`系のgRPCに加え、GatewayのForwardAuthから呼ばれるJWT検証用HTTPエンドポイントを提供する薄いサービス（3章・6章） | 高頻度・読み取り専用。全サービスおよびGatewayから叩かれるため独立にスケールし、IAM Adminの障害やレイテンシに引きずられないようにする |
| **IAM Authz Node Agent** | `IamAuthzService`と同一インターフェースを、ノードローカルのインメモリキャッシュ付きで提供するDaemonSet（6章） | 各K8sノードに1台常駐。ステートレスなキャッシングプロキシで、DB/Redisには直接アクセスせずIAM Authzのみを呼ぶ |

- IAM Admin/IAM Authzは同じPostgresスキーマ（IAMが所有）を参照する。ただし **IAM Authzは読み取り専用DBユーザーで接続し、書き込みは一切行わない**（キャッシュ再計算のためのSELECTのみ）
- IAM Admin/IAM Authzは同じRedisインスタンス（実効権限キャッシュ）にもアクセスするが、これは「IAM」という1つの境界づけられたコンテキストの内部実装詳細であり、**IAM以外のサービスがこのRedisに直接アクセスすることはない**（詳細は6章）
- IAM Authz Node AgentはDB/Redisいずれにも直接アクセスしない。IAM AuthzのgRPCクライアントとしてのみ振る舞う、最小権限のキャッシングプロキシ
- Traefikの`ForwardAuth`ミドルウェアが呼び出すJWT検証エンドポイントは**IAM Authz**に同居させる（IAM Adminではない）。理由: これはTraefikを通る全外部リクエストで毎回呼ばれるホットパスであり、`CheckPermission`と同じ特性を持つ。IAM Adminは低頻度・書き込み中心でHydra Admin API・Google OAuthという外部依存を抱えるプロセスであり、ここにForwardAuthを同居させるとログイン系の負荷や外部IdPの障害・レイテンシがプラットフォームへの**全アクセス**をブロックするカスケード障害の経路になってしまう。検証方式の詳細は3章

## 3. 認証（AuthN）: トークン管理

- トークンの発行・検証は **Ory Hydra**（OAuth2/OIDC Authorization Server）に委譲する
- Hydra はユーザーストアを持たないため、**IAM Admin** が login & consent provider として実装し、User/ServiceAccount の実体を管理する
- フロー:
  - **User**: Authorization Code (+PKCE) フローで IAM Admin の login provider に委譲 → Hydra がアクセストークン/リフレッシュトークン/IDトークンを発行
  - **ServiceAccount**: Client Credentials グラントで直接トークンを取得（CI/CD等の非対話的利用を想定）
- Gateway は Hydra の JWKS エンドポイントでトークンを検証する（これは認証=AuthNであり、6章の認可=AuthZチェックとは別の関心事）。検証方式の詳細は次項

### Gatewayでのアクセストークン検証（ForwardAuth）とaccess token戦略

- Hydraのaccess tokenは`opaque`（デフォルト）と`jwt`（自己完結型）のいずれかの戦略を選べるが、本設計では **`jwt`** を採用する
  - 採用理由: `opaque`の場合、検証にはHydra Admin APIの`introspect`エンドポイント呼び出しが必須になる。これは7章の通り「IAM AdminのPodラベルからのみ到達可能」に閉域化された特権APIであり、GatewayからここへNetworkPolicyを緩和して到達させる必要が生じる。`jwt`戦略であればGatewayは公開JWKSエンドポイントのみでステートレスに検証でき、Hydra Admin APIへの新たな到達経路を作らずに済む
  - ID Token（OIDC仕様上必須）は元々JWTだが、ここで対象にしているのはServiceAccountのClient Credentialsフローも含め、Gatewayが毎リクエスト検証するaccess tokenそのもの
- ForwardAuthの実装は**IAM Authz**のHTTPエンドポイントとして提供する（IAM Adminではない。理由は2章）。TraefikのForwardAuthミドルウェアはこのエンドポイントへHTTPで問い合わせ、200なら通し、それ以外は拒否する（401: トークンを検証できない、403: MCPクライアントのトークンがscopeの外、429: MCPクライアントのトークンが頻度の上限を超えた。[ADR-0162](../adr/0162-mcp-calls-are-rate-limited-per-user-and-client-in-forwardauth.md)）。停止した（利用者が削除した）MCPクライアントのトークンは403、停止の一覧が読めないときは503で拒否する（一覧はIAMのDBの`revoked_mcp_clients`を5秒キャッシュする。[ADR-0169](../adr/0169-removing-an-mcp-client-stops-the-agent.md)）。429のための回数は`iam:mcp_rate:{窓の秒数}:{principal_id}:{client_id}`としてValkeyに置き、Valkeyが応答しなければ通す
- 検証内容: 署名（JWKSに基づく）、`iss`、`aud`、`exp`。`alg`は許可リストで固定し、`alg: none`やアルゴリズム混同を防ぐ
- 検証成功時、ForwardAuthはJWTから`principal_type`（`user` / `service_account`）・`principal_id`（`users.id`または`service_accounts.id`のUUID）を抽出し、TraefikがこれをHTTPヘッダとして下流の内部サービスへ転送する。下流サービスはこのヘッダから[common.proto](../../proto/paas/iam/v1/common.proto)の`Principal`を組み立て、`CheckPermission`（`project_id`+`principal_type`+`principal_id`+`permission_key`）を呼ぶ
  - 下流サービスは生のJWTを再検証しない。JWT検証ロジックを持つのはGatewayのみとし、[control-plane-architecture.md](../architecture/control-plane-architecture.md) 4.1章の「Gatewayの責務はAuthNに限定する」という方針を保つ
  - **信頼境界の前提**: 下流の内部サービスはGateway経由以外の経路から到達できないこと（NetworkPolicyによる制限。クラスタ内mTLSは未導入）が前提。Traefikはクライアントが直接送ってきた`X-Minerva-Principal-*`等のヘッダを必ず上書き・除去してからForwardAuthの結果を載せる実装にし、ヘッダ偽装によるなりすましを防ぐ
- **JWTに含めるclaim**: `principal_type` / `principal_id`（+`iss`/`aud`/`exp`/`iat`/`jti`等の標準claim）のみ
  - `project_id`を含めない: RoleBindingはProjectスコープだが、1つのPrincipalが複数Projectに跨って権限を持ちうるため、どのProjectに対する操作かはリクエスト側のパラメータが決めるものであり、トークンに固定すべきではない
  - 解決済み権限（`permission_key`等）を含めない: 9章の方針（内部表現・解決済み権限をIAM境界の外に漏らさない）に加え、RoleBinding変更時にトークンが失効するまで古い権限が有効になり続ける陳腐化を避けるため。認可は常に`CheckPermission`への都度問い合わせに一本化し、JWTにはidentityのみを載せる。**この原則の対象は、テナントのRBAC（`permission_key`によるProject単位の認可）である**。Platform Operatorであること・信頼済みシステムサービスであることは、RBACとは別のプラットフォームレベルの地位（ADR-0017）であり、[ADR-0049](../adr/0049-platform-status-via-access-token-claims.md)でtoken hookが`ext.is_operator`・`ext.trusted_system_service`・`ext.service_name`として発行時にトークンへ載せる（ADR-0049の実装が完了するまでは、従来どおり`IsOperator`/`IsTrustedSystemService`のRPCで問い合わせる）
  - `principal_type`は省略不可: UUIDはテーブルをまたいで自己記述的ではなく、Hydraの`sub`はClient Credentialsグラント時デフォルトでclient_id（`service_accounts.hydra_client_id`）になり`service_accounts.id`と一致する保証がない。IAM AdminのHydra token hookで`principal_type`・`principal_id`（内部UUID）を明示的に注入する
  - `email`はUserの表示用途以外では不要（`users.email`は5章の通り認証・紐付けに使わない）のため、Phase1では含めない。必要になった時点でtoken hookに追加すればよい（YAGNI）
- **既知のトレードオフ: 即時失効ができない**。JWTは自己完結型のためGatewayはHydra側の状態を都度確認しない。ServiceAccountの`client_secret`漏洩やUserの緊急停止時、Hydra側でOAuth2 Clientを無効化しても、発行済みのaccess tokenはTTLが切れるまで有効であり続ける
  - 対策として**access token TTLを短く設定する（目安5〜15分）**。これは前項のrefresh tokenのTTL短縮とは別軸の設定であり、両方を意識的に短くする。refresh tokenのTTLは「新しいaccess tokenを発行し続けられる期間」の上限であって、既に発行済みのaccess token自体の失効を早めるものではないため
  - 「露出窓はTTL分だけ残る」というトレードオフは明示的に受け入れる。6.5章のL1キャッシュTTLと同種の考え方（即時性より単純さを優先し、遅延の上限を小さく抑える）
  - AuthZ側（権限の失効）はこのトレードオフの対象外。RoleBinding変更は引き続き6.5章の通りRedisで即時無効化される。「ログイン・トークン自体を止める」話と「権限を止める」話は別軸として扱う
- **fail-closed**: ForwardAuth自体（＝IAM Authz）が到達不能な場合、Traefikは全リクエストを拒否する（fail-closed）。6.6章のCheckPermission障害時の原則をAuthN側にも適用したもの
- IAM AuthzがForwardAuthを兼ねることで、プラットフォームへの全外部アクセスがIAM Authzの可用性に依存するようになる。fail-closedを維持する以上これは意図したトレードオフ（可用性よりセキュリティを優先）だが、IAM Authzの冗長化・スケーリング要件が実質的に上がる点は運用上認識しておく

### 外部IdPアカウントが削除・無効化された場合の扱い

- IAM Adminは能動的な検知を行わない（Phase1ではYAGNI）。パスワードを自前で保持せず都度外部IdPに認証を委譲する設計上、外部IdP側でアカウントが削除されれば次回ログイン試行時に認可画面自体を通過できなくなり、新規トークン発行は自然に止まる
- ただし既発行のrefresh tokenはHydraが独自にTTL管理しているため、外部IdP側のアカウント削除後もTTLが切れるまでは minervaへのアクセスが継続する。この露出窓はrefresh tokenのTTLを短めに設定することで限定的に抑える方針とし、能動的な失効の仕組み（個人のGoogleアカウントはAdmin SDK対象外のため、リフレッシュ時にGoogleのtokeninfoエンドポイントで都度検証する等）は導入しない

### 利用者の無効化と権限の取り消し（ADR-0139）

退職・アカウント侵害のときにアクセスを止める手順と、保証する遅れ。

- **保証する遅れの上限は10分**（アクセストークンの寿命、`ttl.accessToken`）。取り消しリストと毎回照会は入れない（ADR-0012のローカル検証を保つ）。
- **無効化**: IAMのprincipalに無効化フラグを置く。ログイン（device flow・OIDC）、refresh token交換、`CheckPermission` がこのフラグで拒否する。無効化の操作はそのprincipalのrefresh tokenをHydraで失効させる（24時間のrefreshで復活させない）。
- **Organization除外**: 除外と同時に、そのOrganization配下のProject・Organization scopeのRoleBindingを削除する。トークンは最大10分残るが、権限はAuthzから即座に消える。
- **信頼済みSA・Operator**: 同じ10分の保証値に含める。
- 手順（操作の順序と確認方法）は `docs/guides/RUNBOOK.md` に書く（実装と同時、IMP-71）。

### ユーザー本人確認: 外部IdP連携（まず Google）

- IAM Admin はパスワードを自前で保持しない。User本人確認は外部IdPへ委譲する（Phase1は **Google** のみ対応、将来的に他プロバイダを追加可能な形にする）
- フロー:
  1. Hydra が login challenge を発行 → IAM Admin（login provider）が challenge を受け取る
  2. IAM Admin は Google の Authorization Code (+PKCE) フローへリダイレクト
  3. Google からのコールバックで ID トークンを検証し、`sub`（provider_subject）と `email` を取得
  4. `user_external_identities` を `provider` + `provider_subject` で検索
     - 既存Userが見つかった場合 → そのUserとして Hydra の login challenge を accept
     - 見つからない場合 → **JITプロビジョニング**でUserレコードを新規作成し、`user_external_identities` に紐付けを作成してから accept
  5. 初回のみ Hydra の consent challenge を表示
- Google の OAuth Client ID / Secret はソースコードに埋め込まず環境変数・シークレットマネージャで管理する

### 外部IdPプロバイダの拡張方式（ADR-0120）

- ログインIdPは種類（`type`）ごとのアダプタで実装する。`oidc`（issuerのdiscoveryでendpointとJWKSを解決する汎用アダプタ。Authorization Code＋PKCE＋`nonce`、ID Tokenの署名・`iss`・`aud`・`exp`・`nonce`を検証）と`github`（OIDCではなく、`/user`の数値idを`subject`、`/user/emails`のprimaryかつverifiedなメールのみ採用）。Googleは`oidc`の1エントリとして扱う
- どのIdPを提供するかは`identity_providers`テーブル（DB）で管理する。Operatorが運用中に追加・無効化できる。環境変数`IAM_ADMIN_LOGIN_PROVIDERS`（JSON）は起動時にDBへupsertされ（`source=config`）、最初のOperatorがログインするための入口になる
  ```sql
  identity_providers (
    id TEXT PRIMARY KEY,            -- 'google', 'github', 'corp-sso' 等。user_external_identities.providerと一致
    type TEXT,                      -- 'oidc' | 'github'
    display_name TEXT,              -- ログインボタン等UI表示用
    issuer TEXT, base_url TEXT,     -- oidc: issuer / github: GitHub Enterprise Serverのbase URL（任意）
    client_id TEXT, scopes TEXT[],
    enabled BOOLEAN,
    source TEXT,                    -- 'config'（起動時seed。無効化のみ可）| 'api'（Operator API）
    secret_ref TEXT,                -- source=config: env:NAME / file:/path の参照のみ
    secret_ciphertext BYTEA, secret_nonce BYTEA, secret_key_id TEXT,  -- source=api: AES-256-GCM暗号文
    created_at TIMESTAMPTZ, updated_at TIMESTAMPTZ
  )
  ```
- client secretは平文でDBに置かない。`source=config`は参照を保存して起動時に解決し、`source=api`はマスター鍵（`IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF`、複数世代）でアプリ層暗号化して保存する。暗号文はAPIから返さない
- `/iam/login?provider=<id>`で選択する。省略時は有効なプロバイダが1つならそれを使い、複数ならIAM Adminが選択画面を返す。`GET /iam/login/providers`は有効なプロバイダの一覧（secretを含まない）を返す
- `state`・`nonce`・PKCE verifierはランダム値で、provider idとlogin_challengeと共にAES-GCMで封印した短命クッキー（`iam_login_state`、HttpOnly・SameSite=Lax）に保存し、callbackで`state`と照合する（ブラウザへの束縛とmix-up対策）
- discoveryは`https`のみ・プライベートアドレス宛を拒否（SSRF対策。接続時の解決済みIPで検査）。`IAM_ADMIN_LOGIN_ALLOW_INSECURE_IDP=true`は開発・テスト用
- ログイン画面はこのテーブルの`enabled=true`な行から動的にIdPボタン一覧を構築する

### 複数プロバイダ間のアカウント統合ポリシー

- **メールアドレス一致による自動統合はしない**。メールの所有権は時間とともに移り変わりうるため（退職者アドレスの再割当て、放棄されたフリーメールの再登録等）、自動統合は他プロバイダ経由でのアカウント乗っ取りの入り口になりうる
- プロバイダごとに `user_external_identities` の行が作られ、初回ログイン時は別プロバイダでも別Userとして扱う（JITプロビジョニングされる）
- 同一人物として紐付けたい場合は、**ログイン済みセッションから明示的に「アカウント連携」操作を行う**（設定画面から別プロバイダで再認証し、既存Userの`user_external_identities`に新しい行を追加）ことを必須とする。未ログイン状態からの自動統合は行わない

## 4. 認可（AuthZ）: RBACエンジン

- 独自実装のビットマスクRBAC。外部ポリシーエンジン（OPA等）は導入しない
- パーミッションは `BYTEA` によるビットセットで表現する。ただしこの内部表現は**IAM内部にのみ閉じる**（他サービスや管理APIには`permission_key`という文字列で公開する。具体的な割り当て方式は9章）
- ロールは Google Cloud IAM に倣い3種類:

| ロール種別 | スコープ | 説明 |
|---|---|---|
| 基本ロール | グローバル固定 | Strategos/Tactician/Scout 相当の大まかな権限セット |
| 事前定義ロール | グローバル固定 | サービス単位の細かい権限セット（プラットフォームが提供・管理） |
| カスタムロール | **Projectリソース** | ユーザーが任意のパーミッションを組み合わせて定義。Project配下に作成される |

### カスタムロールの適用範囲

- カスタムロールは**作成元Project内のRoleBindingでのみ使用可能**とする（GCPのプロジェクトレベルカスタムロールと同様）
- `roles.project_id`（customのみ非NULL）と、そのロールを参照する`role_bindings.project_id`が一致することをアプリ層またはDB制約で強制する
- Organization復活時（Phase5）に、組織レベルカスタムロール（Organization配下の全Projectで使用可能）として再設計する余地を残す

### `CreateRoleBinding`の特例: Project Serviceによる初期Strategos付与

Project作成時にStrategos RoleBindingを付与するProject Serviceからの呼び出し（[project-service-design.md](./project-service-design.md) 3章）は、対象`project_id`にRoleBindingが1件も存在しない状態で行われるため、通常の`CheckPermission`では原理的に許可判定できない。`IamAdminService.CreateRoleBinding`は、設定で信頼済みとして登録されたProject ServiceのServiceAccount（`hydra_client_id`で識別）からの呼び出しに限り、かつ対象`project_id`の既存RoleBindingが0件の場合にのみ、`CheckPermission`を経由しない特例を持つ。詳細と代替案の検討は[ADR-0020](../adr/0020-project-service-owner-bootstrap-bypass.md)。

## 5. データモデル

### Principal

User / ServiceAccount / Group の3種を総称する概念。RoleBinding の付与対象（被付与者）は常に Principal。

| エンティティ | 所属 | 備考 |
|---|---|---|
| **User** | グローバル | 特定Projectに属さない。複数ProjectでRoleBindingを持てる |
| **ServiceAccount** | **Projectリソース**（オーナープロジェクトを持つ） | 作成元Project以外のProjectのRoleBindingにもPrincipalとして登場できる |
| **Group** | **Projectリソース** | 入れ子可能（メンバーにUser/ServiceAccount/他Groupを持てる）。GroupにアタッチされたRoleはメンバーに継承される（入れ子含め再帰的に） |

### テーブル定義（案）

```sql
users (
  id UUID PK,
  email TEXT,   -- 表示用の代表メールアドレス（認証・紐付けには使わない）
  created_at TIMESTAMPTZ
)

user_external_identities (
  id UUID PK,
  user_id UUID NOT NULL REFERENCES users(id),
  provider TEXT NOT NULL,          -- 'google'（Phase1）。将来他プロバイダを追加
  provider_subject TEXT NOT NULL,  -- OIDCのsubクレーム
  email TEXT,                      -- そのプロバイダ側のメールアドレス（参考情報）
  created_at TIMESTAMPTZ,
  UNIQUE(provider, provider_subject)
)

service_accounts (
  id UUID PK,
  project_id UUID NOT NULL REFERENCES projects(id),  -- オーナープロジェクト
  name TEXT,
  created_at TIMESTAMPTZ,
  UNIQUE(project_id, name)
)

-- 認証バインディング（ADR-0063 Decision 4）。ServiceAccountは複数の認証方式を持てる。
-- どちらも持たないServiceAccountは認証できないだけで、権限(role_bindings)は変わらない。
hydra_client_credentials_bindings (  -- 静的なclient_id/secret（マイグレーション000022）
  service_account_id UUID PK REFERENCES service_accounts(id) ON DELETE CASCADE,  -- 1 SA 1 client
  hydra_client_id TEXT NOT NULL UNIQUE,  -- Hydra側のOAuth2 Client ID
  created_at TIMESTAMPTZ
)
-- workload_identity_bindings はマイグレーション000021（issuer/subject/audience、secretなし）

groups (
  id UUID PK,
  project_id UUID NOT NULL REFERENCES projects(id),  -- オーナープロジェクト
  name TEXT,
  created_at TIMESTAMPTZ,
  UNIQUE(project_id, name)
)

group_members (
  group_id UUID REFERENCES groups(id),
  member_type TEXT CHECK (member_type IN ('user','service_account','group')),
  member_id UUID,
  PRIMARY KEY (group_id, member_type, member_id)
)

roles (
  id UUID PK,
  type TEXT CHECK (type IN ('basic','predefined','custom')),
  project_id UUID NULL REFERENCES projects(id),  -- customのみ非NULL
  name TEXT,
  permission_bitmask BYTEA,  -- IAM内部専用。外部にはpermission_key文字列で公開する（9章）
  created_at TIMESTAMPTZ
  -- UNIQUE制約: type='custom'はproject_id+name、basic/predefinedはnameのみでグローバルに一意
)

role_bindings (
  id UUID PK,
  project_id UUID NOT NULL REFERENCES projects(id),  -- バインディングのスコープ
  principal_type TEXT CHECK (principal_type IN ('user','service_account','group')),
  principal_id UUID,
  role_id UUID REFERENCES roles(id),
  created_at TIMESTAMPTZ,
  UNIQUE(project_id, principal_type, principal_id, role_id)
)

permissions (
  id UUID PK,
  service TEXT NOT NULL,          -- 提供元サービス名（'iam','project','application' 等）
  permission_key TEXT NOT NULL,   -- 'application.deploy' 等
  bit_index INT NOT NULL,         -- 0起点で予約なく逐次採番。詳細は9章
  deprecated BOOLEAN NOT NULL DEFAULT false,
  created_at TIMESTAMPTZ,
  UNIQUE(service, permission_key),
  UNIQUE(bit_index)
)
```

Group の入れ子はサイクルを作らないよう `group_members` への書き込み時にバリデーションする（追加先Groupの祖先に自分自身が含まれていないかをチェック）。

## 6. 実効権限の解決とキャッシュ

認可チェック（各サービスのgRPCインターセプタから呼ばれる）のたびに入れ子Groupを再帰的に辿ると遅延が大きいため、実効パーミッションをキャッシュする。ホットパスであることを踏まえ、**ノードローカルのインメモリキャッシュ（L1） → Redis（L2） → Postgres（正）** の3段構成にする。

### 6.1 キャッシュの3段構成

| 層 | 所有プロセス | ストア | キー粒度 | 無効化方式 |
|---|---|---|---|---|
| L1 | **IAM Authz Node Agent**（DaemonSet） | プロセス内メモリ（ノードごとに独立） | `(project_id, principal_type, principal_id, permission_key) → bool`（解決済みの結果そのもの） | TTLのみ（push型無効化はしない。6.5節） |
| L2 | **IAM Authz** | Redis | `iam:effective_perms:{project_id}:{principal_type}:{principal_id} → BYTEAビットマスク`（IAM内部表現） | RoleBinding/group_members変更時にIAM Adminが即時削除（push）。安全網として既定1時間のTTL（2026-11-07） |
| L3（正） | IAM Admin / IAM Authz | Postgres | `roles` / `role_bindings` / `group_members` | — |

L1をビットマスクではなく「解決済みのbool」で持つのは、Node AgentにIAMの内部表現（bit_index割り当てやビットマスクの意味）を複製させないため。Node Agentは`permission_key`文字列と結果のboolだけを扱う、意味を解釈しない薄いキャッシュに徹する。

### 6.2 DaemonSet vs サイドカー

L1キャッシュの配置として、Pod単位のサイドカーコンテナも検討したが、DaemonSetを採用する。

- 呼び出し元は**コントロールプレーン自身の内部サービス**（Project/Application/Build等）であり、テナントが実行するアプリケーションではない。対象Pod数はテナントワークロード数ではなくコントロールプレーンのレプリカ数程度に収まるため、サイドカーの「Pod数分だけプロセスが増える」というデメリットはこのユースケースでは軽微
- 決定的な理由は**キャッシュのヒット率とウォームさ**。DaemonSetならノード上の全Podでキャッシュを共有できる上、**ノードのライフサイクルはPodより長寿命**なので、コントロールプレーンのローリングデプロイのたびにキャッシュがコールドスタートしない。サイドカーはPodと運命共同体になるため、デプロイのたびにキャッシュが失われる
- サイドカー注入には通常Mutating Webhookのようなインフラが必要になるが、サービスメッシュ導入自体が[control-plane-architecture.md](../architecture/control-plane-architecture.md) 10章の通りまだ未決定であり、これだけのために注入基盤を先に作るのはYAGNIに反する。DaemonSet + hostPathマウント（6.3節）の方が現状の手札で単純に実現できる
- トレードオフとして、単一ノードのNode Agent障害はそのノード上の**全Pod**に影響する（サイドカーなら影響範囲は1Pod）。この点は6.6節のフェイルセーフ（IAM Authzへの直接フォールバック）で緩和する

### 6.3 呼び出し経路

IAM以外のサービス（Project/Application/Build等）が、認可チェックのたびにRedisやIAMのPostgresへ直接アクセスするのは避ける。理由は、Redisのキー形式・ハッシュ方式・将来のストア変更（例: Redis以外への移行）はIAMの内部実装詳細であり、他サービスが直接依存すると変更のたびに全サービスを追従させる必要が生じるため。かわりに以下の経路に統一する：

1. 各サービスは共有ライブラリ `pkg/authz`（薄いgRPCクライアントラッパー）経由で、**同じノード上のIAM Authz Node Agent** に `CheckPermission` / `CheckPermissions` を呼ぶ（Unix Domain Socket経由。6.4節）
2. 呼び出し側は `permission_key`（例: `"application.deploy"`）を渡すだけでよく、ビット位置・Redisキー形式・キャッシュの段数などIAMの内部実装を一切意識しない。Node Agentは`IamAuthzService`と同一のgRPCインターフェースを実装するため、呼び出し側から見ると宛先がリモートのIAM AuthzかローカルのNode Agentかは区別されない
3. Node AgentはL1キャッシュを引く。ヒットすればそのまま返す。`CheckPermissions`（バッチ）の場合はキー単位で部分ヒットを判定し、ミスした`permission_key`だけをまとめてIAM Authzへ転送する
4. L1ミス時、Node AgentはIAM Authzの`CheckPermission`/`CheckPermissions`をgRPCで呼ぶ。IAM AuthzはL2（Redis）を引き、ヒットすればビットマスク中の該当`bit_index`のビットを見て判定する
5. L2もミスの場合、IAM Authzが**読み取り専用DB接続**でPostgresに対し `WITH RECURSIVE` によりGroup階層を辿って実効値を再計算し、Redisに書き戻してから判定する（IAM Adminを経由しない）
6. IAM Admin/IAM Authzは同一境界（IAM）の内部実装として直接Redis・Postgresにアクセスしてよいが、それ以外のサービス（Node Agentを含む）は決してこれらのストアに直接アクセスしない。Node AgentはIAM AuthzのgRPCクライアントとしてのみ振る舞う

#### IAM AuthzのDB接続とGRANT設計

IAM AuthzはIAM Adminとは別のDBロールでPostgresへ接続する（多層防御。最小権限の原則）。

- IAM Authz専用の読み取り専用ロールを作成し、認可解決に必要なテーブル（`role_bindings` / `roles`（権限は`permission_bitmask`列） / `permissions` / `groups` / `group_members` 等、5章のテーブル定義に準拠）にのみ `SELECT` を付与する。`users` / `service_accounts` 等の管理系テーブルへの書き込み権限は一切与えない
- 認証情報（DB接続文字列）はIAM Adminのものとは別のsecret managerエントリで管理する
- こうすることで、IAM Authz側のアプリケーションバグや脆弱性が発生しても、DBレベルでユーザー削除・ロール変更などの管理系操作には波及しない

#### `pkg/authz`と技術スタックの関係

固定されるのは**プロトコル（`IamAuthzService`のproto/gRPC契約）ではなく、Goという実装言語**である点に注意する。

- 認可チェックの契約自体は`IamAuthzService`のproto定義（[iam_authz.proto](../../proto/paas/iam/v1/iam_authz.proto)）であり、これは言語非依存。`buf`で言語ごとにクライアントスタブを生成する前提は[control-plane-architecture.md](../architecture/control-plane-architecture.md) 6章で既に決定済み
- `pkg/authz`は、現状コントロールプレーン全体がGoで実装される（[control-plane-architecture.md](../architecture/control-plane-architecture.md) 1章）という既存決定を前提にした、Go向けの薄い呼び出しラッパーに過ぎない。UDS接続・フォールバック（6.6節）・リトライ等の定型処理をDRYにまとめるためのものであり、IAM側の設計はこのライブラリの存在を前提にしていない
- 将来Go以外の言語でサービスを実装する場合、そのサービスは`pkg/authz`を使わず、同じprotoから生成した自言語のクライアントスタブを使って直接Node Agent（またはIAM Authz）を呼べばよい。IAM側（Node Agent/IAM Authz）の実装・contractは変更不要であり、`pkg/authz`の存在がプラットフォーム全体の技術スタックを縛ることはない

### 6.4 Node Agentへの接続方式

- IAM Authz Node AgentはDaemonSetとして各K8sノードに1台配置し、**Unix Domain Socket**（hostPathボリューム、例: `/var/run/minerva/authz.sock`）でgRPCを公開する
- hostNetwork + hostPortではなくUDSを選ぶ理由: ノードのネットワーク名前空間を共有せずに済み、ポート衝突の懸念もない
- 各サービスのPod specは、このhostPathを読み取り専用でマウントする。個々のサービスが都度設定するのではなく、共通のHelmチャート/Podテンプレートで標準化する
- ソケットファイルは専用GID（例: `authz-client`）所有・モード`0660`（owner/groupのみrw、others不可）で作成する。呼び出し側のcontrol-planeサービスPodは`securityContext.supplementalGroups`にこのGIDを追加して接続する。これにより「hostPathマウントの有無」と「ファイルパーミッション」の二重の制御になり、hostPathマウントテンプレートに誤りがあっても接続をブロックできる（多層防御。6.3節のDB GRANT設計と同じ考え方）

### 6.5 キャッシュ無効化とその限界

- L2（Redis）: RoleBinding / group_members に変更が入ると、**IAM Admin**が書き込み完了後に対象Projectの `iam:effective_perms:{project_id}:*` を一括削除する（Principal単位の個別無効化はせず、Project単位でまとめて無効化する簡易方式）。これは即時（push型）。ただし書き込みのcommit後に削除が失敗すると古いエントリが残るため、**安全網として`Set`に既定1時間のTTLを付ける**（2026-11-07、`db/cache.DefaultEffectivePermissionsTTL`。実測前の仮置き）。失効の遅延の上限は無効化失敗時でもTTLに収まる
- L1（Node Agentのインメモリキャッシュ）: Phase1では**push型の無効化を行わず、短いTTL（数秒程度）のみ**で失効させる。理由は、全ノードのNode Agentへ変更を即時伝播するにはPub/Sub等の配信経路が必要になるが、メッセージブローカーの選定自体がまだ未決定（[control-plane-architecture.md](../architecture/control-plane-architecture.md) 10章）であり、Phase1で先取りして作り込む理由がない（YAGNI）
- 結果として、**権限失効がクラスタ全体に反映されるまで最大でL1のTTL秒だけ遅延しうる**、という点は明示的なトレードオフとして受け入れる。TTLはこの遅延の上限を左右するパラメータとして意識的に短く設定する
- 具体値: **TTL 5秒 / LRU上限10万エントリ**（`(project_id, principal, permission_key) → bool` の組で1エントリ）。想定メモリはエントリあたり高々数百バイトとして10万エントリで数十MB程度に収まり、ノードリソースへの影響は軽微。権限revoke後の反映最大遅延を5秒に抑えつつ、1ノード上の全PodのホットパスをLRUで十分カバーできる規模として設定する
- 将来的にメッセージブローカーが決まれば、IAM AdminがRoleBinding変更時にinvalidationイベントを発行し、全Node Agentが購読してL1から該当Projectのエントリを即座に破棄する構成に強化できる。ただし、これは**ブローカー選定と同時に自動的に採用する話ではない** — TTL 5秒（上記）の運用実績で失効即時性が業務要件上不十分と判明した場合にのみ、push型への強化を検討する。現時点で先取りして設計・実装する理由はない（YAGNI）

### 6.6 フェイルセーフ（Node Agent障害時）

- 認可は失敗時に**fail-closed**（=deny）を原則とするが、単一ノードのNode Agent障害でそのノード上の全サービスが機能不全になるのは可用性上望ましくない
- `pkg/authz`はNode Agentへの接続（UDS）が確立できない場合、**IAM Authzへの直接gRPC呼び出し（クラスタネットワーク経由）にフォールバックする**。この経路ではL1がスキップされるだけで、L2（Redis）以降の認可ロジックは変わらないため、安全性は損なわれない
- IAM Authz自体（L2/L3を含む本体）が到達不能な場合はfail-closedとする（何もキャッシュがない状態で許可を返すことはしない）

### 6.7 レイテンシへの配慮

L1ヒット時はノード内部のUDS通信のみで完結し、クラスタ内ネットワークホップが発生しない。L1ミス→L2ヒットの場合でも、IAM Authzはクラスタ内gRPC呼び出しのみを行う薄いプロセスであるため、増える遅延は1ホップ分（サブミリ秒〜数ミリ秒）程度に留まる。

## 7. Hydra login & consent provider の実装詳細

Hydraはブラウザリダイレクトを介したOAuth2/OIDCフローの中核（login_challenge/consent_challengeの発行、トークン発行）を担うが、ログイン画面自体は **IAM Admin** が提供する必要がある。この部分はgRPCではなくHTTPのリダイレクトフローになるため、IAM Adminは gRPC サービスに加えて、ログイン用の小さなHTTPサーフェスを持つ（IAM AuthzはHTTPサーフェスを持たず、gRPCのみを提供する）。GatewayはこれらのパスをIAM AdminのHTTPリスナーへそのままプロキシする（gRPC変換はしない）。

Hydra Admin API（`accept login request`等、上記エンドポイントが叩く特権API）へのアクセスは、**K8s NetworkPolicyでIAM AdminのPodラベルからのみ到達可能に制限する**（閉域化）。mTLSは導入しない — 証明書発行・ローテーション基盤が別途必要になり、サービスメッシュ導入自体が[control-plane-architecture.md](../architecture/control-plane-architecture.md) 10章の通りまだ未決定のため、6.2節と同じ理由でPhase1として先取りする理由がない（YAGNI）。サービスメッシュ導入が決まった段階でmTLSへの移行を再検討する。

### エンドポイント

| パス | 役割 |
|---|---|
| `GET /iam/login?login_challenge=` | Hydraから発行されたlogin_challengeを受け取り、Hydra Admin APIで challenge の状態を確認。未認証なら Google の認可URLへリダイレクト（`state`にlogin_challengeを含める） |
| `GET /iam/login/callback?code=&state=` | Googleからのコールバック。認可コードをIDトークンに交換・検証し、`sub`/`email`を取得。`user_external_identities`を検索し、JITプロビジョニングを含めてUserを解決。Hydra Admin APIの「accept login request」を`subject=user_id`で呼び、返却された`redirect_to`へリダイレクト |
| `GET`／`POST /iam/consent` | Hydraから発行されたconsent_challengeを受け取る。第一者のクライアント（Web Console、Operator Console、CLI）には同意画面を出さず、要求スコープをそのまま許可する。それ以外の、MCPでないクライアントは拒否する。MCPクライアント（audience `minerva-mcp`で登録）には、未確認であることと戻り先のredirect URIを示した同意画面を出し、読み取りだけか変更を含むかを利用者が選ぶ（[ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md)） |

### ServiceAccount（Client Credentials）とHydraの対応

- ServiceAccount作成時、IAM AdminがHydra Admin APIの `POST /clients` を呼び、`grant_types: [client_credentials]` のOAuth2 Clientを1つ作成する。ただし `CreateServiceAccountRequest.skip_client_credentials=true`（CLI: `--no-client-credentials`）の場合は作成せず、Workload Identityだけで認証するServiceAccountになる（`RotateServiceAccountKey`は`FAILED_PRECONDITION`）
- 発行された `client_id` / `client_secret` のうち、`client_id` は `hydra_client_credentials_bindings.hydra_client_id` として保存し、`client_secret` は**作成時に一度だけ**呼び出し元に返却して以降は保持しない（GCPのサービスアカウントキーと同様、紛失時は再発行のみ対応）
- シークレットローテーションは、Hydra Admin APIで同一クライアントのシークレットを再生成するAPIを呼ぶ「ローテーション」操作として提供する（ServiceAccount自体は再作成しない）
- ServiceAccount削除時はHydra側のクライアントも合わせて削除する
- **昇格の制限（SEC-007）**: 鍵の再発行（`RotateServiceAccountKey`）とWorkload Identityの紐付け（`CreateWorkloadIdentityBinding`）は、対象のServiceAccountが**所属Projectのロールで**持つ権限（グループと、その親グループの分を含む）を、呼び出し元がすべて持つ場合だけ許可する。実効権限（キャッシュや削除猶予中の絞り込みがかかる）ではなく、RoleBindingを直接読む。読めないときは拒否する。信頼済みシステムサービスのServiceAccountは、常に拒否する（信頼は権限キーに現れないため。OperatorはPlatform APIで再発行する）。グループへのメンバー追加も同じ方法で、追加先とその親グループの権限を比べる。次の2つは対象外である。
  - 他のProjectがそのServiceAccountやグループに付与した権限。他ProjectのServiceAccountへのロール付与は、そのProjectでServiceAccountを管理する人を信頼することを意味する。グループも同じで、他ProjectのグループへのロールはそのProjectでメンバーを追加できる人を信頼することを意味する
  - ロールを付ける前に発行された鍵と紐付け。作成者は鍵を受け取っているので、ServiceAccountへのロール付与は、鍵と紐付けを持つ人への付与でもある

## 8. proto定義（`paas.iam.v1`）

`/proto/paas/iam/v1/` 配下に3ファイルとして配置する。詳細は実ファイルを参照。

- [`common.proto`](../../proto/paas/iam/v1/common.proto) — Principal/User/ServiceAccount/Group/Role/RoleBinding等の共通メッセージ
- [`iam_admin.proto`](../../proto/paas/iam/v1/iam_admin.proto) — `IamAdminService`。CRUD系＋パーミッションカタログ登録
- [`iam_authz.proto`](../../proto/paas/iam/v1/iam_authz.proto) — `IamAuthzService`。権限の確認と実効権限の参照のみ

ServiceAccountの実効権限は、`IamAdminService.ListServiceAccountPermissions`でも読める（`iam.rolebindings.read`）。クラスタ外の利用者（`plan`）が、RoleBindingとグループから権限を組み立て直さずに済むようにするもので、IAM Authzの`ListEffectivePermissions`を中継する。対象はServiceAccountだけで、有効化していないサービスの分は別の項目で返す。

一覧系RPCのフィルタ条件（`ListRoleBindingsRequest`への`principal`フィルタなど）は、現時点で明確なユースケースがあるもの以外は追加しない。proto3のフィールド追加は後方互換であるため、実装時に必要になった時点でフィールドを追加すればよく、先取りして設計する理由がない（YAGNI）。

設計方針:

- 2章のプロセス分離に合わせ、`IamAdminService` と `IamAuthzService` を別ファイル・別サービス定義にする（同一 `paas.iam.v1` パッケージは共有）
- 認可チェック系のAPIは `permission_key`（文字列）を受け取り／返し、ビットマスク・bit_indexといった内部表現は一切proto上に出さない。カスタムロール作成なども `permission_keys`（文字列のリスト）で受け渡しし、`bit_index`への変換はIAM Admin内部で完結させる
- `Principal`は `principal_type`（enum） + `principal_id`（string/UUID）の組で表現し、oneofは使わない（RoleBindingのDB表現と1:1対応させやすいため）
- ページネーションは他のPaaS基盤サービスと共通化する想定で `page_size` / `page_token` を採用（google.aip.dev の標準パターンに合わせる）

## 9. パーミッションカタログとビット割り当て

本章の`permissions`カタログはTenant向けRBAC（4章）専用であり、Platform Operator権限（10章）はこのカタログを一切参照しない別の仕組みで管理する（[ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md)）。両者を同じカタログに混在させると、instance系のpermission_keyがTenant向けの基本ロール（Scout/Tactician/Strategos、後述の「全サービス横断」ルール）に自動的に取り込まれたり、カスタムロール作成UIの選択肢に紛れ込んだりする懸念があったため、意図的にカタログ自体を分離した。

各サービスの具体的な権限一覧（例: `application.deploy`, `build.trigger` 等）は、対応するサービスの設計が進むまで確定できない。また、サービスごとに事前にバイト範囲を予約する方式は、必要ビット数の見積もりミスによる無駄・枯渇を招くため採用しない。かわりに **予約なしで登録順に0から連番でbit_indexを割り当てる** 方式にする。

- `permissions` カタログテーブル（5章）に対して、IAM Adminが提供する `RegisterPermission(service, permission_key)`（冪等）で登録する。呼び出し時にIAM Adminが `bit_index` を自動採番する
- 各サービスは自分が使う `permission_key` を文字列定数としてコード内に持ち、**デプロイパイプライン上の明示的なマイグレーション/シードジョブ**（Postgresスキーママイグレーションと同じ位置付けの一手順）から `RegisterPermission` を呼んで存在を保証する。サービス起動時の自動登録は採用しない — 複数レプリカ同時起動時の冪等性制御が余分に必要になる上、登録順（＝`bit_index`割り当て順）がデプロイ順に依存して環境間で非決定的になりうるため。**呼び出し元は `bit_index` を受け取る必要も、知る必要もない**（6章の通り、`bit_index` はIAM内部にのみ存在し、認可チェックは常に`permission_key`ベースで行う）
- `bit_index` は一度割り当てたら**再利用しない**。パーミッションが不要になった場合も `permissions.deprecated` をtrueにするだけで、そのビットを他の`permission_key`に再割り当てしない。これは、過去にキャッシュされたビットマスクや更新されていない事前定義ロールの定義が、意図せず別の新しいパーミッションを許可してしまう事故を防ぐため
- 事前定義ロール（サービス単位の権限セット）も同様に `RegisterPredefinedRole(name, permission_keys)` で登録する。`permission_key`文字列のリストで指定し、`bit_index`への変換はIAM Admin側で行う
- 基本ロール（Strategos/Tactician/Scout）は全サービス横断のため、新しいサービスが追加されるたびに更新が必要になる。これは「Strategos/Tacticianは新サービスの権限も自動的に持つ」という運用上望ましい挙動と表裏一体であり許容する。ただし「全サービス横断」の対象は本章冒頭の通りTenant向けカタログに限る。Platform Operator用のpermission_keyはこのカタログに存在しないため、この自動集約に紛れ込むことはない

### 9.1 `permission_key`の命名規則

`permission_key`は**常に3セグメント固定**の `<service>.<resource>.<verb>` 形式を取る（[ADR-0184](../adr/0184-public-names-follow-one-rule.md)）。`pkg/rbac/naming_test.go`が全サービスのキーと監査ログのactionを検査するので、従わない名前を足すとテストが落ちる。

- **serviceは登録するサービスの名前**（`workloadobs`であって`workload`ではない）。
- **resourceは複数形の1語**（`databases`、`rolebindings`、`customdomains`）。複合語は区切り文字を挟まず詰める。複数形の無い`data`と`usage`はそのまま使う。
  - サービス自身と同じ語になっても省略しない（`project.projects.read`、`database.databases.create`）。
  - 子コレクションも4セグメントに伸ばさず1語に畳む（`iam.groupmembers.create`）。
- **verbは`read`、`create`、`update`、`delete`を使う**。`get`と`list`は`read`、`add`は`create`、`remove`は`delete`と書く。
  - これらに当てはまらない操作は、操作の名前を使う（`invoke`、`rotate`、`exec`、`publish`）。2語ならcamelCase（`useInternet`、`issuePublisher`）。
  - `write`は、中身のデータを置く操作だけに使う（`storage.data.write`、`storage.objects.write`、`registry.repositories.write`）。新規と上書きを区別しないため。
- 1つのRPCが2つのことをするなら、両方のキーを求める（`DeployFunction`は`function.versions.create`と`function.versions.update`）。

事前定義ロール名（`PredefinedRoleSpec.Name`、例: `iam.rolebindings.admin`、`project.services.operator`）は別の文字列空間で、`permissions`カタログには登録されない。`<service>.<resource>.<role>`または`<service>.<role>`とし、resourceは`permission_key`と同じ綴り、末尾は動詞ではなくロールを表す語（`admin`、`operator`、`reader`等）にする。

監査ログの`action`列（[audit-log-design.md](./audit-log-design.md) 5章）も同じ規則で書く。拒否された呼び出しは、足りなかった`permission_key`がそのまま`action`になる（`pkg/permcheck`）。綴りが違うと、`action`で絞り込んだ時に成功と拒否の片方しか出ない。`action`のほうが細かいことはある（`release.releases.promote`に対し、権限は`release.releases.update`）。

## 10. Platform Operator

minervaがOSS配布・セルフホスト前提のプラットフォーム構築基盤として公開されること（[ADR-0016](../adr/0016-oss-public-cloud-positioning-web-console.md)）に伴い、あるインスタンス自体を運用する人（Platform Operator）という役割が生じる。[ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md)の決定により、Operator権限は1〜9章のTenant向けRBACエンジンとは独立した仕組みとして扱う。

### 10.1 Tenant向けRBACと分離する理由

- Operatorに要求される権限管理は、IdP設定・クォータ/課金ポリシー・ノード/クラスタ容量といった少数のインスタンスレベル操作に限られ、`permission_key`ベースのカスタムロール・ビットマスク合成のような細かい権限管理は不要
- Instance scope（`role_bindings.project_id`のNULL許容化）やシステムProjectのような統合案は、いずれも`project_id NOT NULL`前提の既存の不変条件（4章のcustom role整合性チェック、5章のGroupオーナー概念）に影響するか、9章のカタログ分離が別途必要になる。分離してしまえばこれらのコストは発生しない

### 10.2 データモデル

```sql
platform_operators (
  user_id UUID PRIMARY KEY REFERENCES users(id),
  role TEXT NOT NULL DEFAULT 'operator',  -- Phase1は固定1種類。将来細分化する場合はenum値を追加する
  created_at TIMESTAMPTZ
)
```

- Principalは常にUser。ServiceAccount/Groupは対象としない（インスタンス運用者個人を想定した機能のため）
- IAM Adminと同じPostgresスキーマに置くが、`roles`/`role_bindings`/`permissions`（5章）とは独立しており、外部キー等の参照関係を持たない

### 10.3 認可判定

- **判定はaccess tokenのclaimで行う**（[ADR-0049](../adr/0049-platform-status-via-access-token-claims.md)）。Hydraのtoken hook（`services/iam/admin/hydralogin`）が、`principal_type=user`で`platform_operators`に登録済みのときだけ`ext.is_operator`を発行時に載せる。`IamAuthzService.CheckPermission`は一切経由せず、リクエストごとのIAM問い合わせもない
- 検証側は、ForwardAuthが転送する`X-Minerva-Principal-Operator`ヘッダー（Traefik経由のサービス）または`pkg/tokenverify`の`VerifyIdentity`（Traefikを経由しないサービス）から、共通の`pkg/caller.Caller`を得て`RequireOperator`で判定する。ヘッダーは値が`true`のときだけ地位を与え、クライアント送信の同名ヘッダーはTraefikが除去する
- **付与・剥奪は次のトークン発行で反映される**。access tokenのTTLは10分なので、剥奪後の最大の露出窓は約10分。refresh grantでもtoken hookが再実行されることを、実Hydraで確認している（`e2e/refresh_grant_token_hook_test.go`）
- 同じ仕組みで、信頼済みシステムサービス（[ADR-0025](../adr/0025-trusted-system-service-role-binding-registry.md)）も`ext.trusted_system_service`/`ext.service_name`として伝える。`service_name`は必ず`trusted_system_service`とセットで解釈し、単独では信頼しない
- 実際にOperator向け操作を提供するサービス（IdP設定・クォータ/課金ポリシー・ノード/クラスタ容量等、未設計）は、`pkg/caller`を呼び出し元として利用する

### 10.4 初期Operatorのブートストラップ

新規デプロイ直後は誰も`platform_operators`に登録されていないため、通常のAPI経由では最初のOperatorを作成できない（chicken-and-egg問題）。環境変数（例: 初期Operatorのメールアドレス指定）または初期seedジョブにより、指定したUserの初回ログイン時に`platform_operators`へ自動登録するなどの特別な処理で解決する。具体的な実装方式は着手時に確定する。

### 10.5 OperatorによるTenant Projectへの関与（アクセス申請/承認）

Platform Operatorであることは、いかなるTenant Projectに対しても暗黙の権限を一切与えない。あるProjectの操作（サポート対応等）に関与する必要がある場合、Operatorは他のPrincipalと全く同じ経路——そのProjectへの明示的なRoleBinding——を通る。

ただしOperatorは通常そのProjectのRoleBindingを持たないため、5章のRoleBinding CRUDをそのまま使うと「RoleBindingを作成する権限自体を持たない」という別のchicken-and-egg問題が生じる。これを解決するため、以下のアクセス申請/承認フローを追加する。

```sql
project_access_requests (
  id UUID PK,
  project_id UUID NOT NULL REFERENCES projects(id),
  requester_principal_type TEXT NOT NULL,  -- 現状'user'のみ想定（Operatorは常にUser、10.2章）
  requester_principal_id UUID NOT NULL,
  requested_role_id UUID NOT NULL REFERENCES roles(id),
  status TEXT NOT NULL CHECK (status IN ('pending','approved','rejected')) DEFAULT 'pending',
  reason TEXT,                     -- 申請理由（サポートチケット番号等）
  decided_by UUID REFERENCES users(id),
  decided_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ
)
```

- **申請作成**: OperatorはUI/APIから対象`project_id`・希望する`role_id`・理由（`reason`）を指定して申請を作成する。この時点ではまだRoleBindingは作られない
- **承認**: 対象Projectで既にRoleBinding管理権限を持つ人（通常はStrategos）が申請を確認し、承認する。承認処理は内部で通常の`CreateRoleBinding`（5章）を呼び出し、申請者に対するRoleBindingを作成する。却下の場合はRoleBindingを作成せず`status`を`rejected`にするのみ
- **失効**: Phase1では自動失効（TTL）を実装しない。承認によって作られたRoleBindingは通常のRoleBindingと区別されず、不要になった時点で手動削除する運用に留める（YAGNI）。将来、Operatorの一時アクセスが多い実態を踏まえてTTL付きRoleBindingを検討する余地はあるが、現時点で先取りしない
- **監査**: 申請の作成・承認・却下はAudit Serviceの対象とする（通常のRoleBinding作成イベントと同様の扱い）
- **信頼モデル上の意図**: この設計により、Operator側が一方的にTenant Projectへアクセスすることはできず、必ず対象Projectの既存Strategosの明示的な承認を経由する。これは「クラウド事業者側が顧客データに勝手にアクセスしない」というパブリッククラウドの信頼モデル（[ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md)）に沿った設計である

**RPCサーフェスの配置（[ADR-0023](../adr/0023-operator-only-rpcs-on-platform-admin-service.md)で修正）**: 上記フローのうち`承認`/`却下`（対象Projectの`iam.rolebindings.create`権限を持つTenant側の人が行う）は引き続き`IamAdminService`（公開`web`エントリポイント）が提供する。一方`申請作成`と`取り下げ`（Phase1では未設計だったが追加）、および複数Operatorでの申請キュー共有は、実際に使うのがOperator Consoleだけであるため`IamPlatformAdminService`（10.7章）に置く。詳細はADR-0023参照。

### 10.6 Operatorの追加/削除

10.4章のブートストラップ（`IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL`）は最初の1人のOperatorを作るためだけの特別扱いであり、それ以降のOperator追加手段ではない。2人目以降は、既存のOperatorが以下のRPC（10.7章、`IamPlatformAdminService`）で任命する。

- `GrantOperator(user_id)`: 対象`user_id`が`users`テーブルに存在することを確認した上で`platform_operators`へ冪等に追加する。対象ユーザーの検索はOperator Console専用の`IamPlatformAdminService.ListAllUsers`（`requireOperator`でガード）を使う。テナント向けの`IamAdminService.ListUsers`は`organization_id`必須で、呼び出し元が属するOrganizationのメンバーしか返さない（[ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md) 2026-10-21追記）
- `RevokeOperator(user_id)`: `platform_operators`から削除する。**登録Operatorが0人になる削除は拒否する**（再ブートストラップなしに誰もOperator操作を行えなくなるロックアウトを防ぐため）
- `ListOperators()`: 現在登録されているOperator一覧を返す（管理画面用）

いずれも呼び出し元がOperator（10.3章の`is_operator` claim）であることを要求する。既存Operatorのみが他者をOperatorに任命/解任できる、閉じた仕組みである。

### 10.7 Operator向けRPCサーフェスの配置

[ADR-0022](../adr/0022-iam-platform-admin-network-boundary.md)は`IamPlatformAdminService`を「CheckPermissionを持たず、ネットワーク境界のみで保護される」サーフェスとして導入したが、当初の対象はパーミッションカタログ登録・ブートストラップ操作のみだった。[ADR-0023](../adr/0023-operator-only-rpcs-on-platform-admin-service.md)は対象範囲を「Tenant Userに正当な利用シナリオが存在しない、Operator専用のユーザー向け操作」全般に一般化し、以下を`IamPlatformAdminService`に追加する。

- `CreateAccessRequest` / `WithdrawAccessRequest`
- `ListAccessRequests`（`project_id`を取らない、Operator横断の共有キュー。10.5章の`IamAdminService`側`ListAccessRequests`——`project_id`必須、Tenant Project Strategos向け——とは別サービス・別RPCである点に注意）
- `WhoAmI`（`GetCurrentUser`と同型。ForwardAuthヘッダから解決した呼び出し元自身が`is_operator` claimを持つかどうかを返す。Operator Consoleのログインゲートに使う）
- 10.6章の`GrantOperator`/`RevokeOperator`/`ListOperators`

これに伴い`IamPlatformAdminService`のTraefikルーターに`minerva-forwardauth-chain`（AuthNのみ、CheckPermissionは含まない）を追加する。CheckPermissionを持たないというADR-0022 Decision 1は変更しない——上記RPCの認可は`is_operator` claim（10.3章、CheckPermissionを経由しない単純な判定）で行う。`IamAdminService`からは`CreateAccessRequest`を削除し、`ApproveAccessRequest`/`RejectAccessRequest`/project_idスコープの`ListAccessRequests`のみを残す。理由の詳細はADR-0023参照。

**Project削除との連携（2026-09-29追記、[ADR-0074](../adr/0074-project-lifecycle-soft-delete-and-async-cascade.md)・[ADR-0075](../adr/0075-service-lifecycle-declaration-in-service-operator-contract.md)）**: IAMは、Project削除の非同期カスケードで、依存グラフの末端（最後の段）として扱われる。全サービスがIAMに`HARD`依存する（認可のため）ためである。IAMは`ServiceOperatorService.OnProjectDeleted(project_id)`を実装し、`project_id`を参照するRoleBinding・CustomRole・グループメンバーシップ等を冪等に削除する。同じ処理の中で、Node Agentのキャッシュ（L1・L2）のうち当該`project_id`のキーを無効化し、削除後に古い許可判定が残らないようにする。`trusted_system_services`は、`enablement`・`depends_on`（種類`HARD/SOFT`つき）・`handles_project_deletion`の列を持ち、`InitializeServiceCatalog`が各サービスの申告を保存する。`ListRegisteredServices`は、信頼済みシステムサービスに加え、Operator Consoleの依存グラフ画面（[ADR-0077](../adr/0077-operator-console-service-graph-and-project-deletion-status.md)）からも呼ばれる。
