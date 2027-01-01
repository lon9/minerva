# ADR-0120: ログインのIdPを汎用OIDC＋GitHubに一般化し、DB管理・エンベロープ暗号化でsecretを保管する

**Date**: 2026-10-19
**Status**: accepted
**Deciders**: lon9, Claude

## Context

ログインはGoogle固定で、`services/iam/admin/hydralogin/`にissuer・JWKS・認可URL・`googleProvider`がハードコードされている（設定は`IAM_ADMIN_GOOGLE_*`）。一方、DBの`user_external_identities`は`provider`＋`subject`で引く形で、複数プロバイダに対応できる。

任意のOIDCプロバイダを使えるようにし、GitHubも標準のログイン手段にしたい。GitHubはOIDCではない（ID Tokenを返さず、`/user` APIで取得する）ため、汎用OIDCとは別のアダプタが要る。

プロバイダはOperatorが運用中に追加・無効化できるようにしたい。ただしDB管理だけにすると、最初のプロバイダを登録するためのログイン手段がない（鶏卵問題）。また、client secretの保管にKMSは未導入で、導入時に移行できる形にしておきたい。

## Decision

### 1. プロバイダの種類

- `oidc`: issuerからOIDC discovery（`/.well-known/openid-configuration`）でendpointとJWKSを解決する汎用アダプタ。Authorization Code＋PKCE、`nonce`を必須にし、ID Tokenの署名・`iss`・`aud`・`exp`・`nonce`を検証する。
- `github`: GitHubの専用アダプタ。`/user`の数値idを`subject`にする（loginは変更されうるため使わない）。メールは`/user/emails`のprimaryかつverifiedのみ採用する。

`user_external_identities.provider`には、プロバイダのid（例: `google`、`github`、`corp-sso`）を入れる。

### 2. 設定の持ち方: DB管理＋起動時seed

- プロバイダは`identity_providers`テーブルに保存する。Operator API（`IamPlatformAdminService`）・Operator Console・Operator CLI/SDK/MCPから登録・更新・無効化できる。
- 環境変数の`IAM_ADMIN_LOGIN_PROVIDERS`（JSON配列）を起動時にDBへupsertする。これが鶏卵問題の解消策で、最初のOperatorは`IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL`と合わせてログインできる。
- 設定由来の行は`source=config`とし、Consoleからは無効化のみ可（編集・削除は不可）。最後の有効なプロバイダは無効化できない。
- `IAM_ADMIN_GOOGLE_*`は廃止し、Googleも設定の1エントリとして扱う（pre-releaseの互換性方針）。

### 3. secretの保管

- 設定JSONにsecretの値は書けない（`client_secret`キーは起動時に拒否）。`client_secret_ref`でスキーム付き参照を書く: `env:NAME`（ローカル）、`file:/path`（本番のK8s Secretマウント）。参照は`SecretResolver`が解決し、将来`kms:`を同じ仕組みで追加する。
- Operator APIで登録されたsecretは、アプリ層のエンベロープ暗号化（AES-256-GCM）でDBに保存する。DBには暗号文・nonce・`key_id`を置き、平文は置かない。
- 暗号化のマスター鍵は`SecretResolver`で解決する（`IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF`、複数世代を`key_id`で区別）。ローテーションは新しい鍵世代で再暗号化する。
- 暗号文はAPIから返さない。更新時のsecretは書き込み専用で、取得RPCにも含めない。

### 4. KMSへの移行

KMS導入時は、`SecretResolver`に`kms:`を足し、マスター鍵のラップ元をKMSに切り替える（保存済みsecretの再ラップは`key_id`単位）。API・Console・スキーマは変えない。

### 5. 段階

1. Phase 1: `ProviderRegistry`/`SecretResolver`/暗号化ストア/`identity_providers`/設定seed、汎用OIDC＋GitHubログイン、`/iam/login?provider=<id>`。
2. Phase 1b: Operator API・Console・CLI/SDK/MCP。
3. Phase 2: GitHub Appによるprivateリポジトリのデプロイ（別ADRで[ADR-0084](0084-git-source-credentials-webhook-autobuild-and-registry-build-cache.md)の見送りを覆す）。

## Alternatives Considered

### Alternative 1: 設定ファイル／環境変数のみ
- **Pros**: 最小コスト。秘密がDBに入らない
- **Cons**: プロバイダの追加・無効化にIAM Adminの再起動が要る
- **Why not**: Operatorが運用中に管理できることを要件とした

### Alternative 2: DBに`secret_ref`だけを持つ
- **Pros**: DBに秘密がなく、移行も不要
- **Cons**: ConsoleからはK8s Secretの事前準備がないと登録できない
- **Why not**: Console完結の登録を優先した

### Alternative 3: secretをDBに平文で保存
- **Pros**: 最も単純
- **Cons**: DB漏えいでIdPの資格情報が流出し、後で全件の暗号化移行が要る
- **Why not**: 受け入れられないリスク

### Alternative 4: Hydraのupstream IdP機能やDex等を前段に置く
- **Pros**: 多数のIdPコネクタを再利用できる
- **Cons**: 常駐コンポーネントが増える。ユーザー解決・JIT・Operator bootstrapは自前のまま残る
- **Why not**: 省リソース方針に反する

## Consequences

### Positive
- 任意のOIDC IdPとGitHubでログインでき、Googleは設定の1エントリになる
- Operatorがコード変更・再起動なしでIdPを追加・無効化できる
- KMS導入が`SecretResolver`のスキーム追加で済む

### Negative
- `identity_providers`・暗号化ストア・Operator API/Consoleの実装範囲が増える
- マスター鍵の管理（ローテーション・紛失）が運用責務になる

### Risks
- マスター鍵を失うとDB内のsecretが復号できない。起動時seedの設定由来プロバイダは参照から再解決できるため、Console登録分のsecret再入力で復旧できる
- OIDCのemail検証漏れによるアカウント乗っ取り。アカウント解決は常に`subject`で行い、emailは表示用と`BOOTSTRAP_OPERATOR_EMAIL`照合のみ。後者は`email_verified=true`を必須にする
- open redirect／mix-up攻撃。`state`にプロバイダidを含めて署名し、callbackで照合する
- discoveryのSSRF。issuerは`https`のみ許可し、プライベートアドレス宛を拒否する
