# ADR-0166: デバイス認可はHydra標準のRFC 8628に統一する。CLIは認可にデバイス認可を使い、MCPは人が認可コード、無人はServiceAccountで認証する

**Date**: 2026-12-15
**Status**: accepted（2026-12-16実装。承認は未）
**Deciders**: リポジトリ所有者（統一する方針、CLIは固定クライアント、要求元情報は出さない、匿名の窓口でデバイス認可を許可しない）

## Context

エージェントが無人で動くとき、MCPは認証手段が足りない。今のMCPはブラウザで同意する認可コード＋PKCEだけで、ブラウザを開けない実行（ヘッドレス、リモートのコンテナ）と、人のいない実行（定期実行）には使えない。CLIとAPIは、人がデバイス認可、M2MがServiceAccount（`client_credentials`）である。MCPもこれにそろえたい。

[ADR-0019](0019-iam-admin-bridges-device-flow-to-hydra.md)は「OSS版HydraはRFC 8628を実装していない」として、IAM Adminにデバイス認可サーバーを自前で作った。**この前提は、Hydra v26.2.0では成り立たない。** 2026-12-15にKindで確かめた（[ADR-0165](0165-agents-register-their-own-oauth-clients-through-a-minerva-registration-endpoint.md)のDCRと同じ種類の誤りである）。

- discoveryに`device_authorization_endpoint`があり、`grant_types_supported`に`urn:ietf:params:oauth:grant-type:device_code`がある
- `device_code`と`refresh_token`を許可するクライアントを、管理APIで作れる
- `POST /oauth2/device/auth`が`device_code`、`user_code`、`verification_uri`を返す（有効期限600秒、間隔5秒）。`audience`と`scope`も受け付ける
- 設定`urls.device.verification`を足すと、`/oauth2/device/verify`が承認画面へ`device_challenge`と`user_code`を付けて302で転送する
- 承認画面は、管理API`PUT /admin/oauth2/auth/requests/device/accept?device_challenge=…`（本文`{"user_code":…}`）を呼ぶ。返る`redirect_to`をたどると、既存の`/iam/login`と`/iam/consent`に合流する。**ログインと同意の既存コードは変更せずに使える**
- 同意の後、デバイス側のポーリングが200を返した。トークンは`aud=minerva-mcp`、`ext.principal_id`と`principal_type=user`を持ち、リフレッシュトークンも出た（ログインと同意は、人の代わりに管理APIで承認して確認。ブラウザでの実ログインは未確認）

このままでは使えない点もある。

- 標準の承認画面は無い。`urls.device.verification`の先は、minervaが作る必要がある
- ADR-0019の追記（CF-08、RFC 8628 §5.4）で入れた、確認画面とブラウザ束縛は、標準には無い。攻撃者が取得した`user_code`を被害者に承認させる攻撃への対策なので、落とせない

## Decision

1. **デバイス認可は、Hydra標準のRFC 8628に統一する。** CLI、SDK、MCPが、同じHydraのエンドポイントを使う（クライアントの作り方は決定3）。IAM Adminの自前のデバイス認可サーバー（`services/iam/admin/devicegrant`の発行、ポーリング、Valkeyの状態）と、中継専用のクライアント登録は、置き換えた後に削除する。リリース前なので、新旧を併存させない
2. **承認画面はminervaが持つ。** `urls.device.verification`はIAM Adminの画面と、ログイン後の同意画面がこれを担う。次を満たす（ADR-0019の追記の対策を引き継ぐ。要求元情報だけは除く）。
   - `user_code`は、画面で人が入力する。URLの値を自動で承認しない（`user_code`が付いていても、確認を挟む）
   - 承認の前に、確認画面で、サインイン中のアカウント、要求したクライアントの名前、`user_code`を見せ、許可か拒否を選ばせる。CLIのクライアントも自動承認しない。要求元のIPと時刻は出さない（2026-12-16決定。Hydraの管理APIから取れず、出すには開始要求の中継が要る）
   - 確認は、`user_code`を入力したブラウザだけが通せる（ブラウザ束縛）。値は、画面が発行する`SameSite=Strict`のcookieと隠しフィールドの両方の一致で確かめる
   - `user_code`の入力後は、既存の`/iam/login`に流し、確認画面は`/iam/consent`に置く。`user_code`だけではクライアントが分からず、同意の段階ならアカウントも分かるためである
   - `user_code`の推測を抑えるため、承認画面と`/oauth2/device/verify`にIPごとの頻度の制限を付ける
3. **デバイス認可を使うのは、固定クライアントだけにする**（2026-12-16決定）。CLIとSDKは、`iam-admin`が起動時にHydraに作る固定の公開クライアント1つ（`minerva-cli`、audienceは`minerva-gateway`）を使う。ADR-0165の窓口は`device_code`を許可しない。窓口は認証なしで呼べ、デバイス認可のクライアントは戻り先が要らないので、誰でも好きな名前で登録して利用者に承認リンクを送り、トークンを自分の端末で受け取れるためである（RFC 8628 §5.4）。名前`minerva CLI`は登録できない
4. **MCPの認証は、主体ごとに分ける。**

   | | 人（エージェントを含む） | 無人 |
   |---|---|---|
   | 主体 | 利用者本人 | ServiceAccount（SA） |
   | 認証 | 認可コード＋PKCE（ブラウザが要る） | `client_credentials` |
   | `client_id`の入手 | ADR-0165の窓口 | SAの作成時にHydraが発行 |
   | 権限 | 利用者と同じ | SAに付けたロールだけ |
   | 区別の単位 | `client_id` | SA |
   | 停止 | クライアントの削除とトークンの失効 | キーの再生成、SAの削除 |

   minerva内で動くものは、既存のWorkload Identityを使う
