# ADR-0035: MCPツールはprotoのcustom optionとランタイムreflectionから自動生成し、個別対応が必要なRPCのみ手書きにする

**Date**: 2026-09-14
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[mcp-adapter-design.md](../design/mcp-adapter-design.md) 1章は当初、「RPCとMCPツールは1:1対応とは限らない（破壊的操作の確認、出力の要約等はRPC単位の機械的変換では表現しづらい）」という理由で、MCPツールを`services/mcp-adapter/<domain>/tools.go`にすべて手書きする設計を取っていた。この設計はまだコード化されておらず（`services/mcp-adapter`は空）、見直しが可能な段階だった。

手書き設計の懸念には正当性がある一方で、代償も大きい。Control Plane Servicesは今後サービス数・RPC数が増えていく前提であり（[control-plane-architecture.md](../architecture/control-plane-architecture.md)）、RPCが追加されるたびに対応するMCPツールのGoコードを手で書き足す運用は、長期的には確実にメンテナンス負荷になる。調査の過程で、この懸念を裏付ける実例も見つかった——設計書のツール一覧表は`iam_whoami`という1つの名前に、実際には別サービスの別RPCである`IamAdminService.GetCurrentUser`と`IamPlatformAdminService.WhoAmI`を暗黙に対応づけており、手書き運用がドキュメントと実装の乖離を生みやすいことを示している。

これを解消できないか検討したところ、Goのprotobuf reflection（`google.golang.org/protobuf/reflect/protoreflect`、`google.golang.org/protobuf/types/dynamicpb`）を使えば、RPCメソッドの入力メッセージ定義からJSON Schemaを機械的に構築し、RPC呼び出し自体も汎用的なgRPC `Invoke`で行えることが分かった。この方式であれば、新しいサービス・RPCが`proto/paas/**/*.proto`に追加された時点で、追加のGoコードなしにMCPツールとして自動的に公開できる。

一方、当初の懸念（1:1対応にならないケースがある）は依然として現実であり、これを無視して全RPCを強制的に自動変換すると、以下が失われる。

- 破壊的操作の確認メッセージに、対象リソースの人間可読な詳細（例: `GetProject`を先に呼んで得たProject名をelicitationメッセージに含める）を盛り込む余地
- レスポンスの要約・整形（生のprotoレスポンスをJSONダンプするのではなく、LLMが読みやすい形に加工する）

そこで、**全自動生成をデフォルトにしつつ、個別RPC単位で明示的に除外(`exclude`)して手書きに退避できる**ハイブリッド設計を採用する。

## Decision

1. **新しいカスタムproto option `proto/paas/mcp/v1/annotations.proto`を追加する。** `google.protobuf.MethodOptions`を拡張する形で以下を定義する（拡張番号は50000-99999のprivate-use範囲を使う）。

   ```protobuf
   syntax = "proto3";
   package paas.mcp.v1;
   import "google/protobuf/descriptor.proto";
   option go_package = "github.com/lon9/minerva/proto/paas/mcp/v1;mcpv1";

   extend google.protobuf.MethodOptions {
     ToolOptions tool = 50101;
   }

   message ToolOptions {
     bool destructive = 1;    // trueならelicitation確認を必須にする
     string confirm_field = 2; // destructive=true時、再入力を要求するリクエストフィールド名
     bool exclude = 3;         // trueならこのRPCをMCPツールとして公開しない(手書きで個別対応する)
     string name_override = 4; // 省略時は機械的に導出した名前を使う
   }
   ```

   MCPツールとして公開したい各RPCは、`.proto`定義に`option (paas.mcp.v1.tool) = {...};`を付与する。何も付与しないRPCはMCPツールとして公開されない（optionが未設定＝デフォルトで除外、`exclude`のデフォルト値と同じ挙動になる。「明示的に含める」opt-in方式であり、内部専用RPC等をうっかり公開しない安全側に倒す）

