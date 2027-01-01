# ADR-0152: SDKの対応言語は、Functionのランタイムに合わせてTypeScriptとPythonを先に作り、他は需要が確認できてから決める

**Date**: 2026-12-06
**Status**: accepted
**Deciders**: lon9

## Context

テナント向けSDKは`sdk/go`のみで、他の言語にはない。SDKの対応言語を広げたい。

- APIは[ADR-0014](./0014-connect-rpc-for-browser-api-access.md)のConnect RPCで、スキーマは`proto/paas/**/*.proto`にある。`buf.gen.yaml`は、すでにTypeScript（`protoc-gen-es`）のコードを`web/packages/api-client`へ生成している。
- 生のクライアントは、`buf generate`にプラグインを足せば言語ごとに作れる。手間がかかるのは、その上に載せる層である。Goでは`sdk/go/auth`（device flow、client credentials、Workload Identity、資格情報の保存）、`sdk/go/internal/{dial,paging,poll}`、設定の解決がこれにあたる。言語を増やすたびに、この層をもう一度書いて維持することになる。
- 利用者が書く言語は、実行基盤の対応範囲で決まる。Applicationは、BuildpacksまたはDockerfile（BuildKit）でビルドするため言語を限定しない。Functionは[ADR-0109](./0109-function-model-immutable-versions-http-contract-and-limits.md)でNode.js・Python・Goの3つに限っており、`DeployFunction.runtime`もこの3つである。
- Functionの中からDatabase・PubSub・Storageなどを呼ぶ需要は、Workload Identity（`sdk/go/auth/workloadidentity.go`）が想定している。この場面で使う言語は、Functionのランタイムと一致する。
- リポジトリはPrivateだが、将来OSS化する意向がある。公開（npm・PyPIなど）はこのADRでは決めない。
- 技術選定の基準は「使用リソースを最小化してコスパを最大化する」こと。

## Decision

1. **第1陣はTypeScriptとPython。** Functionのランタイム（Node.js・Python・Go）のうち、SDKがまだ無い2つにあたる。Goは既存のSDKで足りる。
2. **Functionのランタイムは増やさない。** Applicationは言語を限定しないため、増やす対象がない。Functionは、builderの対応確認・エディタ・雛形・`go.sum`の制約など、言語ごとの個別コストが大きい（ADR-0109、[ADR-0114](./0114-function-inline-source-in-build-crd-edited-from-web-console.md)）。
3. **第2陣（Java/Kotlin、C#）は、その言語のアプリを実際に使う利用者が出てから決める。** Rust・Ruby・PHP・Swift・Dartは、個別の要望が出てから判断する。需要が出た言語では、SDKとFunctionのランタイムを同じ議論で決める。
4. **作る範囲は、利用者向けのサービスから。** Application、Function、Database、PubSub、Storage、Notificationなどを先に作る。`*platform`系とOperator向け（`sdk/go/operator`・`platformadmin`）は、需要が出るまで作らない。
5. **薄い層は言語をまたいで挙動をそろえる。** 認証・設定の解決・トークン更新・ページング・待機（poll）の挙動は、言語に依存しないテストデータ（golden fixture）で検証する。実装は各言語の慣習に従い、Goのコードをそのまま移植することはしない。
6. **SDKは、このリポジトリの`pkg/`・`services/`をimportしない。** `sdk/go`の`importconstraint_test.go`と同じ制約を、各言語に同等のテストで課す。
7. **配置は`sdk/typescript`・`sdk/python`。** `sdk/go`と同じリポジトリに置く。生成コードは`buf generate`で作り、手で編集しない。`web/packages/api-client`との共有は、TypeScript SDKの設計で決める。
8. **レジストリへの公開は、このADRの対象外。** OSS化の判断と合わせて、公開するときに別途決める。
9. **開発は1言語ずつ、TypeScriptを先に完了させる。** 薄い層（認証・設定・ページング・待機）の仕様は、現状Goの実装が唯一の実例で、2言語を同時に書くと曖昧な部分を別々に解釈して手戻りになる。golden fixtureも、最初の言語で実装しながら取り出す。Pythonは、fixtureが固まってから同じ順で作る。
10. **Pythonの実装方式を決めるスパイクだけは、TypeScriptと並行して先に行う。** Connect対応クライアントの成熟度（ストリーミング、エラー、インターセプタ、Traefik経由の動作）を確認し、結果を本ADRに追記する。実装の順序と進捗は[sdk-multilang-implementation-todo.md](../todo/sdk-multilang-implementation-todo.md)で管理する。

