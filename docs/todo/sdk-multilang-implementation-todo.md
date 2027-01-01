# SDK 多言語対応 実装 TODOリスト

[ADR-0152](../adr/0152-sdk-languages-typescript-and-python-first-aligned-with-function-runtimes.md)（SDKの対応言語はTypeScriptとPythonを先に作る）を実装可能な単位に分解したもの。Go SDKは[cli-sdk-implementation-todo.md](./cli-sdk-implementation-todo.md)で完了済み。各フェーズがそれ自体でRED→GREEN→REFACTORを回せる単位にしてある。**開発は1言語ずつ**で、TypeScriptを完了させてからPythonに入る（ADR-0152 Decision 9）。

## Phase 0: 設計判断と共通基盤

- [x] ADR-0152のレビューと`accepted`化
- [x] Open Questionsの決定をADRに追記（2026-12-06、独立パッケージ・Node.jsのみ・環境検出で自動）: TypeScript SDKを`web/packages/api-client`の上に作るか独立させるか、対象ランタイム（Node.js / ブラウザ / Edge）、Functionの中でのWorkload Identityトークン取得の既定動作
- [x] **Pythonスパイク**: Connect対応クライアント（`connect-python`）と`grpcio`・HTTP/JSONを、ストリーミング・エラー・インターセプタ・Traefik経由の動作でKind stackに対して比較。結果をADR-0152の「Python Spike Result」に追記し、`connect-python`に決めた（2026-12-06）。`connect-python`は0.9.0（1.0前）なのでバージョンを固定する
- [x] 言語に依存しない仕様の洗い出し（[sdk-common-behavior.md](../design/sdk-common-behavior.md)）: Go実装（`sdk/go/auth`・`sdk/go/internal/{dial,paging,poll}`・設定の解決）から、仕様として固定する挙動を一覧にする（解決順序、トークン更新、`credentials.json`の形式、ページング、待機の打ち切り）
- [x] `sdk/go`の`importconstraint_test.go`相当の制約（`pkg/`・`services/`をimportしない）を各言語で守る方針を、Phase 1・6のテストに含める（TypeScript: `importconstraint.test.ts`、Python: `tests/test_importconstraint.py`、2026-12-06）

## Phase 1: TypeScript SDK コア（認証なし）

- [x] `sdk/typescript`の作成（パッケージ構成、ビルド、lint、テスト基盤）。生成コードは`buf generate`で作り、手で編集しない
- [x] `buf.gen.yaml`に`sdk/typescript`向けの出力を追加（`web/packages/api-client`との共有方法はPhase 0の決定に従う）
- [x] `Client`/`createClient`/オプションの骨格。固定トークンを渡す認証で疎通確認（ローカルのConnectサーバーで確認。Traefik/実クラスタ経由は未確認で、Phase 4の結合テストで行う）
- [x] ページング: `page_token`/`page_size`を非同期イテレータ（`AsyncIterable`）に変換する汎用ヘルパー（モックのページ応答列に対する単体テスト）
- [x] 待機（poll）: 条件が満たされるまでの待機・打ち切りヘルパー
- [x] import制約テスト（`pkg/`・`services/`への依存を機械的に拒否）

## Phase 2: TypeScript SDK 認証

- [x] Client Credentialsグラントによる資格情報取得
- [x] Workload Identity（Functionの中で使うときのトークン取得）
- [x] 解決順序（explicit > env vars > Workload Identity > 保存済みServiceAccount > User refresh_token）の実装（`sdk/typescript/src/auth/`）。ファイル系（Workload Identityのtoken file・`credentials.json`）はNodeのみ。`0600`検証は読み込み時にTypeScript側で実装（Goへの追加はfixture作成時に判断）
- [x] device flow（Nodeのみ）と`credentials.json`の読み書き（パーミッション`0600`の検証）
- [x] access tokenの事前更新（同一profileの更新を直列化）
- [x] 401時の`unauthenticated`エラーへのマッピング
- [x] **golden fixtureの取り出し**: 解決順序・トークン更新・ページング・待機の挙動を、言語に依存しない入出力データとして`sdk/testdata/`（`resolver.json`・`paging.json`・`poll.json`）に置いた。Go（`sdk/go/auth/golden_test.go`ほか）とTypeScript（`sdk/typescript/src/golden.test.ts`）が同じfixtureで検証する。fixture作成に伴いGoの`Resolver`にWorkload Identity検出（`GatewayURL`・`WorkloadIdentityTokenPath`）を追加した（2026-12-06）。`credentials.json`の`0600`検証のGo追加は見送り（Goは読み込み時に検証しない差として仕様に残す）。Workload Identityの交換・キャッシュ挙動は`sdk/testdata/workloadidentity.json`にfixture化し、Go・TypeScript・Pythonの3言語で検証済み（2026-12-06。fixtureで、期待値が文字列のときGoだけ`malformed response`にならない差が見つかり、Goを仕様に合わせた）