2. **新パッケージ`services/mcp-adapter/protomcp`を追加する。** `protomcp.RegisterAll(server *mcp.Server, cc grpc.ClientConnInterface, files *protoregistry.Files)`は、`files`（通常は`protoregistry.GlobalFiles`——生成済み`*.pb.go`パッケージをimportした時点でGoのprotobufランタイムが自動登録する）を走査し、`(paas.mcp.v1.tool)`オプションを持ち`exclude=false`の全RPCメソッドについて以下を行う。

   - **ツール名の導出**: `name_override`が設定されていればそれを使う。なければ`<serviceの簡易名(Serviceサフィックスを除去しsnake_case化)>_<methodのsnake_case>`を機械的に連結する（例: `ProjectService.DeleteProject` → `project_delete_project`）。動詞とリソース名を賢く分割する処理（例: `project_delete`のような短い名前を自動で作る）は行わない——入力形式の揺れに弱い脆いヒューリスティックになるため。読みやすい短い名前が必要な場合は`name_override`で個別に指定する
   - **入力スキーマの導出**: リクエストメッセージの`protoreflect.MessageDescriptor`を再帰的に歩き、JSON Schemaを機械的に構築する（scalar型→string/integer/number/boolean、enum→string+enum値の列挙、message→ネストしたobject、repeated→array、map→additionalPropertiesを持つobject）
   - **RPC呼び出し**: `dynamicpb.NewMessage(method.Input())`で動的にリクエストメッセージを構築し、ツール呼び出しの生JSON引数を`protojson.Unmarshal`で流し込んだ上で、`cc.Invoke(ctx, fullMethodName, req, resp)`により汎用的に呼び出す。サービスごとのGoコード（スタブの型に依存したコード）は一切書かない
   - **レスポンス**: `protojson.Marshal`でJSON化し、そのままツール結果のテキストコンテンツとして返す。レスポンスの要約・整形は行わない
   - **破壊的操作の確認**: `destructive=true`の場合、既存の`services/mcp-adapter/confirm.go`の`elicitConfirm`ヘルパー（[ADR-0033](0033-mcp-adapter-reuses-cli-sdk-auth-via-stdio-first.md) Decision 3、変更なし）を呼ぶ。確認メッセージは`confirm_field`が指すリクエストフィールドの値を使って機械的に生成する（例:「`project_delete_project`を実行します。確認のため`project_id`の値を再入力してください: `<値>`」）。手書き設計が想定していた「`GetProject`を事前に呼んでリソース名を表示する」ような、個別のdry-run情報は含まれない

3. **`services/mcp-adapter/<domain>/tools.go`という手書きパターンは、`exclude=true`が付与されたRPC専用のエスケープハッチとして維持する。** bespoke dry-run情報や出力の要約がどうしても必要なRPCは、proto側で`exclude=true`を明示し、対応する手書きツールを`services/mcp-adapter/<domain>/tools.go`に書く。`services/mcp-adapter/register.go`は`protomcp.RegisterAll(...)`を先に呼び、その後で各ドメインパッケージの`Register(...)`を呼ぶ。両者が同じツール名を登録しようとした場合（`exclude`の付け忘れ）を検知するユニットテストを用意する

4. **既存の`iam_whoami`命名の曖昧さは、本設計により自然に解消される。** `IamAdminService.GetCurrentUser`と`IamPlatformAdminService.WhoAmI`は別々の名前（例: `iam_admin_get_current_user`、`iam_platform_admin_who_am_i`、または`name_override`での明示的な命名）で独立して公開される

## Alternatives Considered

### Alternative 1: 当初案のまま全ツールを手書きする
- **Pros**: 各ツールのUX（確認メッセージ・出力整形）を完全に制御できる
- **Cons**: サービス・RPC数の増加に比例してメンテナンス負荷が線形に増える。手書きゆえのドキュメントと実装の乖離（`iam_whoami`の例）も起きやすい
- **Why not**: ユーザーの「サービスが増えたときの対応を楽にしたい」という要求に反する。今回発見した命名の乖離自体が、手書き運用のリスクを示す実例になっている

### Alternative 2: `protoc-gen-mcp`のような新規protocプラグインをビルド時コード生成として導入する
- **Pros**: 生成されたGoコードが静的に存在するため、型安全性の恩恵を受けられ、`go build`時点で不整合を検出できる。`buf generate`の既存フロー（`protoc-gen-go`・`protoc-gen-go-grpc`・`protoc-gen-connect-go`と同様の枠組み）にそのまま乗せられる
- **Cons**: この4種類目の生成コードのメンテナンス、`buf.gen.yaml`の変更、新規プラグインバイナリのビルド・配布という新しい運用コストが発生する。本リポジトリには今まで自前protocプラグインの前例が存在しない
- **Why not**: ランタイムreflection方式でも「新サービス追加時にGoコードが不要」という目的は同等に達成でき、かつ新しいビルドツールチェーンを増やさずに済む。project全体の技術選定方針（省リソース優先、運用コスト最小化）とも整合する。型安全性の喪失は、`protomcp`パッケージ自体のユニットテスト（スキーマ生成・RPC呼び出しのgoldenテスト）で代替する