## Alternatives Considered

### Alternative 1: 最初から6〜7言語を作る
- **Pros**: 利用者の言語を選ばない。
- **Cons**: 薄い層を言語数ぶん書き、APIの変更のたびに全言語を追従させる必要がある。
- **Why not**: 需要の裏付けがない言語まで維持することになり、リソース最小化の基準に反する。

### Alternative 2: Rustを第1陣に入れる
- **Pros**: 性能・安全性を求める利用者に向く。
- **Cons**: Functionのランタイムに含まれない。Connectの公式クライアントは、TypeScriptやKotlinに比べて成熟度が低い。`tonic`（gRPC）を使うと、Traefik経由のConnect・gRPC-Webの扱いが他言語とずれる。
- **Why not**: 第1陣の判断基準である、Functionのランタイムとの一致を満たさない。要望が出てから作れば足りる。

### Alternative 3: SDKを作らず、OpenAPI（Connectの`protoc-gen-connect-openapi`など）を公開して利用者に任せる
- **Pros**: 全言語を一度にカバーできる。
- **Cons**: 認証（device flow、Workload Identity）、ページング、待機の層が利用者の実装になる。体験が言語ごとにばらつく。
- **Why not**: 難しい部分を利用者に渡すことになる。ただしCLI・MCP（[ADR-0033](./0033-mcp-adapter-reuses-cli-sdk-auth-via-stdio-first.md)）はprotoから生成する経路が既にあり、補完として残す。

### Alternative 4: TypeScriptとPythonを同時に開発する
- **Pros**: 両言語が早く揃う。言語差の問題を早く見つけられる。
- **Cons**: 薄い層の仕様がまだ固まっておらず、2言語で別々に解釈して手戻りが起きやすい。golden fixtureを想像で書くことになる。Pythonはクライアントの成熟度の確認も要る。
- **Why not**: 担い手が少なく、並行しても総所要は縮まない。1言語で形にしてから仕様を移すほうが、手戻りが少ない。

### Alternative 5: Functionのランタイムを先に増やす
- **Pros**: 新しい言語の利用者を取り込める。
- **Cons**: builder・エディタ・雛形・サイズ制限をランタイムごとに確認する必要がある。需要を示す根拠がまだない。
- **Why not**: Applicationが言語を限定しないため、需要の大半はそこで満たせる。

## Consequences

### Positive
- Functionのランタイム3つすべてで、SDKからminervaのサービスを呼べるようになる。
- TypeScriptはコード生成が動いているため、最小のコストで始められる。
- 維持する言語を絞るので、API変更の追従コストが抑えられる。

### Negative
- Pythonの提供が、TypeScriptの完了後になる。
- Java/Kotlin・C#などの利用者は、SDKが出るまで生のConnect/gRPCクライアントを使う必要がある。
- 言語ごとに、薄い層の実装が一式増える。golden fixtureの整備が先行する。

### Risks
- **Pythonの実装選択**: Connect対応のPythonクライアントは、TypeScriptより新しい。採用前に、ストリーミング、エラー、インターセプタ、Traefik経由の動作をスパイクで確認する。足りなければ、gRPC（`grpcio`）またはHTTP/JSONで直接呼ぶ方式を比べる。
- **層のずれ**: 言語ごとにトークン更新やリトライの挙動が変わる。golden fixtureと、各言語のe2eで検出する。
- **需要の見誤り**: 第2陣の需要が想定より早く出た場合は、本ADRを更新または置き換える。

## Open Questions

（2026-12-06に3件とも決定。下の「Decisions on Open Questions」を参照。）

## Decisions on Open Questions

2026-12-06に決定した。

