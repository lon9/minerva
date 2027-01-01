# ドキュメントポータル 設計

テナントユーザ・オペレータそれぞれに、SDK/CLI/MCPサーバの使い方とリファレンスを提示する仕組みの設計をまとめる。サーフェスごとの生成方針は[ADR-0037](../adr/0037-reference-docs-generated-per-surface-not-via-unified-generator.md)、配信方針(既存Web Consoleへの組み込み・公開ルート化)は[ADR-0038](../adr/0038-docs-portal-served-as-public-route-in-existing-consoles.md)を参照。

## 1. 位置付けとスコープ

- 対象読者は2種類。[ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md)が確立した区分と同じく、**テナントユーザ**(`web/console`を使う一般利用者)と**オペレータ**(`web/operator-console`を使う運用者)。
- 対象サーフェスは4つ。API(gRPC/Connect)・CLI(`minerva`/`minerva-operator`)・MCPサーバ(`mcp-adapter`)・SDK(`sdk/go`)。
- **リファレンス(RPC一覧・CLIフラグ・MCPツールのスキーマ・SDK関数シグネチャ)は`proto/paas/**/*.proto`を単一の情報源として可能な限り自動生成する**([ADR-0037](../adr/0037-reference-docs-generated-per-surface-not-via-unified-generator.md))。サービス・RPCが増えるたびに手でドキュメントを追記する運用は避ける。
- **Getting Started・典型的なワークフローのような説明文(prose)は自動生成の対象外**とし、`web/packages/docs-content/content/`配下に手書きで置く。protoにもCobraのCommand定義にも存在しない情報なので、これは最初から人手で書く前提とする。
- ドキュメントポータルは新しいサービスとして独立させず、既存の`web/console`・`web/operator-console`に組み込む([ADR-0038](../adr/0038-docs-portal-served-as-public-route-in-existing-consoles.md))。

## 2. リポジトリ構成

```
/proto/paas/
  # (変更なし。API生成の情報源)
/cli/
  /cmd/minerva-docgen/
    main.go              # cobra/doc.GenMarkdownTree(cli/cmd/minervaのrootCmd) の実行エントリポイント
/cli-operator/
  /cmd/minerva-operator-docgen/
    main.go              # 同上(cli-operator/cmd/minerva-operatorのrootCmd)
/services/mcp-adapter/
  /protomcp/
    protomcp.go           # (変更) ResolveTools(files, audience) を RegisterAll から切り出し、公開関数にする(3.3節)
  /cmd/mcp-docgen/
    main.go               # protomcp.ResolveTools の結果をTenant/Operator別にJSON出力する
/web/packages/
  /docs-content/           # 新規の共有パッケージ(既存のui/api-client/authと同じ位置付け)
    package.json
    /generated/            # 生成物置き場。Git管理下、`make docs`実行のたびに上書きされる。手編集しない
      /api/                 # buf.gen.yamlのdocプラグイン出力(サービス/メッセージ単位のMarkdown)
      /cli/                 # minerva-docgenの出力
      /cli-operator/        # minerva-operator-docgenの出力
      /mcp/
        index.json           # 全ツールの name と operator_only (一覧用)
        tools/<name>.json    # ツール1件の descriptor (開いた時に遅延ロード)
      /sdk/                 # go doc -allの出力(パッケージ単位のテキスト)
    /content/               # 手書きのガイド文書(Getting Started等)。生成対象外
      getting-started-tenant.md
      getting-started-operator.md
    /src/
      index.ts              # generated/・content/を読み込みやすい形でexportするエントリポイント
      types.ts               # ドキュメントエントリの共通型(4.2節)
/web/console/src/features/docs/
  index.tsx                # /docs/* ルートのフィーチャーエントリ(Tenant audienceでフィルタ)
/web/operator-console/src/features/docs/
  index.tsx                # 同上(Operator audience、Tenant+Operatorの両方を表示)
/Makefile
  # docsターゲット追加(3.5節)
```

`docs-content`は「生成物の置き場」であり、ロジックを持たない。表示ロジック(レイアウト・ナビゲーション・audienceフィルタ)は各Consoleの`features/docs/`側に置く——ADR-0038の「見た目は各Consoleの既存デザインをそのまま使う」を素直に反映するため、`docs-content`はデータパッケージ、`features/docs`はプレゼンテーション層、という役割分担にする。

## 3. 生成パイプライン([ADR-0037](../adr/0037-reference-docs-generated-per-surface-not-via-unified-generator.md))

### 3.1 API(gRPC/Connect)

`protoc-gen-doc`を[buf.gen.docs-tenant.yaml](../../buf.gen.docs-tenant.yaml)・[buf.gen.docs-operator.yaml](../../buf.gen.docs-operator.yaml)から`scripts/generate-api-docs.sh`が2回実行する(`make docs`)。ファイル名に`platform`を含むproto(`*_platform.proto`/`*_platform_admin.proto`)と`serviceoperator/`はOperator向けとして`generated/api-operator/operator.md`へ、それ以外は`generated/api/index.md`へ出力する。

