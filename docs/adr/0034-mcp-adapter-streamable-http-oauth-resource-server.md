# ADR-0034: MCP AdapterのPhase 1をStreamable HTTP転送に変更し、MCP Adapter自身がOAuth 2.1 Resource Serverとなる

**Date**: 2026-09-14
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0033](0033-mcp-adapter-reuses-cli-sdk-auth-via-stdio-first.md)はMCP AdapterのPhase 1をstdio転送に限定し、`sdk/go/auth`の資格情報解決をそのまま再利用することで新規認証コードをゼロにする、と決定した。この判断は、まだ`cmd/mcp-adapter`・`services/mcp-adapter`のどちらにもコードが1行も存在しない設計段階で見直された。

見直しの動機は、実際のユースケースが「ネットワーク経由でMCP Adapterを公開し、複数クライアントから接続する」ことだった点にある。ADR-0033自身のNegativeセクションが認めている通り、これはstdio-firstの設計が想定していなかったシナリオであり、同ADRはこの場合Streamable HTTP + OAuth 2.1 Resource Server実装をPhase 2として先送りするとしていた。

改めて検討すると、stdio-firstを選んだ唯一の根拠（「`sdk/go/auth`をそのまま呼ぶだけで新規認証コードがゼロになる」というコスト最小化）は、**HTTP転送には最初から適用できない**。MCP 2026-07-28仕様は、HTTPベースの転送を使う実装はOAuth 2.1 Resource Serverパターンに準拠すべき(SHOULD)としており、この要件はPhase 1で満たそうとPhase 2まで待とうと同じだけの実装コストがかかる。つまり「今すぐHTTPを作る」ことは「stdioを経由してから後でHTTPを足す」ことに比べて追加コストを生まない。

一方で、このコストは見た目ほど大きくないことも判明した。

- `services/iam/authz/forwardauth.Verifier`（[iam-service-design.md](../design/iam-service-design.md)、Traefikの`ForwardAuth`ミドルウェアが呼ぶJWT検証ロジック）は、JWT署名検証・iss/aud/exp検証を行い、依存が`github.com/golang-jwt/jwt/v5`と`pkg/rbac`のみに閉じた自己完結型の型である。MCP Adapterの受信リクエストを検証するBearerトークン検証ロジックとして、実装をゼロから書く必要はなくこれを再利用できる
- `sdk/go`の`paas.Client`は既に`paas.WithTokenSource(...)`という、任意のトークンソースを注入できる口を持っている（CLIの`sdk/go/auth.Resolver`が実装しているのと同じインターフェース）。MCP Adapterが検証済みのBearerトークンをそのままこの口に渡せば、Control Plane Servicesへの呼び出し部分に新規SDKコードは一切不要になる
- MCPクライアントがトークンを取得する手段も、CLIのDevice Authorization Grant（[ADR-0018](0018-cli-device-authorization-grant.md)、Hydra OSSが同機能を持たないため[ADR-0019](0019-iam-admin-bridges-device-flow-to-hydra.md)で自前ブリッジが必要になった特殊事情）を再利用する必要はない。Web Consoleが[ADR-0015](0015-spa-token-storage-without-bff.md)で既に使っているAuthorization Code + PKCEは、Hydraがネイティブに対応する標準的なOAuth2フローであり、MCPクライアント（Claude Code/Claude Desktop等、Streamable HTTP + OAuth 2.1 Resource Serverに標準対応するホスト）もこれをそのまま使える

## Decision

