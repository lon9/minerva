# ADR-0036: MCP Adapterをテナント向け/オペレータ向けの2リスナーに分割する

**Date**: 2026-09-15
**Status**: accepted
**Deciders**: lon9, Claude

## Context

現在の`services/mcp-adapter`/`cmd/mcp-adapter`は、`protoregistry.GlobalFiles`を走査して`(paas.mcp.v1.tool)`オプション付きのRPCを機械的にMCPツール化する単一のStreamable HTTPリスナーのみを持つ（[ADR-0035](./0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)）。この単一サーフェスは`IamAdminService`/`ProjectService`（[ADR-0017](./0017-operator-authority-separated-from-tenant-rbac.md)が言う「Tenant向け」RPC、`CheckPermission`で保護され公開Traefik entryPointに乗る）と`IamPlatformAdminService`（「Operator向け」RPC、`CheckPermission`を持たずネットワーク境界のみで保護され内部限定entryPointにしか乗らない、[ADR-0022](./0022-iam-platform-admin-network-boundary.md)）を区別せず同じ`tools/list`に混在させる。

現状これが実害になっていないのは、`IamPlatformAdminService`側で`(paas.mcp.v1.tool)`が付与されているのが命名衝突の回帰確認用に追加した`WhoAmI`1つだけだからに過ぎない（`docs/todo/mcp-adapter-implementation-todo.md`）。この先Operator向けRPC（アクセス申請の承認、内部ServiceAccountレジストリ管理等）をMCPツール化していくと、Tenant User(一般利用者)がMCP経由でOperator専用の管理ツールの存在を`tools/list`から知り、呼び出しを試みられてしまう（実行自体は各サービスのCheckPermission/ネットワーク境界で防がれるが、ツールの存在自体が見える時点でADR-0017/0022が意図した「2層の利用者・2つの公開範囲」という設計方針に反する）。

利用者からも「テナントRPCのみ操作できるMCPサーバ」と「テナントRPCおよびオペレータRPCを呼び出せるオペレータ向けMCPサーバ」を分けて用意したいという要求があった。

## Decision

MCP Adapterを、ADR-0022が`cmd/iam-admin`に対して確立した「同一プロセス・別ポートの第2リスナー、公開範囲はTraefikのentryPoint分離で守る」というパターンに倣い、2つのリスナーを持つ構成に変更する。

1. `proto/paas/mcp/v1/annotations.proto`の`ToolOptions`に`bool operator_only = 5;`を追加する。デフォルト`false`（Tenant向け）で、Operator専用RPC（`IamPlatformAdminService`配下等）にのみ明示的に`true`を付与する。
2. `services/mcp-adapter/protomcp.RegisterAll`と`services/mcp-adapter.RegisterAll`に`Audience`引数（`AudienceTenant`/`AudienceOperator`）を追加する。`AudienceTenant`は`operator_only=true`のRPCを登録対象から除外し、`AudienceOperator`は`operator_only`の値に関わらず全てのRPCを登録する（Operatorは「Tenant向けRPC＋Operator向けRPC」の両方を呼べる、という利用者の要求どおり）。
3. `cmd/mcp-adapter`は同一プロセス内に2つのStreamable HTTPリスナーを持つ。既存のTenant向けリスナー（`MCP_ADAPTER_LISTEN_ADDR`、デフォルト`:8443`、`AudienceTenant`で`RegisterAll`）はそのまま公開Traefik entryPoint(`web`)に乗せ続け、新しいOperator向けリスナー（`MCP_ADAPTER_OPERATOR_LISTEN_ADDR`、デフォルト`:8444`、`AudienceOperator`で`RegisterAll`）を追加し、`deploy/helm/traefik/dynamic/mcp-adapter-operator-routers.yml`という別ファイルで内部限定entryPoint(`internal`)にのみ乗せる（`platform-admin-routers.yml`と同じ「公開routers.ymlに絶対混ぜない」パターン、`deploy/helm/traefik/dynamic/mcp_adapter_operator_routers_test.go`で回帰確認する）。
4. トークン検証(Bearer/JWT、`pkg/tokenverify`)はどちらのリスナーも同じロジックを使う。**(2026-11-19改訂)** 加えてOperatorリスナーは、トークンの署名済み`is_operator`クレーム(ADR-0049。DB照会ではない)を必須とし、無いトークンを403で拒否する(`cmd/mcp-adapter`の`operatorScope`)。Kindの実測で、テナント用トークンがOperatorリスナーの`tools/call`まで通っていたため(TST-16 G-35)。Alternative 2が退けたのは`platform_operators`への照会であり、クレームの確認はそれに当たらない。専用のaudienceは、全ファーストパーティクライアントが固定の`minerva-gateway`を使う方針(ADR-0034決定2)を変えHydraのクライアント設定まで広がるため採らなかった。`IamPlatformAdminService`自身がForwardAuthを要求する([ADR-0023](./0023-operator-only-rpcs-on-platform-admin-service.md))のと同じ理由（個人単位の説明責任、ネットワーク境界のみに頼らない多層防御）で、Operatorリスナーも認証を省略しない。両リスナーとも認可判断は一切行わず（[mcp-adapter-design.md](../design/mcp-adapter-design.md) 1章、変更なし）、実際のCheckPermission/ネットワーク境界チェックは常に下流のControl Plane Servicesが担う。
5. `IamPlatformAdminService.WhoAmI`に`operator_only: true`を付与する。今後`IamPlatformAdminService`配下のRPCをMCPツール化する際は、同様に`operator_only: true`を付与するのが既定のルールになる。

