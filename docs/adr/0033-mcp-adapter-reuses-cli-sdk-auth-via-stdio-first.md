# ADR-0033: MCP AdapterはPhase 1をstdio転送に限定し、CLI/SDKの認証基盤(`sdk/go/auth`)をそのまま再利用する。破壊的操作の確認にはMCP elicitationを使う

**Date**: 2026-09-14
**Status**: superseded by [0034](0034-mcp-adapter-streamable-http-oauth-resource-server.md)（Decision 1・2の転送・認証方式のみ。Decision 3のelicitation確認方式は引き続き有効）
**Deciders**: lon9, Claude

## Context

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 3章・4章は「MCP Adapter」をLLMクライアント向けの薄い変換層として設計のみ記載しており(`services/mcp-adapter`、`cmd/mcp-adapter`は未実装)、認証方式・破壊的操作の確認方法は「未決定」のまま残されていた。今回、MCP Adapterを実装するにあたり以下2点を決める必要があった。

1. **認証**: LLM(Claude Codeのような対話的ユーザー、および将来の他言語SDK/自動化ツールのようなマシン)からMCP Adapter経由でControl Plane Serviceを呼ぶ際、どのIDの権限で実行するか
2. **破壊的操作の確認**: `DeleteProject`等をLLMがツールとして呼び出そうとした場合、どう人間の確認を取るか(3章に「破壊的操作はdry-run→ユーザー確認→実行の2段階を基本とする」という方針のみ既にある)

MCPの公式仕様(2026-07-28版、[modelcontextprotocol.io/specification/2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization))には転送方式ごとに明確な指針がある。

> Implementations using an HTTP-based transport SHOULD conform to this specification [OAuth 2.1 Resource Server]. Implementations using an STDIO transport SHOULD NOT follow this specification, and instead retrieve credentials from the environment.

つまりstdio転送では、MCP Adapter自身がOAuthクライアント/認可サーバーとの対話ロジックを持つべきではなく、環境(環境変数・ローカルファイル)から資格情報を受け取るのが仕様上の推奨である。一方これは[cli-sdk-design.md](../design/cli-sdk-design.md) 4章がCLI/SDK向けに既に実装済みの資格情報解決ロジック(`sdk/go/auth.Resolver`: 明示指定 > ServiceAccount環境変数 > `minerva auth login`で保存済みのUser資格情報)と設計思想が完全に一致する。同ドキュメント8.1章は元々「SDKはMCP Adapterからも安全に再利用できる薄いライブラリであり続ける」と明記しており、今回の実装はその前提を素直に具体化したものになる。