1. **MCP AdapterのPhase 1はStreamable HTTP転送のみとする。stdio転送はPhase 1のスコープに含めない。** [mcp-adapter-design.md](../design/mcp-adapter-design.md) 4章の転送方式表を更新する。stdio転送は新規コードを一切要求しない設計のままであり続けるため（ADR-0033のDecision 2がそのまま適用できる）、将来ローカル開発用途で必要になった場合は低コストで追加できる
2. **`cmd/mcp-adapter`はMCP Go SDK (`github.com/modelcontextprotocol/go-sdk`)の`mcp.NewStreamableHTTPHandler`でHTTPサーバーを立て、MCP Adapter自身がOAuth 2.1 Resource Serverとして振る舞う。**
   - `/.well-known/oauth-protected-resource`でRFC 9728 Protected Resource Metadataを配信し、`resource`にMCP Adapter自身のURLを、`authorization_servers`にHydraの発行者URLを設定する（`go-sdk/auth`の`ProtectedResourceMetadataHandler`を使う）
   - audienceは既存の固定値`minerva-gateway`をそのまま使う（JWT audience gap修正で確立済みの単一audience設計と一貫させる）。MCP専用のresource-scoped audienceは導入しない（**2026-11-20に覆した。下の「更新」を参照**）
   - 受信したBearerトークンの検証は、`services/iam/authz/forwardauth.Verifier`を`pkg/tokenverify`（新設）に昇格したうえで再利用する。利用者が2つ（既存のForwardAuthハンドラ、新規のMCP Adapter）になった時点でDRY原則上、複製ではなく共有パッケージ化が妥当と判断する。`services/iam/authz/forwardauth`側は`pkg/tokenverify.Verifier`をimportして使うよう変更する
   - 検証に成功したら、そのBearerトークン文字列をそのまま返す`paas.TokenSource`実装（1メソッドの小さな型）を都度構築し、`paas.WithTokenSource(...)`でリクエストスコープの`*paas.Client`を作る。新規SDKコードは追加しない
   - 検証失敗時は`401`を返し、`WWW-Authenticate: Bearer resource_metadata="https://<mcp-adapter>/.well-known/oauth-protected-resource"`ヘッダーを付与する（MCP仕様準拠のクライアント自動探索を可能にする）
3. **MCPクライアントの認可取得は、HydraへのAuthorization Code + PKCEを直接使う。** MCP AdapterはOAuth 2.1クライアント登録・認可コードフローそのものには関与しない（Resource Serverの役割のみを持つ）。Hydraのクライアント登録詳細（Dynamic Client Registrationか、CLIと同様の事前登録済みpublicクライアントか）は「Consequences > Risks」に未解決事項として残す
4. **Traefikには新規ルーター（`deploy/helm/traefik/dynamic/mcp-adapter-routers.yml`、既存`platform-admin-routers.yml`と同系統）を追加するが、既存の`minerva-forwardauth-chain`ミドルウェアは適用しない。** ForwardAuthはTraefikが検証・注入したヘッダーをバックエンドが信頼するモデル（Connect/ブラウザ向け）であり、MCP標準のResource Server自己検証モデルとは異なる。TraefikはMCP Adapterに対して純粋なTLS終端＋リバースプロキシとしてのみ機能する
5. **破壊的操作の確認（[ADR-0033](0033-mcp-adapter-reuses-cli-sdk-auth-via-stdio-first.md) Decision 3、MCP elicitation form mode）は変更しない。** elicitationはtransport非依存の機能であり、Streamable HTTP上でも同じ`elicitConfirm`ヘルパーがそのまま動作する

本ADRは[ADR-0033](0033-mcp-adapter-reuses-cli-sdk-auth-via-stdio-first.md)のDecision 1（転送方式）・Decision 2（認証方式）をsupersedeする。Decision 3（elicitation確認）は変更せず、本ADRからも参照する。

## Alternatives Considered

### Alternative 1: ADR-0033のままstdio-firstを維持し、HTTPはPhase 2に据え置く
- **Pros**: 既存の合意済み設計を変えずに済む。ユーザーが`minerva auth login`済みであれば即座に動く
- **Cons**: 実際のユースケース（ネットワーク公開）に対応できず、結局近いうちにPhase 2として同じOAuth 2.1 Resource Server実装が必要になる。stdio用の実装コードとテストを書いた後、HTTP実装時にほぼ使われなくなる可能性がある
- **Why not**: ユーザーの実際の要求が「今すぐネットワーク公開」である以上、stdioを経由する理由がない。前述の通りHTTP実装のコストはPhase 1で払ってもPhase 2で払っても変わらない

### Alternative 2: Traefikの既存ForwardAuthチェーンをMCP Adapterにも適用し、MCP Adapter自身はBearer検証を行わない
- **Pros**: 新規のBearer検証コード（`pkg/tokenverify`）を書かずに済み、既存のTraefik構成をそのまま流用できる
- **Cons**: MCP仕様が要求する「クライアントが`401`+`WWW-Authenticate: Bearer resource_metadata=...`によってAuthorization Serverを自動発見できる」という振る舞いは、ForwardAuthの現在の実装（Connect/ブラウザ向けに単純な401を返すのみ）にはない。MCP標準クライアント（Claude Code/Claude Desktop等）がこの自動発見フローに依存しているため、ForwardAuthをそのまま流用すると標準MCPクライアントとの相互運用性が壊れる
- **Why not**: MCP仕様準拠を優先し、MCP AdapterがResource Server責務（RFC 9728メタデータ配信、`WWW-Authenticate`応答）を自前で持つ設計を採用する。ただしBearerトークンの検証ロジック自体（JWT署名・claims検証）は`pkg/tokenverify`として共有し、車輪の再発明はしない

