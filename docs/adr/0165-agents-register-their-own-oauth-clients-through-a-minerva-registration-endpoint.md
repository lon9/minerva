# ADR-0165: エージェントは、minervaの登録窓口でOAuthクライアントを自分で登録し、client_idを識別に使う

**Date**: 2026-12-15
**Status**: accepted
**Deciders**: リポジトリ所有者（Hydra自身のDCRは公開せず、minervaに窓口を置く方針）。窓口の制約値は提案

## Context

MCPクライアントは1つの固定クライアントを共有するので、監査ログの`client_id`でも、[ADR-0162](0162-mcp-calls-are-rate-limited-per-user-and-client-in-forwardauth.md)の上限でも、エージェントを区別できない。固定にしていたのは、Hydra OSSが動的クライアント登録（DCR、RFC 7591）に対応しないと判断したためだった（[ADR-0034](0034-mcp-adapter-streamable-http-oauth-resource-server.md)のRisks、2026-09-15）。

**この判断は誤りだった。** 2026-12-15にHydra v26.2.0で確かめた。

- 設定`oidc.dynamic_client_registration.enabled`が無効なときだけ、`/oauth2/register`は404（本文は`Dynamic registration is not enabled.`）を返す。GitHubのv26.2.0のタグにも同じ設定がある
- 有効にすると、`POST /oauth2/register`は201でクライアントを作る
- ただし、そのままでは使えない。(1) discoveryに`registration_endpoint`が出ないので、MCPクライアントは登録先を見つけられない。(2) 認証なしで、任意の`scope`（`iam.admin`）と`audience`（`minerva-gateway`）を持つクライアントを作れた

## Decision

1. **HydraのDCRは有効にしない。** minervaが、RFC 7591の登録窓口`POST /register`を持つ。窓口はiam-adminに置き、Hydraの管理APIでクライアントを作る
2. `registration_endpoint`は、Hydraの設定`webfinger.oidc_discovery.client_registration_url`にminervaの窓口のURLを入れて、Hydra自身のメタデータに出す（Hydra v26.2.0のKindで、DCRを無効のまま出ることと、`/oauth2/register`が404のままであることを確認、2026-12-15）。メタデータを差し替えるコードやTraefikの経路は要らない。MCPアダプタのprotected resourceのメタデータは、今までどおりHydraのissuerを指す
3. 窓口は、次の条件を満たす登録だけを受け付け、それ以外は`invalid_client_metadata`で拒否する。値は窓口が決め、要求の値は使わない
   - 公開クライアントのみ（`token_endpoint_auth_method`は`none`、PKCEが所有の証明）
   - `grant_types`は`authorization_code`と`refresh_token`、`response_types`は`code`
   - `audience`は`minerva-mcp`のみ。`scope`はMCPのscopeと`openid`、`offline_access`の範囲
   - `redirect_uris`はloopback（`127.0.0.1`、`[::1]`、`localhost`）のhttp、またはカスタムスキーム。それ以外のhttpsは、窓口の設定で許可したものだけ
   - `client_name`は128文字まで。表示用で、信頼の根拠にはしない

   ただし、次の2つは拒否せず、落として登録する（RFC 7591 3.2.1。応答に登録した値を返す。2026-12-16決定）。VS Codeが、使い分けの候補として両方を送るためである
   - `grant_types`の`device_code`。許可する値がほかに1つも無ければ拒否する。デバイス認可は与えないまま（[ADR-0166](0166-device-authorization-is-unified-on-hydra-native-rfc-8628-and-mcp-uses-it.md)）
   - 許可していないホストのhttpsの`redirect_uris`。使えるURIが残らなければ拒否する。形として不正なもの（loopback以外のhttp、fragmentなど）は、今までどおり全体を拒否する

   許可ホストのchartの既定値は`vscode.dev`と`insiders.vscode.dev`である（2026-12-16決定）。VS Codeは、ウィンドウがリモート（WSL、SSH、コンテナ）のときloopbackを使えず、`https://vscode.dev/redirect`に戻る。この2つを戻り先にするクライアントは誰でも登録できる。トークンには利用者の同意とPKCEの検証が要る。`vscode.dev/redirect`がコードをどこへ中継できるかは確かめていない。開けない運用は、値を空にする
