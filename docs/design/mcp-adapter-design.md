# MCP Adapter 設計

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 3章・4章で定義した「MCP Adapter」(LLMクライアント向けにMCP(Model Context Protocol)でControl Plane APIを公開する薄い変換層)の設計をまとめる。転送方式・認証モデルの決定理由は[ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md)、破壊的操作の確認方式は[ADR-0033](../adr/0033-mcp-adapter-reuses-cli-sdk-auth-via-stdio-first.md) Decision 3、ツールのproto駆動自動生成は[ADR-0035](../adr/0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)、Tenant向け/Operator向けリスナーの分割は[ADR-0036](../adr/0036-mcp-adapter-tenant-operator-audience-split.md)を参照。準拠するMCP仕様は2026-07-28版([modelcontextprotocol.io/specification/2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28/))。

## 1. 位置付けとスコープ

- MCP Adapterは[cli-sdk-design.md](./cli-sdk-design.md)が定義した`sdk/go`(`paas.Client`)の上に構築する、CLIと並ぶ**もう1つのSDK利用者**である。CLIが「人間がターミナルで操作する」ためのUXを`cli/pkg/cmdutil`に持つのに対し、MCP Adapterは「LLMがツール呼び出しとして操作する」ためのUX(ツール名・スキーマ・確認フロー)を`services/mcp-adapter`に持つ。どちらも`sdk/go`自体には手を入れない(cli-sdk-design.md 8.1章がもともと想定していた再利用先)
- **MCPツールはprotoのcustom optionとランタイムreflectionから自動生成する([ADR-0035](../adr/0035-mcp-tools-generated-from-proto-via-runtime-reflection.md))。** `.proto`定義に`option (paas.mcp.v1.tool) = {...};`を付与するだけで、対応するRPCが自動的にMCPツールとして公開される。新しいサービス・RPCを追加する際、`services/mcp-adapter`配下に新しいGoコードを書く必要は原則ない
- ただし、RPCとMCPツールが1:1対応にならない方が適切なケース(破壊的操作の確認に個別のdry-run情報が要る、レスポンスの要約が要る等)のために、proto側で`exclude=true`を付与し`services/mcp-adapter/<domain>/tools.go`に手書きする、というエスケープハッチを残す(6章)
- 認可判断はMCP Adapter自身では一切行わない。全てのツール呼び出しは`paas.Client`経由の通常のgRPC呼び出しとしてControl Plane Servicesに届き、各サービスのCheckPermission([iam-service-design.md](./iam-service-design.md))が唯一の認可判断点であり続ける(architecture.md 4章)

## 2. リポジトリ構成

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 6章の案に沿って以下を追加する。

```
/proto/paas/
  /mcp/v1/
    annotations.proto    # (paas.mcp.v1.tool) MethodOptions拡張(ADR-0035)
/services/
  /mcp-adapter/
    register.go           # RegisterAll(server, cc, client) - protomcp.RegisterAllを呼んだ後、各手書きドメインパッケージのRegisterを呼ぶ
    protomcp/
      confirm.go           # elicitConfirm: 破壊的操作の確認ヘルパー(ADR-0033 Decision 3)。自動生成側・手書き側の両方から使う
      protomcp.go          # RegisterAll: protoreflectでサービス定義を走査し、ツールを自動登録する(ADR-0035)
      schema.go             # protoreflect.MessageDescriptor -> JSON Schema変換
      protomcp_test.go
    # 手書きツールは exclude=true のRPC専用。Phase 0時点では手書きツールなし(全RPCがproto option未設定=非公開、必要になり次第optionを付与)
/cmd/
  /mcp-adapter/
    main.go               # エントリポイント。OAuth 2.1 Resource Server(Bearer検証・PRM配信)を起動し、Streamable HTTPでmcp.Serverを起動する
/pkg/
  /tokenverify/
    verifier.go           # services/iam/authz/forwardauth.Verifierを昇格した共有パッケージ(ADR-0034 Decision 2)
```

`services/mcp-adapter`は他の`services/*`(IAM/Project等、gRPCサーバー実装)とは性質が異なる(gRPCクライアント側の変換層)が、依存の向きを揃えるためリポジトリ上の置き場所は既存の`services/`直下に統一する。`cmd/mcp-adapter`はCLIと同じルートGoモジュール(`github.com/lon9/minerva`)に属する。

## 3. 依存ライブラリ