## Alternatives Considered

### Alternative 1: Operator向けに完全に別のバイナリ/デプロイ物を用意する
- **Pros**: プロセスレベルでの分離が最も強い
- **Cons**: HTTP/JWT検証まわりの設定・ミドルウェアwiringをもう1セット重複させる必要がある。MCP Adapterはstateless(DBコネクションプール等を持たない)なので、[ADR-0022](./0022-iam-platform-admin-network-boundary.md) Alternative 3がIAM Adminについて却下したのと同じ「対象操作は低頻度で独立スケーリングの必要がない」という理由がここでも当てはまる
- **Why not**: 分離のメリットに対してwiring重複のコストが見合わない。同一プロセス内の別リスナーでも、公開範囲はTraefik entryPointの分離で十分守れる(ADR-0022で実績あり)

### Alternative 2: `tools/list`のフィルタリングだけで対応する(リスナーは1つのまま、接続元によって出し分け)
- **Pros**: 新しいポート・Traefik routerファイルが不要
- **Cons**: 「接続元がTenantかOperatorか」を判定する材料がリスナー単位ではなく個々のBearerトークン(Principal)側にしかなく、それには`platform_operators`テーブルへの問い合わせが必要になる。MCP Adapter自身は認可判断を一切行わない([mcp-adapter-design.md](../design/mcp-adapter-design.md) 1章)という既存方針に反してOperator判定ロジックを新たに持ち込むことになり、しかも単一の公開ポートにOperator向けツール定義(スキーマ・説明文)がそのまま載ってしまう(6.4章のelicitation capability出し分けと同様の「一覧には映るが呼べない」問題が、より機微なOperator向けツールに対して発生する)
- **Why not**: ネットワーク境界による公開範囲の分離という、このリポジトリが[ADR-0022](./0022-iam-platform-admin-network-boundary.md)で既に確立した多層防御パターンを再利用する方が、新しい判定ロジックを持ち込むより一貫性がありコストも低い

### Alternative 3: `operator_only`をprotoオプションではなくサービス単位(package名)で機械的に判定する
- **Pros**: RPCごとにオプションを付け忘れるリスクがなくなる
- **Cons**: `destructive`/`exclude`/`name_override`は全てRPC単位のopt-in([ADR-0035](./0035-mcp-tools-generated-from-proto-via-runtime-reflection.md) Decision 1)であり、audienceだけサービス単位の別ルールにすると`protomcp`の判定ロジックが二重化する。将来Tenant向けサービスの一部RPCだけをOperator専用にしたいケース(逆に、Operator向けサービスの一部だけTenantにも見せたいケース)が出てきた際に対応できない
- **Why not**: 既存の`ToolOptions`と同じRPC単位opt-inパターンに揃える方が学習コストが低く、将来の細粒度化にも対応できる

## Consequences

### Positive
- Tenant UserがMCP経由でOperator専用ツールの存在自体を知ることがなくなる(`tools/list`の時点で除外される)。ADR-0017/0022が確立した「2層の利用者・2つの公開範囲」という設計方針をMCP Adapterにも一貫して適用できる
- `cmd/iam-admin`と同じ「同一プロセス・別ポート・別Traefik entryPoint」パターンを再利用するため、新しい種類のデプロイ構成を増やさない
- 新しいサービス・RPCを追加する際の拡張パターン([mcp-adapter-design.md](../design/mcp-adapter-design.md) 7章)は変わらない — `operator_only`もdestructive/excludeと同じ「proto定義への追記のみ」で完結する

### Negative
- `cmd/mcp-adapter`のwiringコードとTraefik routerファイルがもう1セット増える(ただし`pkg/tokenverify`・`paas.Client`構築・`protomcp.RegisterAll`本体は完全に共有する)
- Operatorリスナー用のOAuth2クライアント/PRMリソースURLがTenantリスナーと別になる(`MCP_ADAPTER_OPERATOR_SELF_URL`)ため、MCPホスト側の接続設定がTenant向け/Operator向けで2種類になる

### Risks
- Traefik routerファイルの設定ミスで`mcp-adapter-operator-routers.yml`が公開`web` entryPointに乗ってしまうと、Operator専用ツールが誰でも一覧・呼び出し可能になる(実行自体は下流のCheckPermission/ネットワーク境界で防がれるが、ツールの存在の秘匿性が失われる)。`platform-admin-routers.yml`向けの既存テスト(`deploy/helm/traefik/dynamic/platform_admin_routers_test.go`)と同種の回帰テストをこの新しいrouterファイルにも追加して緩和する
- 将来誰かが`IamPlatformAdminService`配下の新しいRPCに`(paas.mcp.v1.tool)`を付与する際に`operator_only: true`を付け忘れると、そのRPCがTenantリスナーにも公開されてしまう。design doc・proto定義側のコメントに「`IamPlatformAdminService`配下は`operator_only: true`が既定」であることを明記して緩和する