### Alternative 3: 全RPCを無条件にMCPツール化する(`exclude`のような除外機構を設けない)
- **Pros**: 設計がシンプルになる
- **Cons**: 内部専用・運用専用のRPC（例: [ADR-0022](0022-iam-platform-admin-network-boundary.md)が公開エントリポイントから隔離した運用専用RPC群）まで無条件にMCPツールとして露出してしまう。個別の確認UXがどうしても必要なRPCに対応する手段もなくなる
- **Why not**: MCPツールとして公開するRPCは明示的なopt-in（optionを付与したRPCのみ）とし、`exclude`による個別除外も残すことで、安全側に倒しつつ元の設計懸念にも対応できる

## Consequences

### Positive
- 新しいサービス・RPCを追加する際、MCPツール対応に必要な作業はproto定義への`option (paas.mcp.v1.tool) = {...};`追加のみになり、`services/mcp-adapter`配下に新しいGoパッケージを書く必要が原則なくなる
- `iam_whoami`のような命名の曖昧さが構造的に解消される（サービス名+メソッド名からの機械的導出のため、常に一意）
- 破壊的操作の確認・除外設定がproto定義自体に明示されるため、「このRPCがMCP経由でどう見えるか」がproto定義を読むだけで分かる

### Negative
- 自動生成されたツールのレスポンスは生のJSON(`protojson.Marshal`)であり、当初の手書き設計が想定していた「LLMが読みやすい形への要約」は行われない。読みやすさが必要なRPCは個別に`exclude=true`にして手書き対応するしかなく、その判断・作業は依然として人手に依存する
- 破壊的操作の確認メッセージも汎用テンプレートになり、手書き設計が想定していた「`GetProject`を事前に呼んでリソース名を表示する」ような、RPCごとの丁寧なdry-run情報は自動生成では得られない。重要な削除系RPCについては`exclude=true`にして手書き確認メッセージを書くことを検討する
- ツール名がデフォルトで`<service>_<method>`の機械的連結になるため、`name_override`を付けない限り、元の設計書が想定していたような短い名前（`project_delete`等）にはならない

### Risks
- MCP Go SDK (`github.com/modelcontextprotocol/go-sdk` v1.7.0)の`Server.AddTool(t *Tool, h ToolHandler)`が、`Tool.InputSchema`への任意スキーマ注入と`json.RawMessage`ベースの未型付けハンドラをサポートすることを前提にしている。この前提はドキュメント調査で確認済みだが、実装時に正確なシグネチャを再確認する必要がある
- `protoreflect`によるJSON Schema構築は、proto3のフィールドが持つ「未設定とゼロ値を区別できない」という性質上、リクエストの必須フィールドをスキーマ上`required`として表現できない（全フィールドを省略可能として扱う）。LLMが必須フィールドを渡し忘れた場合、サーバー側のバリデーションエラーとして検出されることになり、MCPツール呼び出し時点でのスキーマレベルの事前検証はできない

## Related

[mcp-adapter-design.md](../design/mcp-adapter-design.md) 1章・6章・7章の設計をこの決定に基づいて更新する。転送・認証の決定は[ADR-0034](0034-mcp-adapter-streamable-http-oauth-resource-server.md)を参照。破壊的操作の確認方式自体（elicitation）は[ADR-0033](0033-mcp-adapter-reuses-cli-sdk-auth-via-stdio-first.md) Decision 3を変更せず利用する。

## Implementation Note (2026-09-14)

Decision本文が定めたproto packageは当初`minerva.mcp.v1`だったが、実装時に`buf lint`のSTANDARD規約（`PACKAGE_DIRECTORY_MATCH`: packageの各セグメントがモジュールルートからの相対ディレクトリと一致しなければならない）が、design doc 2章が指定する配置先`proto/paas/mcp/v1/`と衝突することが判明した（`minerva.mcp.v1`なら`proto/minerva/mcp/v1/`に置く必要があった）。既存の全proto(`paas.iam.v1`、`paas.project.v1`等)がリポジトリの命名規則として「package `paas.<service>.v1` はディレクトリ`proto/paas/<service>/v1/`に置く」という対応を徹底しているため、design doc側のディレクトリ配置を優先し、package名を`paas.mcp.v1`に変更した。拡張番号(50101)・フィールド定義・opt-in方式・go_packageのGoインポートパスはDecision本文のまま変更していない。本ADR文中および[mcp-adapter-design.md](../design/mcp-adapter-design.md)・[mcp-adapter-implementation-todo.md](../todo/mcp-adapter-implementation-todo.md)の`minerva.mcp.v1`表記はすべて`paas.mcp.v1`に置き換え済み。