4. 窓口は認証を求めない（MCPの標準の流れに合わせる）。登録だけでは何もできず、利用者が同意画面で承認するまでトークンは出ない。同意画面は、`client_name`に「未確認のクライアント」と添え、redirect URIを見せる
5. 乱用を抑える。
   - 窓口はTraefikでIPごとの頻度を制限する
   - 24時間以内に同意されなかったクライアントは、掃除役が削除する
   - 利用者ごとに有効なクライアントは最大20個まで。超えると、同意を拒否して理由を示す（古いものを消す手順を添える）。クライアントは最初に同意した利用者のもので、他の利用者の同意は拒否する
   - 30日使われないクライアントは、掃除役が削除する
6. **エージェントの識別は`client_id`で行う。** IAMは登録の時点で「クライアントID、名前、作成日時」を記録し、同意時に利用者を埋め、トークンの発行で最終利用日時を更新する（1時間に1回まで。2026-12-16決定。同意されなかったものの掃除がDBだけで済む）。記録の無いクライアントは同意を拒否する。監査ログの`client_id`は、この記録で名前に引ける。ADR-0162の「利用者と`client_id`の組ごと」の上限は、そのままエージェント単位になる。クライアントを増やして上限を回避されないよう、**利用者あたり全クライアント合算の上限**も足す（1分900回と1時間9,000回。2026-12-16決定）
7. 利用者は、自分のクライアントを一覧し、削除できる（CLI、SDK、Console）。削除は、同意の取り消し（リフレッシュトークンの失効）とHydraのクライアントの削除を行う。発行済みのアクセストークンは検証にHydraを使わないので、期限（10分）まで使える。一覧と削除はMCPツールにしない（エージェントが他のエージェントを消せない）
8. 固定のクライアント（`IAM_ADMIN_MCP_CLIENT_ID`）の事前登録は廃止し、開発環境と`scripts/agent-eval`も窓口から登録する形に直す
9. 同意画面を出さずに承認するのは、設定した自前のクライアント（Web Console、Operator Console、CLI）だけにする。MCPでもそれ以外のクライアントは拒否する

## Alternatives Considered

### Alternative 1: HydraのDCRを有効にして直接公開する
- **Pros**: 設定だけで済む。実装が最も小さい
- **Cons**: `registration_endpoint`がdiscoveryに出ない。認証なしで任意のscopeとaudienceを持つクライアントを作れる（実測）
- **Why not**: 制約を強制できない

### Alternative 2: 固定の1クライアントのまま、Taskの`task_id`で区別する
- **Pros**: OAuthの変更が無い
- **Cons**: トークンも上限も、エージェントでは分かれない。`task_id`を付けない呼び出しは区別できない
- **Why not**: 識別と上限の目的を満たさない

### Alternative 3: 利用者がCLIやConsoleで登録し、`client_id`を手で設定する
- **Pros**: 窓口が認証付きなので乱用の心配が小さい
- **Cons**: MCPクライアントの標準の接続（URLを入れるだけ）にならない。クライアントごとに手作業が要る
- **Why not**: 使いにくく、MCPの仕様の流れから外れる

### Alternative 4: サービスアカウントをエージェントごとに作る
- **Pros**: 権限をエージェントごとに絞れる
- **Cons**: 利用者の代理で動く今のMCPの同意の考え方と変わる。権限の付与と管理が増える
- **Why not**: 識別だけが目的の今回は大きすぎる。権限を絞る話は、作業単位ごとの資格情報のADRで決める

## Consequences

### Positive
- 監査ログと上限が、エージェント単位になる
- 標準のMCPクライアントが、URLだけで接続できる
- Hydraの設定は変わらず、登録の条件を窓口で強制できる

### Negative
- 認証なしの窓口が増える。IP制限、掃除、数の上限で抑える
- 窓口、同意画面、メタデータの公開、掃除役、一覧と削除のRPCを作る必要がある
- 同意画面で、利用者が「どのエージェントか」を名前だけでは確かめられない。名前は申告であり、なりすましができる

### Risks
- **loopbackのポート。** 解決済み。Hydra v26.2.0は、`http://127.0.0.1:5555/cb`で登録したクライアントの、別ポート（6666）の認可要求を受け付けた（Kind、2026-12-16）。RFC 8252のとおり、ポートは登録しなくてよい
- **メタデータの公開。** 解決済み。Hydraの設定で`registration_endpoint`を出す（決定2）。issuerは変わらない
- **権限は変わらない。** クライアントを分けても、トークンの権限は利用者と同じである。エージェントごとに権限を絞る話は、別のADR（作業単位ごとの資格情報）で決める
- 利用者あたり20個、30日、24時間は提案で、運用で見直す