**Operator向けの内容をTenant Web Consoleのバンドルに入れない**(2026-10-23): 表示側のフィルタだけではOperator向けdocのチャンクがTenantにも配信されてしまうため、生成物と`docs-content`のエントリポイントを物理的に分ける。CLI(`cli-operator`)・SDK(`sdk-operator`: `operator`と`*platform*`パッケージ)・MCP(`mcp/{tenant,operator}/`)・ガイド(`content-operator/`)も同様。`@minerva/docs-content`の`listDocs()`はTenant向けのみ、`@minerva/docs-content/operator`の`listOperatorDocs()`がOperator向けのみを返し、web/consoleは前者だけ、web/operator-consoleは両方をimportする。

### 3.2 CLI(`minerva`/`minerva-operator`)

`cli/cmd/minerva-docgen/main.go`は、`cli/cmd/minerva`が組み立てる`*cobra.Command`ツリーをそのまま受け取り、[`cobra/doc.GenMarkdownTree`](https://pkg.go.dev/github.com/spf13/cobra/doc)を呼ぶだけの薄いエントリポイントにする。

```go
// cli/cmd/minerva-docgen/main.go の骨格
func main() {
    root := minervacmd.NewRootCommand() // cli/cmd/minerva の rootCmd 構築ロジックを関数として切り出して再利用
    if err := doc.GenMarkdownTree(root, "web/packages/docs-content/generated/cli"); err != nil {
        log.Fatal(err)
    }
}
```

`cli/cmd/minerva/main.go`側が現状`rootCmd`をどう構築しているかにより、`NewRootCommand() *cobra.Command`のような形で切り出しが必要になる場合がある(実装時に確認)。`cli-operator/cmd/minerva-operator-docgen`も同じパターン。

### 3.3 MCPツール

[ADR-0035](../adr/0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)の`protomcp.RegisterAll`は、内部で「`protoregistry.Files`を走査してツール定義(名前・スキーマ・destructive等)を解決する」処理と「解決したツールを`mcp.Server`に登録する」処理を一体で行っている。前者を`ResolveTools(files *protoregistry.Files, audience Audience) ([]ToolDescriptor, error)`として公開関数に切り出し、`RegisterAll`はその結果を`Server.AddTool`に渡すだけにする。

```go
// services/mcp-adapter/protomcp/protomcp.go (変更後の骨格)
type ToolDescriptor struct {
    Name          string
    Description   string
    InputSchema   json.RawMessage
    Destructive   bool
    OperatorOnly  bool
}

func ResolveTools(files *protoregistry.Files, audience Audience) ([]ToolDescriptor, error) { /* ADR-0035の解決ロジック */ }

func RegisterAll(server *mcp.Server, cc grpc.ClientConnInterface, files *protoregistry.Files, audience Audience) error {
    tools, err := ResolveTools(files, audience)
    // ... server.AddTool(...) でツールごとに登録(呼び出しはcc.Invokeへ委譲、ADR-0035のまま)
}
```

`services/mcp-adapter/cmd/mcp-docgen/main.go`は`ResolveTools`をTenant/Operator両方のaudienceで呼び、結果をそれぞれ`web/packages/docs-content/generated/mcp/{tenant,operator}/`(`index.json`と`tools/<name>.json`、`OperatorOnly`で振り分け)にJSON marshalするだけ。`protomcp`のロジックを重複させない。

### 3.4 SDK(Go)

`sdk/go`配下の各サブパッケージ(`auth`・`iam`・`project`・`operator`・`platformadmin`)に対して、標準の`go doc -all`をパッケージ単位で実行し、出力を`scripts/godoc-to-md.awk`でMarkdownへ変換し(見出し・シグネチャのコードブロック化。生テキストのままだとポータルのMarkdown描画で段落が潰れて読めない)、`web/packages/docs-content/generated/sdk/<package>.md`に保存する。

```sh
for pkg in auth iam project operator platformadmin; do
  go doc -all ./sdk/go/$pkg | awk -f scripts/godoc-to-md.awk > web/packages/docs-content/generated/sdk/$pkg.md
done
```

### 3.5 `make docs`ターゲット

[Makefile](../../Makefile)に、上記4つを1コマンドにまとめる`docs`ターゲットを追加する。

```makefile
docs: ## 全サーフェスのリファレンスドキュメントを再生成する
	buf generate
	go run ./cli/cmd/minerva-docgen
	go run ./cli-operator/cmd/minerva-operator-docgen
	go run ./services/mcp-adapter/cmd/mcp-docgen
	./scripts/generate-sdk-docs.sh
```

[ADR-0037](../adr/0037-reference-docs-generated-per-surface-not-via-unified-generator.md) Negativeが指摘する「4つの生成手段を個別に把握する必要がある」という負担は、この1ターゲットへの集約で吸収する。CI(既存の`go build`/`go test`と同じワークフロー内)で`make docs`実行後に`git diff --exit-code web/packages/docs-content/generated`を走らせれば、生成物のコミット漏れ(protoやCLIを変更したのにドキュメントを再生成し忘れた場合)を検出できる。CI組み込みの詳細は[docs-portal-implementation-todo.md](../todo/docs-portal-implementation-todo.md)で扱う。

## 4. 配信([ADR-0038](../adr/0038-docs-portal-served-as-public-route-in-existing-consoles.md))

### 4.1 ルーティング

両Console共通で、既存の`RequireAuth`配下ルートとは別に、その外側(`/login`等と同列)に`/docs/*`を追加する。`web/console`の例:

```tsx
// web/console/src/app/router.tsx (変更後の骨格、既存の/login等と同列に追加)
const DocsFeature = lazy(() => import("../features/docs"));

const routes: RouteObject[] = [
  { path: "/", element: <RequireAuth><AppShell /></RequireAuth>, children: [ /* 既存 */ ] },
  { path: "/docs/*", element: <LazyRoute><DocsFeature /></LazyRoute> }, // RequireAuthの外側
  { path: "/login", element: <LazyRoute><LoginPage /></LazyRoute> },
  // ...
];
```

`web/operator-console/src/app/router.tsx`も同じパターンで`/docs/*`を`RequireAuth`の外側に追加する。`lazy`によるコード分割で、`docs-content`(Markdown/JSONを含むため比較的サイズが大きい)がアプリ本体の初回ロードバンドルに含まれないようにする(ADR-0038 Negative)。

### 4.2 データ受け渡し(`docs-content` → `features/docs`)

`web/packages/docs-content/src/index.ts`は、`generated/`・`content/`配下のファイルを走査し、共通の型で公開する。

```ts
// web/packages/docs-content/src/types.ts
export type Audience = "tenant" | "operator";

export interface DocEntry {
  surface: "api" | "cli" | "cli-operator" | "mcp" | "sdk" | "guide";
  audience: Audience | "both"; // "both" は手書きガイド等、audience区分のないもの
  title: string;
  body: string; // Markdown、またはMCPツール一覧はJSONをMarkdown表に変換したもの
}

export function listDocs(): DocEntry[];
```

MCPツール一覧(`generated/mcp/tenant.json`/`operator.json`)は`ToolDescriptor`の配列であり、`OperatorOnly`フィールドをそのまま`DocEntry.audience`の判定に使う([ADR-0038](../adr/0038-docs-portal-served-as-public-route-in-existing-consoles.md) Negativeが指摘する「表示側フィルタとRPC側フラグのズレ」を避けるため、フィルタ条件は生成物由来の値のみを使い、表示側で独自の判定ロジックを持たない)。API/CLI Markdownはファイル単位でaudience情報を持たないため、当面は`"both"`として扱い、Tenant/Operatorで公開範囲を分けたいAPI/CLI(将来増える可能性)が出た場合はADR-0037の生成コマンド側にaudienceタグ付けを追加する(implementation-todoで追跡)。

### 4.3 表示コンポーネント

`web/console/src/features/docs/index.tsx`・`web/operator-console/src/features/docs/index.tsx`は、`docs-content`の`listDocs()`をaudienceでフィルタし、`web/packages/ui`のレイアウトコンポーネント(既存の`AppShell`が使っているものと同じナビゲーション・タイポグラフィのプリミティブ)でMarkdownを描画する。新規のドキュメント専用デザインシステムは作らない(ADR-0038 Decision 5)。Markdownレンダリングには新規の重量級ライブラリを避け、`web/packages/ui`が既に使っているスタックで足りるか確認し、不足があれば軽量なMarkdownレンダラ(例: `marked`)を追加する程度に留める。

## 5. テナント/オペレータの表示範囲

| Console | 表示するAPI/MCP範囲 | 表示するCLI |
|---|---|---|
| `web/console` | `operator_only=false`のRPC・MCPツール([ADR-0036](../adr/0036-mcp-adapter-tenant-operator-audience-split.md)の`AudienceTenant`相当) | `minerva`(CLI)のみ |
| `web/operator-console` | 全RPC・MCPツール(`operator_only`の値によらず、`AudienceOperator`相当) | `minerva`・`minerva-operator`両方 |

SDK(`sdk/go`)はテナント・オペレータで別パッケージに分かれていない([cli-sdk-design.md](./cli-sdk-design.md)・[operator-cli-sdk-design.md](./operator-cli-sdk-design.md)を参照。SDK自体は共通で、CLI側でオペレータ専用コマンドを分離する設計)ため、当面は両Consoleに同じSDKリファレンスを表示する。

## 6. 既存設計との関係

- [ADR-0035](../adr/0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)の`protomcp`パッケージに対する変更(`ResolveTools`の切り出し)は、既存の振る舞い(`RegisterAll`が登録するツール集合)を変えない、内部リファクタリングとして扱う。
- [cli-sdk-design.md](./cli-sdk-design.md) 8.1章・[mcp-adapter-design.md](./mcp-adapter-design.md) 1章が確立した「`sdk/go`を薄く保ち、UX判断はCLI/MCP Adapter側に持たせる」という役割分担は変更しない。ドキュメント生成もこの役割分担に従い、`sdk/go`自体にドキュメント生成用のコードは持ち込まない。
- 実装フェーズは[docs-portal-implementation-todo.md](../todo/docs-portal-implementation-todo.md)を参照。