5. **MCPがSAのトークンを受け付ける。** SAのHydraクライアントには、作成時から、audience `minerva-mcp`と`mcp:read`／`mcp:write`を許可しておく（2026-12-15決定・実装）。SAには同意する人がおらず、トークンの持ち主と権限の持ち主が同じなので、scopeで絞る意味が無い。**SAの権限はIAMのロールだけで決める。** 読み取りだけにしたいSAには、読み取りのロールを付ける。人のscope（同意画面で、利用者がクライアントに渡す範囲を絞る）は変えない。無人のSAは確認に応じられないので、削除系ツールも、SAのロールで許可を決める。片付けはTaskの期限削除に任せる

   Hydraはトークンの要求が名指しした`audience`だけを付け、指定が無いと`aud`は空になる。そのためSAの既存のGateway向けトークンは変わらない。MCPのトークンは、`audience=minerva-mcp`と`scope=mcp:read mcp:write`を指定して取る（アダプタは`mcp:read`を必ず要る）。MCPのツールはGatewayの一部なので、SAが新しく得る権限は無い
6. **外部のIdPのOIDCトークンからSAへの交換は、今は足さない。** 必要になったら、別のADRで決める

## Alternatives Considered

### Alternative 1: 自前のデバイス認可を残し、MCPにも広げる
- **Pros**: 確認画面とブラウザ束縛が既にある
- **Cons**: 標準が使えるのに、自前の認可サーバーを保守し続ける。CLIとMCPで、デバイス認可の経路が2つになる
- **Why not**: 前提が崩れた。確認画面とブラウザ束縛は、承認画面に移せる

### Alternative 2: CLIは自前のまま、MCPだけHydra標準を使う
- **Pros**: 既存のCLIに触れない
- **Cons**: デバイス認可が2系統になり、`client_id`の登録と失効の扱いも分かれる
- **Why not**: 統一する方針に反する

### Alternative 3: 無人のエージェントにも、人のデバイス認可を使う
- **Pros**: SAの管理が要らない
- **Cons**: 利用者が無効になると止まる、権限を絞れない、監査の主体が人になる。クラウド各社も、無人にはワークロードの身元（SA、ロール）を使う
- **Why not**: 無人の運用に向かない

## Consequences

### Positive
- 認証の経路が、CLI、API、MCPで同じ形になる
- 自前のデバイス認可サーバーのコードと、Valkeyの状態管理が減る
- CLIとSDKは、ブラウザの無い環境でも利用者本人として入れる

### Negative
- 承認画面を作り直す必要がある。確認画面とブラウザ束縛の再現は、ADR-0019の追記と同等のテストで確かめる
- Hydraの標準のデバイス認可に依存する。Hydraの更新で挙動が変わりうる
- 置き換えの間、CLIのログインが一時的に壊れうる

### Risks
- **承認画面の安全性。** 確認画面とブラウザ束縛を欠くと、`user_code`を被害者に承認させる攻撃が通る。実装の前に、攻撃の手順をテストにする
- **トークンのscopeと権限。** デバイス認可のトークンの権限は、利用者と同じである。エージェントごとに絞る話は、作業単位ごとの資格情報のADRで決める
- **SAに付ける権限の範囲。** IAMの権限付与系ツール（ロールの付与、SAの作成）の範囲、つまりSAが自分の権限を広げられないことは、未決である。SAに付ける管理ロールの扱いで決める
- **検証の範囲。** Kindで確かめたのは、承認画面の転送、承認API、トークン発行までである。ブラウザでの実ログインと、`golang.org/x/oauth2`のクライアントからの利用は、実装で確かめる

## 追記 (2026-12-16): 実装と確認

- `user_code`は、大文字と数字の一部（`BCDFGHJKLMNPQRSTVWXZ23456789`）の8文字にした。Hydraの既定は大文字と小文字が混じり、手で打ちにくい。有効期限は10分
- 承認画面の拒否は、CLIに伝わらない。Hydraは拒否をデバイス側の状態に反映せず、CLIは期限まで待つ（Kindで確認）。画面で、端末側を止めるように示す
- IPごとの頻度の制限は、`/iam/device/*`はTraefikのログイン用の制限を使う。Hydraを公開する経路（Vultrの構成）では`/oauth2/device/*`にも同じ制限を付けた。Kindの開発構成はHydraをport-forwardで直接出すので、制限は無い
- Kindで確認したこと: 実際のCLIのログイン（`aud=minerva-gateway`、利用者の`principal_id`、リフレッシュ後も同じ）、拒否、誤った`user_code`、別のブラウザでは途中のURLから再開できないこと。この確認では、ログインだけをHydraの管理APIで代行した。その後、所有者がブラウザで両方のCLIのログインに成功した（2026-12-16）
- **残るリスク（RFC 8628 §5.4）**: `minerva-cli`は公開クライアントなので、攻撃者がデバイス認可を始めて承認リンクを送ることはできる。承認されると利用者の全権限が渡る。防ぐのは確認画面（アカウント、コード、警告）だけである。デバイス認可の性質で、ADR-0019の自前実装にもあった
- **ブラウザの無い環境のMCP**: 人が本人としては入れない。ServiceAccountを使う。必要なクライアントが現れたら、戻り先の代わりになる防御と併せて、窓口の許可を検討し直す
