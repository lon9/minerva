# ドキュメントポータル 実装 TODOリスト

[docs-portal-design.md](../design/docs-portal-design.md)を実装可能な単位に分解したもの。[cli-sdk-implementation-todo.md](./cli-sdk-implementation-todo.md)と同じ粒度感(各フェーズがそれ自体でRED→GREEN→REFACTORを回せる単位)にしてある。

## Phase 0: 生成基盤の土台

- [x] `web/packages/docs-content`パッケージを新規作成(`package.json`、`workspace:*`で`web/console`・`web/operator-console`から参照できることを確認) — [設計 2章](../design/docs-portal-design.md#2-リポジトリ構成)
- [x] `web/packages/docs-content/generated/`・`content/`ディレクトリを作成し、`.gitkeep`等でGit管理下に置く
- [x] `Makefile`に空の`docs`ターゲットを追加(以降のフェーズで生成コマンドを積み増す) — [設計 3.5節](../design/docs-portal-design.md#35-make-docsターゲット)

## Phase 1: API(gRPC/Connect)リファレンス生成

[ADR-0037](../adr/0037-reference-docs-generated-per-surface-not-via-unified-generator.md)。

- [x] `protoc-gen-doc`(候補: `pseudomuto/protoc-gen-doc`)がbuf v2の`local`プラグインとして動作することを確認([ADR-0037](../adr/0037-reference-docs-generated-per-surface-not-via-unified-generator.md) Risks)
- [x] `buf.gen.yaml`にdocプラグインを追加し、`buf generate`で`web/packages/docs-content/generated/api/`にMarkdownが出力されることを確認
- [x] `make docs`にこのステップを組み込む

## Phase 2: CLIリファレンス生成

- [x] `cli/cmd/minerva`のrootCmd構築ロジックを`NewRootCommand() *cobra.Command`として切り出し可能か確認し、必要なら切り出す(既存の`cli/cmd/minerva/main_test.go`が壊れないことを確認) — `cli/pkg/rootcmd`(tenant)・`cli-operator/internal/rootcmd`(operator)に切り出し済み。`NewRootCommand(version string)`とversion引数を取るシグネチャにした(ビルド時-ldflags `-X main.version=...`はpackage mainの`version`変数のまま残し、そこから委譲する形)
- [x] `cli/cmd/minerva-docgen/main.go`を追加し、`cobra/doc.GenMarkdownTree`で`web/packages/docs-content/generated/cli/`にMarkdownを出力できることを確認
- [x] `cli-operator/cmd/minerva-operator-docgen/main.go`も同様に追加
- [x] `make docs`に両方を組み込む

## Phase 3: MCPツールリファレンス生成

[ADR-0035](../adr/0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)の実装に依存。

- [x] `services/mcp-adapter/protomcp`から`ResolveTools(files *protoregistry.Files, audience Audience) ([]ToolDescriptor, error)`を公開関数として切り出す — 既存の`protomcp_test.go`(ADR-0035のgoldenテスト)が変更後も通ることを確認し、`RegisterAll`が登録するツール集合に差分がないことを保証する
- [x] `services/mcp-adapter/cmd/mcp-docgen/main.go`を追加し、Tenant/Operator両audienceで`ResolveTools`を呼び、`web/packages/docs-content/generated/mcp/{tenant,operator}.json`に出力する
- [x] `make docs`に組み込む

## Phase 4: SDKリファレンス生成

- [x] `scripts/generate-sdk-docs.sh`を追加(`sdk/go`のサブパッケージを列挙して`go doc -all`を回す) — サブパッケージ一覧はハードコードせず`find sdk/go -name '*.go' | xargs dirname | sort -u`等で動的に検出し、新規サブパッケージ追加時にスクリプト自体の更新が不要になるようにする。`sdk/go/internal/...`はモジュール外からimport不可能なため除外し、ルートパッケージ`sdk/go`自体は`index.md`として含めた(後に`.md`出力へ変更)
- [x] `make docs`に組み込む

## Phase 5: `docs-content`パッケージのデータ層

[設計 4.2節](../design/docs-portal-design.md#42-データ受け渡しdocs-content--featuresdocs)。

- [x] `web/packages/docs-content/src/types.ts`に`Audience`・`DocEntry`を定義(`McpToolDescriptor`も追加)
- [x] `web/packages/docs-content/src/index.ts`の`listDocs()`実装: `generated/api`・`cli`・`cli-operator`をMarkdownファイルとして、`generated/mcp/operator.json`(全ツールのスーパーセット)を`McpToolDescriptor`としてパースしツールごとに1エントリへ変換、`generated/sdk/*.md`(go docをMarkdown変換したもの)を、`content/*.md`を`audience: "both"`のガイドとして、それぞれ`DocEntry`に正規化する単体テスト。Vite `import.meta.glob`で静的バンドル(`docs-content`自体はバンドラを持たないため、これを利用する各Console側のVite/Vitestビルド時に解決される)。**設計からの逸脱**: 4.2節は"API/CLI Markdownは当面audience: bothで扱う"としていたが、`cli-operator`(`minerva-operator`専用CLI)は5章の表で明確にOperator限定と決まっているため、これだけは`audience: "operator"`とした(将来課題として書かれていた"API/CLIの範囲を分けたい要求"とは別に、既に決定済みの区分として扱った)
- [x] `content/getting-started-tenant.md`・`content/getting-started-operator.md`の最初のドラフトを手書きする(CLIインストール手順・`minerva auth login`まで) — README.mdのQuickstart/Operatorセクションをもとに作成

## Phase 6: Web Console組み込み

[ADR-0038](../adr/0038-docs-portal-served-as-public-route-in-existing-consoles.md)。

- [x] `web/console/src/features/docs/index.tsx`: `listDocs()`を`audience !== "operator"`でフィルタし表示する最小実装。`web/packages/ui`の新規`Markdown`コンポーネント(`marked`ベース、4.3節の"軽量なMarkdownレンダラ")を利用
- [x] `web/console/src/app/router.tsx`に`/docs/*`を`RequireAuth`の外側に追加。未ログイン状態で`/docs`にアクセスしてもログイン画面にリダイレクトされないことをテストで確認(既存の`require-auth.test.tsx`と同じ形式。`routes`配列を`export`し`createMemoryRouter`でテスト)
- [x] `web/operator-console/src/features/docs/index.tsx`: 全`DocEntry`を表示(フィルタなし)する最小実装
- [x] `web/operator-console/src/app/router.tsx`に`/docs/*`を`RequireAuth`の外側に追加、同様に未ログインアクセスを確認
- [x] `lazy`によるコード分割ができており、`/docs`にアクセスしない限り`docs-content`のMarkdown/JSONがダウンロードされないことをビルド成果物(chunk分割)で確認 — `pnpm --filter @minerva/web-console build`のdist成果物を検証: 生成ドキュメント特有の文字列("Protocol Documentation"・"SEE ALSO")はlazyチャンク(`index-wfMOU3jL.js`)にのみ含まれ、index.htmlが直接読み込むエントリチャンクには含まれない(`__vite__mapDeps`経由の動的import参照のみ)
- [x] **2026-09-15追記**: ルート登録のみで`AppShell`(左ナビ)にDocsへの導線が無く、ログイン後に`/docs`へ辿り着く手段が無かった(ユーザー報告により発覚)。`web/console/src/app/shell/index.tsx`・`web/operator-console/src/app/shell/index.tsx`双方のナビに`Link to="/docs"`(`t("common.docs")`)を追加、`web/packages/i18n`に`common.docs`キーを追加。クライアントサイド遷移(フルリロードなし)であることをTDDで確認(両Consoleのshellテスト、Operator Console側は新規`shell/index.test.tsx`)

## Phase 7: CI組み込み・ドリフト検出

[設計 3.5節](../design/docs-portal-design.md#35-make-docsターゲット)。

- [x] **2026-09-15解消**: ユーザーの明示的な指示で`.github/workflows/ci.yml`を新規作成(CIパイプライン全体、スコープは意図的にCIのみでCD=実クラスタへのデプロイは含めない)。その`docs-drift`ジョブで`make docs`実行後に`git diff --exit-code web/packages/docs-content/generated`を実行し、生成物のコミット漏れを検出する
  - このチェックを作る過程で、`make docs`自体が非決定的だった(このチェックの前提「同じ入力なら同じ出力」が成立していなかった)ことが判明し、あわせて解消した:
    1. `buf.gen.yaml`の`protoc-gen-doc`がデフォルトの`directory` strategyのため、proto配下の4ディレクトリ(iam/v1・mcp/v1・project/v1・serviceoperator/v1)ごとに並行4プロセス起動され、同じ`api/index.md`に競合書き込みしていた(`buf generate`の`duplicate generated file name "index.md"`警告が実測の手がかり)。どのプロセスが最後に勝つかは実行のたびに変わり、結果として`index.md`は4パッケージ中どれか1つの内容しか反映されない状態だった。`strategy: all`を追加し1回の呼び出しに統一(3回連続実行してバイト完全一致を確認)
    2. `services/mcp-adapter/protomcp.ResolveTools`が`protoregistry.Files.RangeFiles`(反復順序不定)の結果をそのままJSON化していたため、`mcp/{tenant,operator}.json`のツール順序が実行ごとに変わっていた。`ResolveTools`の戻り値を`Name`でソートするよう修正(`TestResolveTools_returnsToolsSortedByName`をRED→GREENで追加、TDD evidence: このコミットの`services/mcp-adapter/protomcp/resolve_test.go`)。`RegisterAll`側(ライブのMCPサーバ登録、順序は無関係)は触っていない
  - 上記2件の根本原因を解消したうえで`make docs`を再実行し、以前から埋まっていた実ドリフト(`api/index.md`が`paas/serviceoperator/v1/service_operator.proto`等を反映できていなかった、`mcp/{operator,tenant}.json`)もあわせて解消済み(ADR等の追跡不要な機械生成物のため、コミット履歴上は本CI追加コミットに含める)

## 未決定・将来課題

- ~~API/CLI Markdownのaudience区分~~ **解消**(2026-10-23、Operator向けのAPI/CLI/SDK/MCP/ガイドを`*-operator`ディレクトリ・`@minerva/docs-content/operator`に分離し、Tenant Consoleのバンドルから除外。Tenantが見られた`Getting started (Operator)`等の漏れの修正。ビルド成果物での不在も確認済み)。旧記述: (現状は`"both"`固定、[設計 4.2節](../design/docs-portal-design.md#42-データ受け渡しdocs-content--featuresdocs))。Tenant/Operatorで見せたいAPI/CLIの範囲を分けたい要求が具体化した時点で、生成コマンド側にaudienceタグ付けを追加する
- Markdownレンダラの選定([設計 4.3節](../design/docs-portal-design.md#43-表示コンポーネント))。`web/packages/ui`の既存依存で足りるか実装時に確認する

---

## レビュー由来の項目（2026-11-17 追加）

Product Experience ReviewとWeb Consoleのデザインレビューから、本書の範囲に当たる項目。正本は [`docs/todo/review-followup-implementation-todo.md`](review-followup-implementation-todo.md) で、状態はそちらで管理する。ここは索引で、本書の既存の項目は変更していない。

- **DOC-06** 入門ガイドを実際のCLIに合わせ、最初のデプロイの通し手順を書く