## Phase 3: TypeScript SDK サービス別ラッパー

利用者向けのサービスから、利用頻度の高い順に1:1の薄いラッパーを作る（UX判断を持ち込まない）。形は`sdk/typescript/src/services/<service>.ts`の`xxxClient(client)`ファクトリで、リクエストはproto初期化オブジェクトをそのまま受け、Listは`AsyncGenerator`、Goが単値に開いているレスポンスは同じく開く。Create系のUNAVAILABLE再試行（Go同等）とWait系（`pollUntil`）を含む。`*platform`系とOperator向けは対象外。

- [x] Application
- [x] Function（`DeployFunction`・Version・Invokeを含む）
- [x] Database
- [x] PubSub
- [x] Storage
- [x] Notification
- [x] 残りの利用者向けサービス（IAM、Project、Organization、Audit、Metering、Registry、Build、Release、Routing、Workloadobs、AI）。`sdk/go/<service>`の公開メソッドと対応づけた。IAMはテナント向けRPC（`IamAdminService`の一部と`IamAuthzService`）のみで、Operator専用RPCは含めない。`waitBuild`・`waitRelease`を追加し、`waitRelease`はGo同様に、ユーザーしか直せない停止状態（`isBlocked`）でも返る
- [x] モックサーバーを使った単体テスト一式（カバレッジ80%以上: 文86.7%・分岐83.3%・行87.0%、2026-12-06）

## Phase 4: TypeScript SDK 結合・配布準備

- [x] 実クラスタ（Kind stack）に対する結合テスト（Function内実行のみ未了、下記）。Functionの中から呼ぶ経路（Workload Identity）を含む。**Kind stack経由のUser経路は完了（2026-12-06）**: `sdk/typescript/src/integration/kind.integration.test.ts`（`MINERVA_SDK_IT=1`で有効）で、保存済みrefresh_tokenからのトークン解決、Gateway経由のProject/Environment/Application一覧とページング、不正トークンの`unauthenticated`写像を確認。**Workload Identity経路も確認（2026-12-06）**: `kind.workloadidentity.integration.test.ts`が、Node Functionをデプロイ→そのServiceAccountにBindingと読み取りRoleを付与→Podのprojected tokenを`kubectl exec`で取り出し→ホストのSDK `WorkloadIdentity`で実IAMと交換→`GetProject`が通り、他のProjectは見えないことを確認。**SDKをFunctionの中では動かしていない**: inlineソースは合計64KBまで、SDKのバンドルは最小でも約145KBで入らず、SDKは未公開のため。Function内で動かすには、gitソース＋SDKの配布方式（公開判断）が先に必要
- [x] e2eへの追加（2026-12-06）。`e2e/devcluster/sdk_languages_test.go`が、TypeScript（vitest）とPython（pytest）のKind結合テスト（User経路・Workload Identity）をサブプロセスで実行し、終了コードで判定する（Kind stackでGREEN、各約2分）。Go側にはSDK利用e2eの対象フローが実質無い（`status`のみ使用）ため、フローの書き直しはせず既存の結合テストを`go test ./e2e/devcluster`の入口から回す形にした。ツールが無い環境ではスキップ
- [x] ドキュメント: docs-portalへの反映（利用者向けガイドは`web/packages/docs-content/content/sdk-typescript.md`、開発者向けのKind結合テスト手順は`docs/guides/sdk-typescript.md`。2026-12-06）
- [x] パッケージの公開有無とレジストリの判断（2026-12-06）: OSS化の判断まで公開しない。レジストリ（npm・PyPI）の選定もそのときに行う
- [x] 公開の判断の更新（2027-01-01、[ADR-0192](../adr/0192-publish-the-sdks-as-v0.md)）: v0.xとして公開する。配布名は`minerva-paas-sdk`（npm・PyPI）、Pythonのimport名は`minerva_paas`、生成コードは`minerva_paas.gen`配下
- [x] npm・PyPIへの初回公開と、`proto/paas`・`sdk/go`のタグ（2027-01-01、いずれも0.1.0。手順は[CONTRIBUTING.md](../CONTRIBUTING.md)の"Releasing the SDKs"）