MCPプロトコルの実装には公式Go SDK [`github.com/modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk) (v1.7.0、2026-07-28仕様に完全対応、古い仕様のクライアントへも自動ネゴシエートして後方互換)を使う。`.claude/rules`のdevelopment-workflowの「Research & Reuse」方針どおり、JSON-RPC層・elicitation・Streamable HTTP・OAuth Resource Serverのようなプロトコル細部を自前実装しない。

ツール自動生成には、Go標準の`google.golang.org/protobuf`が提供する`reflect/protoreflect`・`reflect/protoregistry`・`types/dynamicpb`・`encoding/protojson`を使う。新規の外部依存は追加しない。

## 4. 転送方式

| 転送 | Phase | 用途 |
|---|---|---|
| Streamable HTTP (`mcp.NewStreamableHTTPHandler`、OAuth 2.1 Resource Server) | Phase 1(本設計の対象) | Traefik経由でネットワーク公開し、複数クライアントが接続するデプロイ向け。[ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md) |
| stdio (`mcp.StdioTransport`) | 未定(必要になれば追加) | `minerva-mcp-adapter`をローカルサブプロセスとして起動するMCPホスト向け。新規コードを要求しない設計のままであり続けるため、低コストで追加できる([ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md) Decision 1) |

`cmd/mcp-adapter`は同一プロセス内でStreamable HTTPリスナーを2つ起動する([ADR-0036](../adr/0036-mcp-adapter-tenant-operator-audience-split.md)、`cmd/iam-admin`のIamPlatformAdminService第2リスナーと同じパターン)。

| リスナー | 既定ポート(`MCP_ADAPTER_*`) | 公開範囲(Traefik) | 登録されるツール |
|---|---|---|---|
| Tenant | `MCP_ADAPTER_LISTEN_ADDR`(既定`:8443`) | 公開`web` entryPoint(`deploy/helm/traefik/dynamic/mcp-adapter-routers.yml`) | `protomcp.AudienceTenant` — `operator_only=false`のRPCのみ |
| Operator | `MCP_ADAPTER_OPERATOR_LISTEN_ADDR`(既定`:8444`) | 内部限定`internal` entryPoint(`deploy/helm/traefik/dynamic/mcp-adapter-operator-routers.yml`) | `protomcp.AudienceOperator` — 全RPC(`operator_only`の値によらず) |

`internal` entryPointは他のサービスと共有するので、Operator側のrouterは`/`と`/.well-known/oauth-protected-resource`だけに一致させ、`priority`を最下位（1）にする。全パスを受けると、宛先を誤った呼び出しに404ではなくAdapterの403が返る。一致条件を絞っただけでは、Traefikの既定の優先順位は長いルールが勝つので`Host`だけで振り分けるrouterより優先される。そのため`priority`で下げる。

Operatorリスナーは、署名済み`is_operator`クレームを持たないトークンを403で拒否する(ADR-0036決定4の2026-11-19改訂。認可判断ではなく、リスナーの対象外の利用者を入口で断るだけ)。両リスナーとも認証方式(5章)・`paas.Client`構築・`protomcp.RegisterAll`本体は完全に共有し、渡す`audience`とRFC 9728の`resource`値(`MCP_ADAPTER_SELF_URL`/`MCP_ADAPTER_OPERATOR_SELF_URL`)のみが異なる。

## 5. 認証(Phase 1: Streamable HTTP + OAuth 2.1 Resource Server)

[ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md)の通り、MCP Adapter自身がOAuth 2.1 Resource Serverとして振る舞う。

```
接続元: MCPクライアント(Claude Code/Claude Desktop等、Streamable HTTP対応ホスト)
         ↓ (未認証)
1. MCPクライアントがMCP Adapterへ接続 → 401 + WWW-Authenticate: Bearer resource_metadata="https://<mcp-adapter>/.well-known/oauth-protected-resource"
2. MCPクライアントがPRM(RFC 9728)を取得 → authorization_servers に Hydra を発見
3. MCPクライアントがHydraに対しAuthorization Code + PKCEで認可(Web ConsoleがADR-0015で使うのと同じ標準フロー)
4. MCPクライアントが取得したBearerトークン(aud=minerva-mcp、scopeは利用者が同意画面で選んだmcp:read／mcp:write)を付けて再接続
5. MCP Adapterがpkg/tokenverify.Verifierでトークンを検証し、rbac.Principalを得る
6. 検証済みトークンを、そのリクエストが呼ぶRPCにそのまま付ける（`cmd/mcp-adapter`の`forwardRequestToken`と`callerTokenSource`）。`*paas.Client`と`*mcp.Server`はlistenerごとに起動時に作って全利用者で共有し、トークンを持たない。エンドポイントはステートレスで、MCPセッションを持たない（ADR-0034の2026-12-31の更新）
```

`pkg/tokenverify.Verifier`は`services/iam/authz/forwardauth.Verifier`を昇格したものであり、JWT検証ロジック自体(署名・iss/aud/exp・alg許可リスト)は変更しない。`services/iam/authz/forwardauth`側もこのパッケージをimportして使うよう書き換える(ADR-0034 Decision 2)。

```go
// cmd/mcp-adapter/main.go の骨格
verifier := tokenverify.NewVerifier(tokenverify.Config{
    Keyfunc:  jwksKeyfunc, // Hydra JWKS
    Issuer:   hydraIssuer,
    Audience: mcpaccess.Audience, // "minerva-mcp"固定
    AllowedAlgorithms: []string{"RS256"},
})

// listenerごとに起動時に1回。接続は全利用者で共有し、トークンはRPCのctxから取る
client, _ := paas.NewClient(ctx,
    paas.WithEndpoint(controlPlaneEndpoint),
    paas.WithTokenSource(callerTokenSource{}),
)
readOnly := newToolServer(client.Conn(), protomcp.ReadOnlyTools())
readWrite := newToolServer(client.Conn())

handler := mcp.NewStreamableHTTPHandler(func(req *http.Request) *mcp.Server {
    // 401/403は上位のミドルウェアで返し済み
    if hasScope(req, mcpaccess.ScopeWrite) {
        return readWrite
    }
    return readOnly
}, &mcp.StreamableHTTPOptions{Stateless: true})
```

**権限の範囲**（ADR-0034の2026-12-13の更新）。アダプタは`minerva-mcp`のトークンだけを受け付け、`mcp:read`を必須にする。`mcp:write`が無いセッションには読み取りのツールだけを登録する（`protomcp.ReadOnlyTools`）。これは一覧を絞るための処理で、境界は下流の強制（`pkg/mcpaccess`）である。PRMの`scopes_supported`は`mcp:read`、`mcp:write`、`offline_access`。

PRM配信は`go-sdk/auth.ProtectedResourceMetadataHandler`を使い、`/.well-known/oauth-protected-resource`を`http.ServeMux`に登録する。

Traefikルーティング(`deploy/helm/traefik/dynamic/mcp-adapter-routers.yml`、`platform-admin-routers.yml`と同系統)はTLS終端とリバースプロキシのみを行い、既存の`minerva-forwardauth-chain`ミドルウェアは適用しない(ADR-0034 Decision 4——ForwardAuthはConnect/ブラウザ向けの別モデルであり、MCP標準のResource Server自己検証モデルとは異なる)。

**解決済み**: MCPクライアントは、minervaの登録窓口`POST /iam/register`で自分のpublicクライアントを登録する（audienceは`minerva-mcp`だけ。[ADR-0165](../adr/0165-agents-register-their-own-oauth-clients-through-a-minerva-registration-endpoint.md)）。HydraのDCRは、認証なしで任意のscopeを登録できるので有効にしない。固定の1クライアントの事前登録は廃止した。

## 6. ツール一覧とサーフェス設計

### 6.1 自動生成される名前

[ADR-0035](../adr/0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)の通り、ツール名は`name_override`が指定されていればそれを、なければ`<serviceの簡易名>_<methodのsnake_case>`を機械的に連結して導出する。以下は`proto/paas/**/*.proto`に`(paas.mcp.v1.tool)`オプションを付与した場合に自動生成される名前の例(手書き設計時代の`iam_whoami`の命名衝突——`IamAdminService.GetCurrentUser`と`IamPlatformAdminService.WhoAmI`という別サービス・別RPCが同じ名前に対応づけられていた問題——は本設計では発生しない)。

| RPC | 自動導出されるツール名 | `destructive` | `confirm_field` | `operator_only` |
|---|---|---|---|---|
| `IamAdminService.GetCurrentUser` | `iam_admin_get_current_user` | false | - | false |
| `IamPlatformAdminService.WhoAmI` | `iam_platform_admin_who_am_i` | false | - | true |
| `ApplicationPlatformAdminService.ListOrphanedResources` | `application_platform_admin_list_orphaned_resources` | false | - | true |
| `IamPlatformAdminService.ListIdentityProviders` | `iam_platform_admin_list_identity_providers` | false | - | true |
| `IamPlatformAdminService.CreateIdentityProvider` | `iam_platform_admin_create_identity_provider` | true | `id` | true |
| `IamPlatformAdminService.UpdateIdentityProvider` | `iam_platform_admin_update_identity_provider` | true | `id` | true |
| `IamPlatformAdminService.SetIdentityProviderEnabled` | `iam_platform_admin_set_identity_provider_enabled` | true | `id` | true |
| `IamPlatformAdminService.DeleteIdentityProvider` | `iam_platform_admin_delete_identity_provider` | true | `id` | true |
| `ProjectService.ListProjects` | `project_list_projects` | false | - | false |
| `ProjectService.GetProject` | `project_get_project` | false | - | false |
| `ProjectService.CreateProject` | `project_create_project` | false | - | false |
| `ProjectService.DeleteProject` | `project_delete_project`(または`name_override="project_delete"`) | true | `project_id` | false |

`operator_only`は[ADR-0036](../adr/0036-mcp-adapter-tenant-operator-audience-split.md)が追加した`ToolOptions`のフィールドで、Operator向けリスナー(4章)にのみ登録するかどうかを決める。`IamPlatformAdminService`(ADR-0022、CheckPermissionを持たずネットワーク境界のみで保護される)配下のRPCに`(paas.mcp.v1.tool)`を付与する際は、既定で`operator_only: true`にすること。同じ理由で`ApplicationPlatformAdminService`（ADR-0082、孤児CRD一覧）も`operator_only: true`。内部entrypointにしか載らないサービスは`cmd/mcp-adapter/platform_admin_routing.go`の`internalEntryPointServices`にも名前を足すこと（足さないと公開Gatewayへ流れて404になる）。

`ToolAnnotations`の`DestructiveHint`はproto optionの`destructive`フィールドから導出し、「削除・権限剥奪系のみdestructive」とする。`ReadOnlyHint`は、`destructive`でなく、かつRPC名が`Get`/`List`/`Query`/`Peek`で始まる場合だけ`true`にする(`protomcp.go`の`isReadOnlyRPC`)。`Create*`などの非破壊の書き込みは`ReadOnlyHint: false`で、確認は付かない。`ToolAnnotations`はLLM/クライアント側への「ヒント」に過ぎず(go-sdkのドキュメント自身が「信頼できないサーバーからのAnnotationsを元にツール利用を決定するべきではない」と明記する)、実際の安全性はサーバー側の6.2節の確認ロジックと、Control Plane Services側のCheckPermissionが担保する。

### 6.2 破壊的操作の確認フロー

`destructive=true`のRPCは、実行前に`services/mcp-adapter/protomcp/confirm.go`の`elicitConfirm`ヘルパー(ADR-0033 Decision 3、実装は変更しない)を経由する。`protomcp`はこのヘルパーを、`confirm_field`が指すリクエストフィールドの値を使って汎用的に呼び出す。

```go
// elicitConfirm asks the calling human (via the MCP client's native UI) to
// confirm a destructive operation by re-typing the target field's value. It
// returns nil if the user accepted, or a non-nil error describing why the
// operation was aborted (decline/cancel/unsupported client) - callers must
// not proceed to the actual RPC unless err == nil.
func elicitConfirm(ctx context.Context, session *mcp.ServerSession, message, expectedValue string) error
```

`protomcp`内の破壊的操作ハンドラは概ね次の形になる(実装はTDDで先にテストを書く)。

```go
func (r *registrar) callDestructive(ctx context.Context, req *mcp.CallToolRequest, method protoreflect.MethodDescriptor, reqMsg *dynamicpb.Message, confirmField protoreflect.FieldDescriptor) (*mcp.CallToolResult, any, error) {
    value := reqMsg.Get(confirmField).String()
    msg := fmt.Sprintf("%s を実行します。この操作は取り消せません。確認のため %s の値を再入力してください: %s",
        toolName(method), confirmField.Name(), value)
    if err := elicitConfirm(ctx, req.Session, msg, value); err != nil {
        return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil, nil
    }
    respMsg := dynamicpb.NewMessage(method.Output())
    if err := r.cc.Invoke(ctx, fullMethodName(method), reqMsg, respMsg); err != nil {
        return nil, nil, err
    }
    out, _ := protojson.Marshal(respMsg)
    return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(out)}}}, nil, nil
}
```

確認が`decline`か`cancel`で返ったときのエラーには、何も変更していないこと、人の拒否とは限らないこと（人のいないクライアントは自動で取り消す）、再試行せずに残ったリソースを報告することを書く（2026-12-13）。

このテンプレート化された確認メッセージには、手書き設計が想定していた「`GetProject`を事前に呼んでProject名を表示する」ような個別のdry-run情報は含まれない(ADR-0035 Negative)。丁寧な確認UXがどうしても必要なRPCは、6.3節のエスケープハッチで対応する。

### 6.3 手書きツールへのエスケープハッチ

proto側で`exclude=true`を付与したRPCは`protomcp.RegisterAll`の対象から外れる。個別の確認UX・出力整形が必要な場合、[ADR-0033](../adr/0033-mcp-adapter-reuses-cli-sdk-auth-via-stdio-first.md)が元々想定していた手書きパターンを`services/mcp-adapter/<domain>/tools.go`にそのまま書く(6.2節の`elicitConfirm`ヘルパーは共通で使い回せる)。`services/mcp-adapter/register.go`は`protomcp.RegisterAll(...)`を先に呼び、その後で各ドメインパッケージの`Register(...)`を呼ぶ。両者が同じツール名を登録しようとした場合(`exclude`の付け忘れ)を検知するユニットテストを用意する(8章)。

`wait_for_resource`（6.5）は対象の判定がprotoの走査と同じなので、手書きでも`protomcp`に置き、名前は走査の段階で予約する。

### 6.4 elicitation非対応クライアントへのフォールバック

`protomcp.RegisterAll`は、リクエストの`ClientCapabilities().Elicitation`を見て、`nil`(elicitation非対応)の場合は`destructive=true`のツールを`tools/list`に含めない([ADR-0033](../adr/0033-mcp-adapter-reuses-cli-sdk-auth-via-stdio-first.md) Decision 3)。読み取り専用ツール・非破壊的ツールは常に公開する。ステートレスなので、2026-07-28より前のプロトコルのクライアントは、`initialize`でelicitationを宣言しても非対応の扱いになる。

### 6.5 待つツール（`wait_for_resource`）

protoから生成しない唯一のツールだが、対象はprotoから決める。名前が`Get`で始まり、応答の`status`に`paas.common.v1.ResourcePhase`の`phase`と`reason`を持つRPCのツールを、`tool`引数の列挙にする。`arguments`は対象のツールと同じ組み立てと検査（必須・非公開の項目）を通る。

| `outcome` | 条件 |
|---|---|
| `SETTLED` | `phase`が終端（`sdk/go/status.Settled`） |
| `BLOCKED` | 人が動くまで進まない（`status.Blocked`の理由、または呼び出し側の次の操作を待つ`AwaitingPromotion`、`AwaitingProvisioning`、`NoWorkloadServiceEnabled`） |
| `GONE` | 読めていたリソースが`NotFound`になった |
| `TIMED_OUT` | `timeout_seconds`（既定・上限50）を過ぎた |

2秒間隔で読む。読み取り専用の注釈を付ける。

読み取りが`Unavailable`か`DeadlineExceeded`で失敗したら、結果を返さず読み続ける（2026-12-16）。時間切れの時点でも失敗が続いていれば、`TIMED_OUT`と古い状態ではなく、そのエラーを返す。呼び出し元が残っているのにサーバーが`Canceled`を返した場合も読み続け、このコードは結果にしない（エージェントは「cancelled」を人の拒否と読むため）。ほかのエラーは直ちに返す。呼び出しの頻度の上限（`ResourceExhausted`）は、読み続けると上限をさらに使うため対象にしない。`Internal`は不具合を表すので対象にしない。

BuildとWorkspaceの`Get`／`List`は、Kubernetes APIサーバーの一時的な失敗（etcdの時間切れ、要求の時間切れ、混雑、停止中）を`Unavailable`で返す（`pkg/kubeerr`）。ネットワークのエラーは以前から`Unavailable`である。書き込みは変えない。成否が分からないまま`Unavailable`を返すと、SDKやエージェントが送り直すためである。

### 6.6 サーバーの説明（`Instructions`）

テナント向けリスナーは、`initialize`の応答に短い説明を返す（`services/mcp-adapter/instructions.go`）。どの目的にどのサービスのツールを使うか、待つツール、削除の確認が取り消されたときの扱いを書く。毎ターン文脈に載るので短く保つ。名前を挙げるツールが登録されていることはテストで確かめる。

## 7. サービス追加時の拡張パターン

新しいサービス(例: Organization Service)を追加する際に必要な作業は、**proto定義への`(paas.mcp.v1.tool)`オプション追加だけ**になる。`services/mcp-adapter`配下に新しいGoパッケージを書く必要はない。

```protobuf
// proto/paas/organization/v1/organization.proto — 新サービス追加時に足す部分
service OrganizationService {
  rpc ListOrganizations(ListOrganizationsRequest) returns (ListOrganizationsResponse) {
    option (paas.mcp.v1.tool) = {};
  }
  rpc DeleteOrganization(DeleteOrganizationRequest) returns (DeleteOrganizationResponse) {
    option (paas.mcp.v1.tool) = { destructive: true, confirm_field: "organization_id" };
  }
}
```

`buf generate`を再実行し、`cmd/mcp-adapter`が起動時に`protoregistry.GlobalFiles`を再走査すれば(生成された`organization`パッケージをどこかでimportしてバイナリにリンクしている限り)、`organization_list_organizations`・`organization_delete_organization`が自動的にツールとして現れる。個別の確認UX・出力整形がどうしても必要な場合のみ、6.3節のエスケープハッチ(`exclude=true`+手書きパッケージ)を使う。

## 8. テスト戦略

[cli-sdk-design.md](./cli-sdk-design.md) 10章と同じ3層構成のうち、Phase 1で書くのはUnit層のみ(Integration/E2Eは実MCPホストとの結合が必要になった時点で追加)。

| 層 | 対象 | 手法 |
|---|---|---|
| Unit(`protomcp`のツール導出) | `services/mcp-adapter/protomcp` | テスト用の小さな`.proto`(または既存`proto/paas/project/v1`)を使い、期待するツール名・JSON Schema・destructive/confirm_fieldの扱いをgoldenテストで検証する。`exclude=true`のRPCが登録されないこと、名前衝突時にエラーになることも検証する |
| Unit(RPC呼び出し・elicitation確認) | `protomcp`の`Invoke`パス、`protomcp/confirm.go` | `mcp.NewInMemoryTransports()` + `mcp.ClientOptions.ElicitationHandler`でaccept/decline/cancelをシミュレートし、対応するRPC(bufconnまたはスタブgRPCサーバー)が呼ばれる/呼ばれないことを検証する |
| Unit(`pkg/tokenverify`) | `pkg/tokenverify.Verifier` | 昇格前の`services/iam/authz/forwardauth`テストをそのまま移設。既存のForwardAuthハンドラ側は`pkg/tokenverify`を使うよう書き換えた上でリグレッションを確認する |
| Integration | `cmd/mcp-adapter`の起動・PRM配信・Bearer検証・Traefikルーティング | 実Hydraコンテナ(`db/dbtest`と同様の`testcontainers-go`)を使い、Authorization Code + PKCEで実際にトークンを取得しMCP Adapterに接続できることを確認する。AGENTS.mdのDocker/WSL2制約が適用される層 |

## 9. 未決定・要検討事項

- Hydra OSSがRFC 7591 Dynamic Client Registrationに対応しているか([ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md) Risks)。実装のPhase 0で確認し、非対応ならCLIと同様の事前登録public クライアントにフォールバックする → 解決済み。既定で無効だった（[ADR-0165](../adr/0165-agents-register-their-own-oauth-clients-through-a-minerva-registration-endpoint.md)、proposed）。
- `proto/paas/**/*.proto`の既存RPCへの`(paas.mcp.v1.tool)`オプション付与は、[mcp-adapter-implementation-todo.md](../todo/mcp-adapter-implementation-todo.md)でサービスごとに段階的に進める(Goコードではなくproto定義の変更のみ)
- ツール呼び出しの監査ログ(誰が・どのツールを・いつ呼んだか)をAudit Service([control-plane-architecture.md](../architecture/control-plane-architecture.md) 3章、実装済み)とどう連携するか。**決定済み(2026-09-21、[audit-log-design.md](./audit-log-design.md) 7章)**: MCP Adapter自身はイベントを送らない(信頼済みシステムサービスにすると権限が強すぎるため)。変更操作はバックエンドがユーザー本人の操作として記録し(Adapterはトークンをそのまま渡す)、トークンの`client_id`をイベントの`metadata`に記録して、MCP経由かどうかを事後に判別できるようにする
- stdio転送の追加時期。ローカル開発用途の需要が明確になった時点でYAGNIの範囲を外れる([ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md) Decision 1)
