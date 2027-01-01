# ADR-0037: テナント/オペレータ向けリファレンスドキュメントは、サーフェスごとに既存ツールから生成し、統一ドキュメント生成基盤は新設しない

**Date**: 2026-09-15
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[control-plane-architecture.md](../architecture/control-plane-architecture.md)が前提とする通り、Control Plane Servicesは今後サービス数・RPC数が増えていく。テナントユーザ・オペレータの双方に、SDK([cli-sdk-design.md](../design/cli-sdk-design.md)、[operator-cli-sdk-design.md](../design/operator-cli-sdk-design.md))・CLI(`minerva`/`minerva-operator`)・MCPサーバ([mcp-adapter-design.md](../design/mcp-adapter-design.md))それぞれの使い方とリファレンスを提示したいが、サービスが増えるたびに手作業でドキュメントを更新する運用は、[ADR-0035](0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)が指摘したのと同種の問題(実装とドキュメントの乖離、線形に増えるメンテナンス負荷)を招く。protoを単一の情報源として、可能な限り自動生成したい。

4つのサーフェス(gRPC/Connect API・CLI・MCPツール・Go SDK)は、それぞれ性質が異なる。

- **API**: `proto/paas/**/*.proto`のメッセージ・サービス定義そのものがリファレンス
- **CLI**: `cli/`・`cli-operator/`は[Cobra](https://github.com/spf13/cobra)でコマンドツリーを構築しており、protoではなくCobraの`Command`構造体がリファレンスの情報源
- **MCPツール**: [ADR-0035](0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)により`services/mcp-adapter/protomcp`がランタイムreflectionでツール名・JSON Schemaをprotoから直接導出する
- **Go SDK**(`sdk/go`): protoラッパーのGodocコメント自体がリファレンス

これら4つを1つの共通ドキュメント生成基盤(例えば独自の`protoc-gen-docs`プラグインを新規に書き、CLIやMCPの情報もそこに寄せる)にまとめる案も検討したが、`.claude/rules`のdevelopment-workflowの「Research & Reuse」方針、および過去の技術選定方針([ADR-0035](0035-mcp-tools-generated-from-proto-via-runtime-reflection.md) Alternative 2が「本リポジトリには今まで自前protocプラグインの前例が存在しない」ことを理由に自前プラグインを避けた判断)を踏まえると、CLIやMCPの情報源はそもそもprotoではなくCobraの`Command`構造体・`protomcp`の解決済みツール一覧であり、無理に「まずproto相当の中間表現に正規化してから1つのジェネレータに通す」設計にする理由がない。

## Decision

**サーフェスごとに、その情報源に対して既に存在する標準的なツール/手段でリファレンスを生成する。** 新しい統一ドキュメント生成基盤・独自protocプラグインは作らない。

| サーフェス | 情報源 | 生成手段 | 出力 |
|---|---|---|---|
| API(gRPC/Connect) | `proto/paas/**/*.proto` | [`buf.gen.yaml`](../../buf.gen.yaml)に`protoc-gen-doc`系プラグインを追加し、既存の`buf generate`フローに乗せる | サービス/RPC/メッセージ単位のMarkdown |
| CLI(`minerva`) | `cli/`のCobra `Command`ツリー | [`cobra/doc`](https://pkg.go.dev/github.com/spf13/cobra/doc)の`GenMarkdownTree` | コマンド単位のMarkdown(使用例・フラグ含む、Cobraの`Example`/`Long`フィールドがそのまま反映される) |
| CLI(`minerva-operator`) | `cli-operator/`のCobra `Command`ツリー | 同上 | 同上 |
| MCPツール | `protoregistry.GlobalFiles`(`(paas.mcp.v1.tool)`オプション) | `protomcp`のツール解決ロジック([ADR-0035](0035-mcp-tools-generated-from-proto-via-runtime-reflection.md))を関数として切り出し、`RegisterAll`(実行時登録)と新規の一覧出力コマンド(ビルド時ダンプ)の両方から呼ぶ | ツール名・入力JSON Schema・destructiveフラグ等の一覧(Tenant/Operator audience別) |
| SDK(Go) | `sdk/go`のGodocコメント | 標準の[`go doc`](https://pkg.go.dev/cmd/go#hdr-Show_documentation_for_package_or_symbol)(追加ツール不要) | パッケージ単位のテキスト(Markdownコードブロックとして埋め込む) |

いずれも既存の依存関係の範囲内(`buf`・`cobra`・Go標準の`protoreflect`/`go doc`)で完結させ、新規の外部ツール・ビルドチェーンを追加しない。生成物の置き場所・配信方法は[docs-portal-design.md](../design/docs-portal-design.md)で扱う。

## Alternatives Considered

### Alternative 1: 独自の統一ドキュメント生成基盤(protocプラグイン)を新設し、CLI/MCPの情報もそこに正規化して集約する
- **Pros**: 出力フォーマット・スタイルを1箇所で統一的に制御できる
- **Cons**: CLIのフラグ定義・ヘルプ文言はprotoに存在しない情報であり、正規化のためにはCLI側にも新しいメタデータ層(例: proto風のCLI定義DSL)を追加する必要がある。本リポジトリに前例のない自前protocプラグインの開発・保守コストも発生する
- **Why not**: [ADR-0035](0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)と同じ理由(新しいビルドツールチェーンを増やさない、省リソース優先の技術選定方針)で却下

### Alternative 2: リファレンスは全て手書きし、生成は行わない
- **Pros**: 各サーフェスの説明文を完全に制御できる
- **Cons**: サービス・RPC・コマンド追加のたびに複数箇所を手動更新する必要があり、[ADR-0035](0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)が`iam_whoami`の例で示した「手書き運用はドキュメントと実装の乖離を生みやすい」というリスクをそのまま抱える
- **Why not**: 「サービスが増えていく前提でできる限り自動生成したい」というユーザーの要求に反する

## Consequences

### Positive
- 新しいRPC・CLIコマンド・MCPツールを追加する際、リファレンスドキュメントの更新作業が原則不要になる(各サーフェスの通常の実装作業だけで、次回生成時に反映される)
- 新規の外部ツール・ビルドチェーンを増やさないため、運用コストの増加が最小限で済む
- 4サーフェスが独立した生成パイプラインを持つため、1つが壊れても他のサーフェスの生成には影響しない

### Negative
- 4つの生成手段(buf plugin・cobra/doc・protomcp・go doc)を個別に把握・保守する必要があり、「1箇所を見ればドキュメント生成の全体が分かる」という単純さは失われる。生成コマンドを1つの`make docs`ターゲットに集約することで緩和する([docs-portal-design.md](../design/docs-portal-design.md))
- 生成される出力フォーマットがサーフェスごとに微妙に異なる(buf pluginとcobra/docのMarkdownスタイルの違い等)。配信側([docs-portal-design.md](../design/docs-portal-design.md))で共通のレイアウト・スタイルに正規化する

### Risks
- `protoc-gen-doc`系プラグイン(候補: [`pseudomuto/protoc-gen-doc`](https://github.com/pseudomuto/protoc-gen-doc))がbuf v2のプラグイン実行モデル(`buf.gen.yaml`の`local`プラグイン)と問題なく統合できるかは実装時に確認が必要

## Related

生成物の配置・配信方法は[docs-portal-design.md](../design/docs-portal-design.md)、既存Web Consoleへの組み込み方針は[ADR-0038](0038-docs-portal-served-as-public-route-in-existing-consoles.md)を参照。MCPツール自動生成の基礎設計は[ADR-0035](0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)。