## Phase 5: Phase 2のfixtureの検証とPythonの準備

- [x] TypeScript SDKとGo SDKが、同じgolden fixtureで一致することを確認（Phase 2のfixtureで両方GREEN、2026-12-06）
- [x] fixtureと仕様の一覧に、Pythonで差が出そうな点（非同期モデル、例外階層ほか）を追記（`sdk-common-behavior.md`の末尾の表、2026-12-06）。同期APIと`asyncio`の両方を出すかはPhase 6着手時に決める
- [x] Phase 0のPythonスパイクの結果を踏まえ、Pythonの実装方式を`connect-python`（Connect）に確定（2026-12-06、ADR-0152）

## Phase 6: Python SDK

TypeScriptと同じ順で作る。fixtureをそのまま使う。

- [x] `sdk/python`の作成（パッケージ構成、ビルド、lint、型検査、テスト基盤）。生成コードは`buf generate`で作る（2026-12-06）。**asyncioのみ**に決定（同期APIは需要が出てから）。uv・hatchling・ruff・mypy(strict)・pytest。メッセージ・`.pyi`はprotocのビルトイン、サービスは`protoc-gen-connect-python`（`==0.9.0`、`uv sync`で入る）。ビルトインはbufが同梱するprotoc 3.20ではprotobuf 7のランタイムと世代が合わないため、`grpcio-tools`のprotocを`sdk/python/scripts/protoc`経由で`protoc_path`に渡す。生成物は`sdk/python/src/paas`（トップレベルの`paas`パッケージ。importを書き換えないため）にコミットする。bufのリモートプラグインはスキーマを外部に送るため使わない
- [x] コア（Client、ページング、待機、import制約テスト）（2026-12-06）。`minerva_sdk`: `Client`（固定トークン・`TokenSource`、unary既定30秒、トークン解決失敗は`unauthenticated`/コード維持）・`paginate`・`poll_until`・`is_settled`/`is_blocked`。paging・pollは共通のgolden fixtureでも検証済み（resolverは認証と一緒に）。Kind結合テスト（`tests/integration`）はGateway疎通と401の写像のみ。カバレッジ98%（分岐込み）。例外階層（`MinervaError`系）は認証と一緒に入れる
- [x] 認証（Client Credentials、Workload Identity、解決順序、device flow、`credentials.json`、トークン更新、エラーのマッピング）（2026-12-06）。`minerva_sdk.auth`（`Resolver`・`ServiceAccountTokenSource`・`WorkloadIdentity`・`Store`・`start_device_login`/`wait_for_device_login`）。HTTPは`httpx`、更新の直列化は`asyncio`のタスク共有（`shield`で呼び出し側のキャンセルから守る）、ファイルIOは`asyncio.to_thread`。`credentials.json`は読み込み時に`0600`を検証（Windows以外）、書き込みは一時ファイル＋`os.replace`。**例外はConnectのコード付き`ConnectError`をそのまま使う**（TypeScriptと同じ。基底`MinervaError`＋サブクラスの階層は作らない。`ProjectedTokenNotRotatedError`のみ`ConnectError`のサブクラス）。プロセスをまたぐファイルロックは入れていない（TypeScript・Goと同じ）
- [x] golden fixtureによる検証（`tests/test_golden.py`が`resolver.json`の12ケースを検証。paging・pollは前段で完了、2026-12-06）。カバレッジ97%（分岐込み）
- [x] サービス別ラッパー（2026-12-06）。`minerva_sdk.services`にTypeScriptと同じ17サービス（Application・Function・Database・PubSub・Storage・Notification・IAM・Project・Organization・Audit・Metering・Registry・Build・Release・Routing・Workloadobs・AI）。形は`XxxClient(client)`クラスで、リクエスト・レスポンスはprotobufメッセージそのまま、Listは`AsyncGenerator`、Goが単値に開くレスポンスは同じく開く。Create系のUNAVAILABLE再試行（`RetryOptions`）と`wait_*`（`poll_until`）を含む。`tests/test_services.py`は生成クライアントのスタブに対し全メソッドの到達・ページング・再試行・waitを検証（カバレッジ99%）。ついでに`test_concurrent_resolvers_refresh_once`の不安定さ（片方のResolverに`client_id`が無く、更新を先に取った側で結果が変わる）を直した
- [x] 実クラスタに対する結合テスト、ドキュメント（2026-12-06）。`tests/integration/test_kind.py`（User経路: 保存済みrefresh_tokenからのトークン解決、Project/Environment/Application一覧とページング、401の写像）と`test_kind_workloadidentity.py`（Node Functionをデプロイ→Binding・Role付与→Podのprojected tokenを`kubectl exec`で取り出し→ホストの`WorkloadIdentity`で実IAMと交換→`GetProject`が通り他Projectは見えない）がKind stackでGREEN。SDKをFunctionの中では動かしていない（TypeScriptと同じ理由）。利用者向けは`web/packages/docs-content/content/sdk-python.md`、開発者向けは`docs/guides/sdk-python.md`。e2eはPhase 4のe2e項目と同じ理由（Go側のSDK利用e2eが未着手）で、Kind結合テストが代替