### Alternative 3: MCP専用のresource-scoped audienceをHydra側に新設する（2026-11-20に採用へ変更。下の「更新」）
- **Pros**: RFC 8707の意図（audience-restrictedトークンによるconfused deputy防止）により忠実になる
- **Cons**: Hydra側のクライアント登録・トークン発行設定に新しいresource indicator対応が必要になり、CLIやWeb Consoleとは異なるaudience運用が増える。minervaは現在、CLI/SDK/Web Console全てで単一の固定audience（`minerva-gateway`）を使う設計に統一されている
- **Why not**: 既存の単一audience設計との一貫性を優先し、YAGNIとして見送る。MCP Adapterが検証すべきaudienceも既存の`minerva-gateway`のままとする。将来、真に複数リソースサーバー間でトークンを分離する必要が生じた場合に再検討する

## Consequences

### Positive
- Phase 1で実際のユースケース（ネットワーク公開・複数クライアント共有）に直接対応できる
- 新規に書く認証コードは「HTTPリクエストからBearerトークンを取り出し`pkg/tokenverify.Verifier`に渡す」という薄い層と、RFC 9728メタデータ配信ハンドラのみに限定される。JWT検証ロジック自体・`paas.Client`構築ロジックはどちらも既存資産の再利用で完結する
- `pkg/tokenverify`への昇格により、ForwardAuthハンドラとMCP Adapterの両方が同じ検証ロジックを共有し、将来JWT検証にバグが見つかった場合の修正箇所が1箇所になる

### Negative
- stdio転送はPhase 1に含まれなくなるため、`minerva auth login`済みのローカル開発者がstdio経由で即座にMCP Adapterを使う、というADR-0033が想定していたUXはPhase 1時点では提供されない。ブラウザでのAuthorization Code + PKCEフローを経由する必要がある（多くのMCPホストはこのフローを自動的にブラウザで開く形でサポートするため、実運用上の追加手数は限定的と見込むが、実装時に確認する）
- `services/iam/authz/forwardauth.Verifier`を`pkg/tokenverify`に昇格する変更は、既存のForwardAuthハンドラ側のimportパスも書き換える必要があり、MCP Adapter固有の変更にとどまらない

### Risks
- ~~Hydra OSSがRFC 7591 Dynamic Client Registrationに対応しているか未確認。~~ **解決済み(2026-09-15、実装のPhase 0で確認)**: [ADR-0018](0018-cli-device-authorization-grant.md)のRisksの前例通り、Hydra OSS v26.2.0は非対応と実機確認(discoveryに`registration_endpoint`が無く、`/oauth2/register`・`/connect/register`とも404)。予定通りCLIの専用public OAuth2クライアント登録と同じパターンで、`IAM_ADMIN_MCP_CLIENT_ID`/`IAM_ADMIN_MCP_REDIRECT_URLS`によるMCP用固定publicクライアントの事前登録フォールバックを実装した(`cmd/iam-admin/main.go`のRegisterPublicClient呼び出し)。実Hydraコンテナに対する実際のAuthorization Code + PKCE取得〜MCP Adapter接続まで実機で確認済み **2026-12-15に訂正**: 「非対応」は誤りで、既定で無効だっただけである。窓口を置いて登録する方針は[ADR-0165](0165-agents-register-their-own-oauth-clients-through-a-minerva-registration-endpoint.md)（proposed）。
  - **訂正(2026-12-15)**: 「非対応」は誤りだった。`oidc.dynamic_client_registration.enabled`が既定で無効なため、`/oauth2/register`が404になっていた。有効にすると登録できるが、discoveryに`registration_endpoint`が出ず、認証なしで任意のscopeとaudienceを登録できる。固定クライアントは、この判断の結果であり、[ADR-0165](0165-agents-register-their-own-oauth-clients-through-a-minerva-registration-endpoint.md)で窓口を置く形に置き換える
- MCP Go SDKの`mcp.NewStreamableHTTPHandler`・`go-sdk/auth`パッケージ（`ProtectedResourceMetadataHandler`・`RequireBearerToken`）はいずれも2026-07-28仕様のリリース直後のバージョン(v1.7.0)への依存であり、[ADR-0033](0033-mcp-adapter-reuses-cli-sdk-auth-via-stdio-first.md)のRisksが指摘した破壊的API変更のリスクをそのまま引き継ぐ