11. **TypeScript SDKは独立パッケージ（`sdk/typescript`）にする。** `web/packages/api-client`の上には作らない。`buf.gen.yaml`に専用の出力先を足し、生成コードは2か所に出る。Web Console向けとSDKで、依存と公開範囲を分けられ、OSS化の時に`sdk/typescript`だけを切り出せるため。
12. **対象ランタイムはNode.jsのみ。** device flow・`credentials.json`はNode専用で、Functionの実行環境もNode.js。ブラウザ・Edgeは、`web/packages/api-client`が引き続き担う。
13. **Workload Identityは、環境を検出して自動で使う。** projected tokenのファイルがあれば、明示設定なしで使う。解決順序は、explicit > 環境変数 > Workload Identity > 保存済みServiceAccount > User refresh_token（[sdk-common-behavior.md](../design/sdk-common-behavior.md)）。`sdk/go`の`Resolver`には自動検出が無いため、TypeScriptが先行し、Goも同じ検出を足してfixtureで合わせる。

## Python Spike Result

2026-12-06にKind stackのGateway（`localhost:8000`、Traefik経由）に対して実測した。対象は`ProjectService`（Unary・ページング）と`NotificationService.WatchNotifications`（サーバーストリーム）。

| 観点 | `connect-python`（0.9.0） | `grpcio`（1.86） | HTTP/JSON（`httpx`） |
|---|---|---|---|
| Gateway経由のUnary | 成功（proto・JSON両方）。21件を1件ずつのページングで約90ms | 成功（h2c） | 成功 |
| ストリーミング | サーバーストリームが開通（`async for`） | 未検証（Connect側で足りたため） | 手書きのエンベロープ解析が要る |
| エラー | `ConnectError`の`code`が`Code.UNAUTHENTICATED`など。不正トークンは`unauthenticated` | `grpc.RpcError`（コードの体系が別） | HTTPステータスとJSON本文を自前で写像 |
| インターセプタ | `MetadataInterceptor`・Unary/ストリーム別のインターセプタがある | `grpc.UnaryUnaryClientInterceptor`など | 無し（自前） |
| 非同期モデル | 非同期（`ConnectClient`）と同期（`ConnectClientSync`）が両方生成される | `grpc.aio`が別にある | `httpx`の同期・非同期 |
| タイムアウト | `timeout_ms`が`Connect-Timeout-Ms`になる。`1`で`DEADLINE_EXCEEDED` | `timeout=` | 自前 |
| 生成 | `protoc-gen-connect-python` | `grpc_tools.protoc` | 不要（型は`protobuf`の`json_format`） |

観察した点:

- **Connectで足りる。** TypeScript（`@connectrpc/connect`）と同じプロトコルで、Gatewayの設定（Connect/JSON）をそのまま使える。`grpcio`はGatewayのh2c経路でも動いたが、エラーの体系・インターセプタ・生成物が別になり、TypeScript・Goと揃えにくい。HTTP/JSONはストリーミングとエラーの写像を自作することになる。
- **`connect-python`は0.9.0で、1.0前。** APIが変わる可能性がある。バージョンを固定し、SDK側の公開APIには型を出さない（`xxxClient(client)`の薄い層に閉じる）。
- **クライアント側のタイムアウトの罠。** `asyncio.timeout`でストリームを打ち切ると、`TimeoutError`ではなく`ConnectError(CANCELED)`として見えた。待機ヘルパー（`poll`）の打ち切りは、これを`DeadlineExceeded`相当に写像するテストを書く。
- **生成プラグインの名前。** `grpc_tools.protoc`は`protoc-gen-connect_python`（アンダースコア）を探すが、配布物は`protoc-gen-connect-python`（ハイフン）。`buf generate`の`local:`にパスを渡せば回避できる見込みだが、Phase 6で確認する（未検証）。

**決定: Pythonは`connect-python`（Connectプロトコル）で実装する。** `grpcio`とHTTP/JSONは採用しない（ADR-0152 Decision 9の1言語ずつの方針は変えない）。

## References

- [ADR-0014](./0014-connect-rpc-for-browser-api-access.md)・[ADR-0027](./0027-separate-operator-cli-sdk-and-retire-bootstrap-cli-flags.md)・[ADR-0033](./0033-mcp-adapter-reuses-cli-sdk-auth-via-stdio-first.md)
- [ADR-0109](./0109-function-model-immutable-versions-http-contract-and-limits.md)・[ADR-0114](./0114-function-inline-source-in-build-crd-edited-from-web-console.md)
- [cli-sdk-design.md](../design/cli-sdk-design.md)
- [sdk-multilang-implementation-todo.md](../todo/sdk-multilang-implementation-todo.md)