## Phase 7: 横断

- [x] CLI・MCPとの整合確認（2026-12-06）。SDKは生成コードの1:1ラッパーで、MCPの説明文（protoの`paas.mcp.v1.tool`）とSDKの命名は同じprotoから出るため、ずれうるのは「RPCに対するラッパーの欠落」。TypeScript・PythonにもGoの`rpc_coverage_test.go`相当を追加（`rpccoverage.test.ts`・`tests/test_rpccoverage.py`、除外は`sdk/testdata/rpc-coverage.json`に共有）。**検査で`ConfigService`（Goにはある）がTypeScript・Pythonに無いことが見つかり、両方にラッパーを追加した**（`services/config.ts`・`services/config.py`）。CLI側の整合はGo SDK経由（`cli/pkg`）のためGoのテストで担保
- [x] APIの変更時に、全言語を追従させる手順をCONTRIBUTING・AGENTS.mdに追記（`docs/CONTRIBUTING.md`「Changing the API: keep every SDK in step」、`AGENTS.md`「SDKs」。2026-12-06）
- [x] CIに各言語のビルド・テストを追加（変更したディレクトリだけを対象にする）。**TypeScript・Pythonとも追加済み（2026-12-06）**: `ci.yml`の`sdk_typescript`/`sdk_python`フィルターと`sdk-typescript`/`sdk-python`ジョブ（Pythonはruff・mypy・pytest、Kind結合テストは`MINERVA_SDK_IT`未設定でスキップ）。Pythonのジョブは、GitHub Actionsが使えないため、同じコマンド（`uv sync --frozen`・ruff check/format・mypy・pytest）をローカルで実行してGREENを確認済み（2026-12-06）。TypeScriptも同じコマンド（`pnpm install --frozen-lockfile`・`pnpm --filter @minerva/sdk typecheck`・`test`）をローカルで実行してGREENを確認済み（2026-12-06）。Actionsでの実行は未確認（Actionsが使えないため）

## スコープ外

- Java/Kotlin・C#・Rust・Ruby・PHP・Swift・Dart（需要が確認できてから。ADR-0152 Decision 3）
- Operator向けSDK（`sdk/go/operator`・`platformadmin`に相当するもの）
- Functionのランタイム追加