## 更新（2026-11-20、DES-11）

MCPクライアントは利用者に代わって動く外部のプログラム（AIエージェント等）であり、CLIやWeb Consoleと同じ`minerva-gateway`の全権限を渡す理由が無い。ユーザー判断で次に変更した。

1. **MCP専用のaudience `minerva-mcp` を導入する。** MCP Adapterは`minerva-mcp`のトークンだけを受け入れ、`minerva-gateway`のトークンは拒否する（confused deputy防止）。Adapterが下流のPlatformを呼ぶときの資格情報は、現行どおり受け取ったトークンをそのまま使うのではなく、`minerva-mcp`で許可するRPCだけに絞る範囲（scope）で束縛する。具体的なscope表は実装時にMCPツールの注釈（read-only / destructive）から導出する。
2. **MCPクライアント用のHydraクライアント登録では、同意画面（consent）を有効にする。** 利用者はscope（読み取りだけ／変更を含む）を見て承認する。destructiveなツールの確認（`confirm_field`）は従来どおり必須。
3. 実装はIAM AdminのHydra同意の扱い（IMP-01と共通）と、`ForwardAuth`/`tokenverify`のaudience設定の追加。実装は別タスク。

## 更新（2026-12-13、実装）

2026-11-20の更新を実装した。未定だった下流の呼び方と範囲を、ユーザー判断で次に決めた。

1. **下流がscopeを強制する。** アダプタは受け取ったトークンをそのまま下流に送り、`minerva-mcp`を受け付ける下流が呼べる範囲を絞る。受け付けるのはForwardAuth（IAM Authz）と、内部リスナーの再検証（`caller.ReverifyInterceptor`）だけである。ほかの検証（registryのトークン発行、公開アプリのworkload-auth、ingest）は受け付けない。
2. **呼べるのはMCPツールのRPCだけ。** ツールでないRPC（`AccessSecretVersion`、`InvokeFunction`、ストリームなど）は、scopeに関係なく拒否する。判定表は`pkg/mcpaccess`で、protoの注釈から生成する（テストが一致を確かめる）。
3. **scopeは2段。** `mcp:read`は、名前が`Get`/`List`/`Query`/`Peek`で始まり、破壊的でも`requires_write`でもないRPC。`mcp:write`は全ツール。`requires_write`は、書き込みに使える資格情報を返すRPC（`GetStorageCredentials`）に付ける。`AnalyzeFailure`はLLMの費用がかかるので`mcp:write`が要る。
4. **利用者が同意画面で選ぶ。** 対象は、`minerva-mcp`をaudienceに登録したクライアント。初期値は読み取り。クライアントがMCPのscopeを指定した場合は、それを超えて許可しない。第一者のクライアント（Console、CLI）には聞かない。
5. **利用者用と運用者用のリスナーは同じaudience。** 運用者用は`is_operator`クレームを引き続き要求する。テナント利用者はプラットフォーム系のRPCに届かない。運用者本人のトークンは、内部網に届けばプラットフォーム操作ができる（移行前と同じ）。
6. **アダプタのaudienceは固定。** `MCP_ADAPTER_JWT_AUDIENCE`は廃止した。設定で`minerva-gateway`に戻せると、制限が効かなくなる。

MCPの仕様は、受け取ったトークンを下流に素通しすることを避けるよう求めている。ここでは下流（Gateway）も`minerva-mcp`を受け付ける同じ提供者のResource Serverで、下流自身が範囲を強制するため、素通しを採る。代わりに検討したアダプタでのトークン交換は、下流での強制が同じく要り、部品と往復が増えるので採らなかった。

その結果、MCPトークンでGatewayを直接呼んでも、同意した範囲のツールのRPCしか呼べない。AIサービスはアダプタを経由せず、同じツール定義を自分のプロセス内で動かす（[ai-service-design.md](../design/ai-service-design.md) 8章）。

## 更新（2026-12-16、長期の鍵は発行させない）

MCPのトークンでは、ServiceAccountの`client_secret`を発行も更新もできない（所有者の決定）。鍵は、エージェントのMCPクライアントを削除しても使え続けるため。

- `RotateServiceAccountKey`はMCPツールにしない（ツールでないので、Gatewayを直接呼んでも拒否される）。
- `CreateServiceAccount`は、MCPのトークンでは`skip_client_credentials=true`だけを受け付ける（`PermissionDenied`）。
- `RotateWebhookSecret`もMCPツールにしない（削除系の確認が無く、無人の実行でも秘密が出るため。同日の所有者の決定）。
- DatabaseとKVのパスワードを返すツールは残す。確認の要るもの（`ReadDatabaseCredentials`、`ReadKVCredentials`など）は、人が確認できないと実行されない。