破壊的操作の確認については、MCP 2026-07-28仕様の`elicitation`機能([modelcontextprotocol.io/specification/2026-07-28/client/elicitation](https://modelcontextprotocol.io/specification/2026-07-28/client/elicitation))がform mode(構造化データをクライアント経由でユーザーに提示・入力させる)を提供しており、公式Go SDK(`github.com/modelcontextprotocol/go-sdk` v1.7.0)は`ServerSession.Elicit(ctx, *ElicitParams) (*ElicitResult, error)`としてこれをラップしている。

## Decision

1. **Phase 1のMCP Adapterはstdio転送のみをサポートする**。Streamable HTTP転送(RFC 9728 Protected Resource Metadataを実装したOAuth 2.1 Resource Server)は、Traefik経由で複数ユーザーが共有する遠隔デプロイのユースケースが実際に必要になった時点のPhase 2以降に先送りする(3章のMCP Adapterのエンドポイント案そのものは変えない)
2. **Phase 1の認証はCLI/SDKの資格情報解決をそのまま再利用する。**具体的には`cmd/mcp-adapter`が`cli/pkg/cmdutil.Factory`(`--profile`フラグ/`MINERVA_PROFILE`環境変数でprofile名を上書き可能)経由で`*paas.Client`を構築する。新しい認証コードは一切書かない
   - 対話的User(Claude Code等をstdio経由のMCPクライアントとして使う利用者)は、事前に`minerva auth login`を実行しておけば、そのUserの権限でMCP Adapterのツール呼び出しが実行される([cli-sdk-design.md](../design/cli-sdk-design.md) 4.1章の優先順位#3)
   - マシン/自動化(他言語SDK経由のツール等、対話的ログインができない呼び出し元)は`MINERVA_SERVICE_ACCOUNT_CLIENT_ID`/`MINERVA_SERVICE_ACCOUNT_CLIENT_SECRET`環境変数でServiceAccountのClient Credentialsを渡す(同4.1章の優先順位#2)。MCPホスト(Claude Desktop等)の設定ファイルで`command`起動時の`env`に設定する運用を想定する
   - どちらの場合もMCP Adapter自身は呼び出し元がUserかServiceAccountかを区別するロジックを持たない。Control Plane Services側のCheckPermission([iam-service-design.md](../design/iam-service-design.md))が唯一の認可判断点であり続け、architecture.md 4章の「認可判断はGatewayではなく各Control Plane ServiceおよびIAM Authzに委譲する」方針をMCP Adapterにもそのまま適用する
3. **破壊的操作(`Delete*`、権限を剥奪する`Revoke*`/`RemoveGroupMember`等)は、実行前にMCP elicitation(form mode)でユーザー確認を取る。**ツールハンドラは`req.Session.Elicit(ctx, &mcp.ElicitParams{...})`を呼び、操作対象・影響範囲を`message`に明記したうえで、確認用の入力(例: 削除対象のリソース名を再入力させる)を`RequestedSchema`で要求する。`ElicitResult.Action != "accept"`の場合は実際のRPCを呼ばず、ツール結果に「ユーザーが確認しなかった」旨を返す
   - elicitationはクライアント側が`elicitation`capabilityを宣言している場合のみ有効(2026-07-28仕様)。宣言していないクライアント(elicitation非対応の機械的呼び出し元)からの接続では、破壊的操作用ツールは`tools/list`に含めない(セッションのClientCapabilitiesを見て登録要否を決める)。これにより「確認を求めたが誰もいない」状態を作らず、対応できないクライアントには単にツールを見せないことでフォールバックする
   - architecture.md 3章の「dry-run→ユーザー確認→実行」は、2段階の別RPC呼び出し(confirm_token方式)ではなく、elicitationという1回のツール呼び出し内で完結するラウンドトリップとして実現する。dry-run相当の情報(削除される付随リソース等)は`ElicitParams.Message`に含める

## Alternatives Considered

### Alternative 1: MCP Adapter自身がDevice Authorization Grant(ADR-0018)を実装し、接続確立時に対話的ログインを行う
- **Pros**: CLIの`minerva auth login`を事前に実行しておく必要がなく、MCP Adapter単体で完結する
- **Cons**: MCP 2026-07-28仕様がstdio転送に対して明確に「SHOULD NOT」と述べているOAuthフローを、わざわざ独自実装することになる。Device FlowはOAuth 2.1 Resource Serverパターンとも異なる独自プロトコル(RFC 8628)であり、MCPクライアント側(Claude Code等)の標準的なOAuthハンドリングとは連動しない
- **Why not**: 既に`minerva auth login`という確立されたUXがあり、CLIでログイン済みの開発者はそのままMCP Adapterも使えるべきという[cli-sdk-design.md](../design/cli-sdk-design.md) 4.1章の設計意図に反する。仕様が明示的に推奨しない方式を選ぶ理由がない

### Alternative 2: 2段階ツール呼び出し(1回目はdry-runとconfirm_tokenだけ返し、2回目に同じtokenを添えて実行)で破壊的操作を確認する
- **Pros**: MCPクライアント側のelicitation capability実装状況に依存せず、どんなMCPクライアントでも動く
- **Cons**: 「確認」が実態としてはLLM自身がconfirm_tokenを次のツール呼び出しに含めるだけになりがちで、人間が本当に確認したかをMCP Adapter側は検証できない(LLMがユーザーに確認せずそのまま2回目を呼ぶ余地が残る)。elicitationはクライアント側のネイティブUIを介するため、この検証不能性がない
- **Why not**: 2026-07-28仕様がelicitationという標準機構を用意した目的そのもの(「サーバーからの要求でクライアントが人間に確認を取る」)に反する回避策であり、公式SDKが提供する機構をあえて使わない理由がない

## Consequences

### Positive
- Phase 1のMCP Adapterは新規の認証コードをゼロで実装できる(`sdk/go/auth`・`cli/pkg/cmdutil`をそのまま呼ぶだけ)。認証ロジックのバグやセキュリティホールを新たに作り込むリスクが最小化される
- `minerva auth login`済みの開発者は追加の手順なしにMCP Adapterを使い始められる
- 破壊的操作の確認がMCPホスト側のネイティブUIに委譲されるため、MCP Adapter自身がターミナル依存の確認プロンプト(CLIの7章相当)を再実装する必要がない

### Negative
- Streamable HTTP転送(遠隔・複数ユーザー共有デプロイ)は本ADRの対象外であり、そのユースケースが必要になった時点で別途OAuth 2.1 Resource Server実装(RFC 9728 Protected Resource Metadata、Hydraをauthorization serverとして指す設定)が必要になる
- elicitation capabilityを宣言しないMCPクライアントからは破壊的操作用ツールが一切見えなくなる。その呼び出し元が実際には安全な自動化コンテキスト(例: 人間がレビュー済みのCI手順)であっても、Phase 1では回避手段を用意しない

### Risks
- MCP Go SDK(`github.com/modelcontextprotocol/go-sdk`)は2026-07-28仕様のリリース直後のバージョン(v1.7.0)であり、破壊的なAPI変更が今後入る可能性がある。依存追加時にバージョンを固定し、更新時はCHANGELOGを確認する運用とする

## Related

このADRは[control-plane-architecture.md](../architecture/control-plane-architecture.md) 3章・4章の「MCP Adapter」行を具体化するものであり、認可判断そのものは変更しない([ADR-0012](0012-fail-closed-authz-with-node-agent-fallback.md)がCheckPermissionの経路を規定する)。認証基盤自体は[ADR-0018](0018-cli-device-authorization-grant.md)・[ADR-0019](0019-iam-admin-bridges-device-flow-to-hydra.md)が確立したものを変更せずに再利用する。詳細設計は[mcp-adapter-design.md](../design/mcp-adapter-design.md)を参照。

## Implementation Note (2026-09-14): Decision 3をmulti round-trip方式に再設計

Decision 3は当初、`req.Session.Elicit(ctx, &mcp.ElicitParams{...})`をツールハンドラ内で同期的に呼び、その戻り値をそのままチェックする実装を想定していた。実装時にRED(`services/mcp-adapter/protomcp`のテスト)がこれを検証したところ、MCP Go SDK v1.7.0はプロトコルバージョン2026-07-28(本ADR・[ADR-0034](0034-mcp-adapter-streamable-http-oauth-resource-server.md)・[ADR-0035](0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)が明示的に準拠を宣言している版)でネゴシエートされたセッションに対し、`ServerSession.Elicit`のようなサーバー起点のJSON-RPCリクエストを**一律禁止**していることが判明した(`assertServerInitiatedRequestAllowed`: `"elicitation/create" cannot be sent while serving a request on protocol version 2026-07-28: return an InputRequests map instead (multi round-trip requests, SEP-2322)`)。これはSEP-2322/SEP-2575が定めた仕様変更で、elicitation/sampling/rootsはすべて「multi round-trip」方式——ツールハンドラが`CallToolResult.InputRequests`に確認要求を載せて返し、クライアントがそれを解決してから同じ呼び出しを`InputResponses`付きで再送する——に統一されている。

この仕様変更を受け、Decision 3の確認フローの**実装方式のみ**を以下のように修正する(「elicitationで確認を取る」という決定自体、および[ADR-0034](0034-mcp-adapter-streamable-http-oauth-resource-server.md) Decision 5「破壊的操作の確認は変更しない」は変わらない)。

- `services/mcp-adapter/protomcp.ConfirmDestructive(req *mcp.CallToolRequest, requestID, message, expectedValue string) (*mcp.CallToolResult, error)`という2段階呼び出し可能な形にする
- 初回呼び出し(`req.Params.InputResponses[requestID]`が未設定)では、確認フォームを`InputRequests`に載せた`*mcp.CallToolResult`を返す。呼び出し元(protomcpのツールハンドラ)はこれをそのままツール呼び出しの結果として返す
- go-sdkの`clientMultiRoundTripMiddleware`(2026-07-28対応クライアント)または`serverMultiRoundTripMiddleware`(旧バージョンクライアント向けのサーバー側フォールバック、内部で`ServerSession.Elicit`を呼ぶ)がこれを解決し、`InputResponses`を設定した**同一の**リクエストでハンドラを再呼び出しする(`req.Params.Arguments`は初回と再呼び出しで同一に保たれるため、確認対象の値を`RequestState`経由で持ち回る必要がない)
- 2回目の呼び出しでは`req.Params.InputResponses[requestID]`を検証し、`(nil, nil)`(確認成功、実RPCへ進んでよい)または`(nil, err)`(拒否/キャンセル/不一致、実RPCを呼んではならない)を返す

`services/mcp-adapter/confirm.go`という別パッケージに置く案(design doc 2章の当初案)も、実装時に`services/mcp-adapter`(protomcpを呼ぶ側)と`protomcp`(confirmヘルパーを呼ぶ側)の間でGoのimport循環になることが分かったため、`ConfirmDestructive`は`services/mcp-adapter/protomcp`パッケージ自身にexported関数として置く。将来`exclude=true`の手書きツールパッケージが必要になった場合は`protomcp.ConfirmDestructive`をそのまま再利用する想定。

[mcp-adapter-design.md](../design/mcp-adapter-design.md) 6.2章のコードスケッチ(`elicitConfirm(ctx, req.Session, msg, value) error`という同期シグネチャ)は本Noteの内容に置き換わるものとして読むこと。