## 更新（2026-12-16、権限を与える操作はMCPから行えない）

次の操作はMCPツールにしない（所有者の決定）。ツールでないので、MCPのトークンでGatewayを直接呼んでも拒否される。CLIとConsoleは変わらない。

- `IamAdminService`の`CreateRoleBinding`、`UpdateCustomRole`、`AddGroupMember`、`ApproveAccessRequest`、`CreateWorkloadIdentityBinding`
- `OrganizationService`の`AddMember`

利用者の権限の範囲（IMP-24）に収まる付与でも、エージェントが他の主体に配った権限は、MCPクライアントを削除しても残る。Workload Identityの紐付けは、`iam.serviceaccount.admin`を持つ利用者のエージェントが、自分のワークロードにそのSAの権限を使わせる経路になる。

- 読み取りと、取り消し（`DeleteRoleBinding`、`RemoveGroupMember`、`RejectAccessRequest`など）は残す。何も与えない作成（`CreateCustomRole`、`CreateGroup`、`CreateServiceAccount`）も残す。
- エージェントが、ロールやWorkload Identityを必要とするワークロードを用意するときは、紐付けと付与を利用者に頼む。
- プロジェクトの作成で作成者が管理者になる、サービスの有効化でそのサービス自身がロールを得る、といった付与先を選べないものは対象外。

## 更新（2026-12-31、エンドポイントをステートレスにする）

Streamable HTTPのエンドポイントを`Stateless: true`にする（Issue #227）。それまではMCPセッションをプロセス内に持ち、sticky routingも無いため、1レプリカに固定していた。2026-07-28のプロトコルのリクエストも、ステートレスでない限りSDKが拒否していた。

- どのレプリカもどのリクエストを処理でき、チャートの既定は2レプリカ。
- `*mcp.Server`（読み取り専用と書き込み可）とControl Planeへの接続はlistenerごとに起動時に作り、全利用者で共有する。利用者のトークンはRPCごとにそのリクエストから取り、無ければRPCは失敗する。
- **2026-07-28より前のプロトコルのクライアントには、破壊的ツールを公開しない**（後退として許容する）。`initialize`のcapabilitiesが次のリクエストに残らず、確認を求められないため。一覧に出ず、直接呼んでもRPCは実行されない。削除はCLIかWeb Consoleで行う。Claude Code 2.1.327は、接続確認の`server/discover`で2026-07-28とelicitationを宣言することを確認した。実クライアントでのツール一覧と削除の確認、他のクライアントは未確認。
- 呼び出しの中断は、接続が切れると実行中のRPCも打ち切る（`PropagateRequestCancellation`）。2026-07-28より前のクライアントには効かず、RPCは自身の期限まで走る。
- GETとDELETEは405になる。サーバー起点の要求・通知は確認以外に使っていない。
- 却下: sticky routing。Traefikの宛先はPodではなくServiceなので固定できず、Podの再起動でセッションも消える。

## Related

[ADR-0033](0033-mcp-adapter-reuses-cli-sdk-auth-via-stdio-first.md)のDecision 1・2をsupersedeする。Decision 3（elicitation）は変更しない。認証基盤自体は[ADR-0018](0018-cli-device-authorization-grant.md)・[ADR-0019](0019-iam-admin-bridges-device-flow-to-hydra.md)・[ADR-0015](0015-spa-token-storage-without-bff.md)が確立したHydra構成を変更せずに利用する。Traefikの役割分担は[ADR-0002](0002-traefik-as-edge-gateway.md)・[ADR-0012](0012-fail-closed-authz-with-node-agent-fallback.md)の既存方針（AuthN/TLSはTraefik、AuthZは各サービス）の範囲内。詳細設計は[mcp-adapter-design.md](../design/mcp-adapter-design.md)を参照。ツールのproto駆動自動生成については[ADR-0035](0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)を参照。

**注記（2026-09-21）**: 監査ログのingest（[ADR-0050](0050-audit-log-ingest-authn-authz.md) Decision 5）のみ、専用audience `minerva-audit-ingest` を使う例外を設けた。audit-writerが全ての信頼済みサービスのトークンの集約先になるという、ingest固有の理由による。本ADRの決定（MCP Adapterを含む他の全サービスは単一audience `minerva-gateway`）は変わらない。
