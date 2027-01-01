# CLI / SDK 実装 TODOリスト

[cli-sdk-design.md](../design/cli-sdk-design.md) を実装可能な単位に分解したもの。[iam-implementation-todo.md](./iam-implementation-todo.md)と同じ粒度感（各フェーズがそれ自体でRED→GREEN→REFACTORを回せる単位）にしてある。IAMのRPC群は既に実装済み(Phase 0〜10完了)なので、これはそれをラップするクライアント層の実装であり、サーバー側の変更は最小限([ADR-0018](../adr/0018-cli-device-authorization-grant.md)によるHydraのdevice flowクライアント登録のみ)。

## Phase 0: 基盤セットアップ

- [x] `/sdk/go`, `/cli`ディレクトリ作成([cli-sdk-design.md](../design/cli-sdk-design.md) 2章)。`sdk/go`は`services/...`・`pkg/...`をimportしない制約をlint(`go vet`のカスタムチェックやCIでのimport制約テスト)で機械的に守れるようにする — `sdk/go/importconstraint_test.go`(`go list -deps`ベース)で実装。故意に違反import を混入させてFAILすることを確認済み
- [x] 依存追加: `github.com/spf13/cobra`(CLIフレームワーク)、device flow用のOAuth2クライアント実装([golang.org/x/oauth2](https://pkg.go.dev/golang.org/x/oauth2)のdevice flow対応状況を確認し、対応していなければ自前実装) — `golang.org/x/oauth2`はv0.36.0で`Config.DeviceAuth`/`Config.DeviceAccessToken`(RFC 8628)をネイティブサポート済みと確認。自前実装は不要
- [x] `cli/cmd/minerva/main.go`の最小スケルトン(サブコマンドなしで`minerva version`のみ)がビルド・実行できることを確認 — `go build ./...`・`go test ./cli/...`で確認

## Phase 1: SDK コア(認証なし・接続まわり)

- [x] `sdk/go.Client`/`NewClient`/functional options([cli-sdk-design.md](../design/cli-sdk-design.md) 8章)の骨格。この時点では固定トークンを渡すだけの認証で疎通確認 — `bufconn`+標準healthサービスで`Authorization: Bearer`メタデータの伝搬をテスト。カバレッジ95.5%(未到達のdialエラー分岐は、現行APIでは`grpc.WithTransportCredentials`を常時設定するため到達不能な防御的エラーハンドリングであり、既知のギャップとして記録)
- [x] `sdk/go/internal/paging`: `page_token`/`page_size`を`iter.Seq2[T, error]`に変換する汎用ヘルパーの単体テスト(モックのページ応答列に対して) — カバレッジ100%

## Phase 2: 認証(Device Authorization Grant + Client Credentials)

[ADR-0018](../adr/0018-cli-device-authorization-grant.md)の実装。

- [x] Hydraにdevice flow用のpublic OAuth2 clientを登録する設定/手順を追加(`deploy/dev/compose/hydra/`) — `hydralogin.HydraClient.RegisterDeviceFlowClient`(`services/iam/admin/hydralogin`)を追加し、`cmd/iam-admin`起動時に`IAM_ADMIN_CLI_CLIENT_ID`で opt-in 登録(`WebConsoleClientID`と同じ「空なら無効」パターン)
- [x] `sdk/go/auth`: device authorization endpointへのリクエスト、`user_code`/`verification_uri`の取得 — `golang.org/x/oauth2`のネイティブRFC 8628対応(`Config.DeviceAuth`)への薄いラッパー(`DeviceFlowConfig`/`StartDeviceLogin`)
- [x] `sdk/go/auth`: トークンエンドポイントのポーリング(`authorization_pending`/`slow_down`/成功/期限切れのハンドリング) — `Config.DeviceAccessToken`への薄いラッパー(`WaitForDeviceLogin`)。`authorization_pending`を経て成功する系列をテストで確認済み
- [x] `sdk/go/auth`: Client Credentialsグラントによる資格情報取得([cli-sdk-design.md](../design/cli-sdk-design.md) 4章の解決順序の実装) — `ServiceAccountConfig`/`GetServiceAccountToken`、および優先順位を実装する`Resolver`(explicit > env vars > Store永続化済みServiceAccount > User refresh_token)
- [x] `sdk/go/auth`: `credentials.json`の読み書き(パーミッション`0600`の検証を含む単体テスト)、access token事前更新のsingle-flight実装 — `Store`(Load/Save/Delete)と`Resolver`の`golang.org/x/sync/singleflight`によるprofile単位の更新直列化(20並行ゴルーチンでの検証済み、`-race`クリーン)
- [x] gRPCの`UnaryClientInterceptor`でBearerトークン付与・401時の`unauthenticated`エラーへのマッピング — `sdk/go.WithTokenSource`。トークン解決失敗は`codes.Unauthenticated`にマッピング
- [x] `minerva auth login`(device flow, ターミナルへのURL/`user_code`表示)、`minerva auth login --service-account-key=`、`minerva auth revoke`コマンド — `cli/internal/authcmd`。endpoint類はPhase4のprofile設定がまだ無いため現時点ではフラグ指定

## Phase 3: IAM SDKラッパー

`iam_admin.proto`/`iam_authz.proto`の全RPCに対応する1:1ラッパーを実装。[cli-sdk-design.md](../design/cli-sdk-design.md) 8.1章の方針(UX判断を持ち込まない薄いラッパー)を守る。

- [x] User(`GetCurrentUser`/`ListUsers`) — 2026-10-21に`GetUser`を削除し、`ListUsers`は`organization_id`必須(CLI: `minerva iam users list --organization <id>`)
- [x] ServiceAccount(Create/Get/List/Delete/RotateKey)
- [x] Group(Create/Get/List/Delete/AddMember/RemoveMember/ListMembers)
- [x] Role(CreateCustomRole/UpdateCustomRole/DeleteCustomRole/GetRole/ListRoles)
- [x] RoleBinding(Create/Delete/List)
- [x] Authz(CheckPermission/CheckPermissions/ListEffectivePermissions) — 主にデバッグ・監査用途のCLI/SDK公開
- [x] `bufconn`によるモックサーバーを使った単体テスト一式(10章の方針) — `sdk/go/iam`、カバレッジ100%。あわせて`paas.Client.IAM`(8章)を配線し`sdk/go/client_test.go`で疎通確認

## Phase 4: CLI共通基盤

- [x] `cli/internal/config`: profile管理(`config.yaml`読み書き、`minerva config profiles create/list/use`)([cli-sdk-design.md](../design/cli-sdk-design.md) 5章) — `config.Store`(Load/Save/CreateProfile/UseProfile/ListProfiles)と`config.NewCommand`。`minerva`のルートコマンドに登録済み
- [x] `cli/internal/cmdutil.Factory`: profile解決 → SDK `Client`構築 → 出力フォーマッタ、の共有コンテキスト([cli-sdk-design.md](../design/cli-sdk-design.md) 6.3章) — `Factory.Client`が`--profile`override→config.yamlの`default_profile`の順で解決し、`auth.Resolver`経由で`paas.NewClient`を構築。実gRPCサーバー(ループバックTCP)+ httptestのトークンエンドポイントに対する結合テストで疎通確認済み
- [x] 出力フォーマッタ(`table`/`json`/`yaml`、`--output`/`-o`フラグ)の共通実装と単体テスト — `cmdutil.Print`/`cmdutil.Column[T]`/`cmdutil.ParseFormat`
- [x] 破壊的操作の確認プロンプト共通ヘルパー(TTY検出、`--yes`/`-y`) — `cmdutil.Confirm`(yes/非TTY/EOF/大文字小文字を吸収)、`cmdutil.IsTerminal`(`golang.org/x/term`)
- [x] gRPC status → 人間向けエラーメッセージのマッピング共通実装([cli-sdk-design.md](../design/cli-sdk-design.md) 7章) — `cmdutil.FriendlyError`(Unauthenticated/PermissionDenied/NotFound/AlreadyExists、`--verbose`で生statusを付記)

## Phase 5: IAM CLIコマンド

Phase3のSDKラッパーの上に、6.1章の命名規則で手書きコマンドを実装する。

- [x] `minerva iam service-accounts {create,get,list,delete,rotate-key}` (`create`は`client_secret`の一度きり表示に注意) — `cli/internal/iam/serviceaccounts.go`
- [x] `minerva iam groups {create,get,list,delete,add-member,remove-member,list-members}` — `cli/internal/iam/groups.go`。`--principal-type`/`--principal-id`は`parsePrincipal`(`principal.go`)で共通化
- [x] `minerva iam roles {create,update,delete,get,list}`(custom roleのみ書き込み可能である旨をヘルプに明記) — `cli/internal/iam/roles.go`。`list`は`--project`省略時グローバルroleのみ(`ListRolesRequest`の仕様通り)
- [x] `minerva iam role-bindings {create,delete,list}` — `cli/internal/iam/rolebindings.go`
- [x] `minerva iam users list --organization <id>` / `minerva iam whoami`(`GetCurrentUser`) — `cli/internal/iam/users.go`。`whoami`はtodo記載通り`users`のサブコマンドではなく`iam`直下の兄弟コマンド
- [x] `cobra.Command.Execute`ベースの統合テスト一式(10章) — 各コマンドファイルに`*_test.go`。共有ハーネス(`cli/internal/iam/testutil_test.go`)が実ループバックgRPCサーバー+`httptest`のOAuth2トークンエンドポイントを起動(`sdk/go`のbufconn注入はunexportedなためPhase4の`cmdutil/factory_test.go`と同じ方式)。あわせて`cli/cmd/minerva/main.go`に`iam.NewCommand`と`--profile`/`--output`/`--verbose`のグローバルフラグを配線(`cli/cmd/minerva/iam_test.go`)

## Phase 6: E2E・配布

- [x] E2Eテスト: `minerva auth login`(実Hydraに対するdevice flow)→ `minerva iam service-accounts create` → 作成したSAでの`minerva auth login --service-account-key`、の一連の流れ(既存のreal-Hydra E2Eパターンを踏襲) — `e2e/cli_device_login_flow_test.go`。実装着手時に**OSS版Ory HydraがRFC 8628 Device Authorization Grantを一度も実装していない**ことが判明([ADR-0019](../adr/0019-iam-admin-bridges-device-flow-to-hydra.md)、IAM Admin自身がdevice grantサーバーを実装しHydraのauthorization_code + PKCEフローへブリッジする方式に変更)。このE2Eテストの実装過程で、既存実装の2件の潜在バグも発見・修正済み: (1) IAM AdminのConnectハンドラがh2c(cleartext HTTP/2)なしでは実gRPCクライアントから到達不能だった(`cmd/iam-admin/main.go`, `cmd/iam-admin/grpc_transport_test.go`) — Phase 5のCLI/SDKが実デプロイに対して一度も疎通確認されていなかったことを意味する、(2) `hydralogin.HydraClient.RegisterPublicClient`/`RegisterDeviceBridgeClient`が使う`PUT /admin/clients/{id}`は実Hydraでは既存クライアントの更新にしか使えず、初回起動時(クライアント未作成)は404で失敗していた(`services/iam/admin/hydralogin/hydra_client.go`) — Web Console側のHydraクライアント登録も同じ理由でこれまで一度も実疎通していなかった
- [x] クロスコンパイル・配布(バイナリのビルドスクリプト、`minerva version`のビルド情報埋め込み) — `scripts/build-cli.sh`(linux/darwin/windows × amd64/arm64相当、`-ldflags -X main.version=`、checksums.txt)。ldflagsによるバージョン注入自体は`e2e/build_test.go`で検証
- [x] READMEにインストール手順・`minerva auth login`からの最初の一歩を追記 — [README.md](../../README.md)

---

各フェーズ内のタスクは`tdd-workflow`のRED→GREEN→REFACTORサイクルで1タスクずつ進める想定。Project Service等、次のサービスが追加された時点でPhase 3・5相当のタスク([cli-sdk-design.md](../design/cli-sdk-design.md) 6.3章・8.2章の拡張パターンに従う)をこのリストに追記する。

---

## レビュー由来の項目（2026-11-17 追加）

Product Experience ReviewとWeb Consoleのデザインレビューから、本書の範囲に当たる項目。正本は [`docs/todo/review-followup-implementation-todo.md`](review-followup-implementation-todo.md) で、状態はそちらで管理する。ここは索引で、本書の既存の項目は変更していない。

- **DES-18** CLIのエラー表示と、端末でないときの確認の方針を見直す
- **IMP-36** CLIのエラー表示をサーバーのメッセージ中心にし、確認の省略条件を直す
- **IMP-37** `releases create` に次の操作の案内と `--promote` を足す
- **IMP-38** CLIの表に状態・理由・対象の列を足す
- **IMP-39** CLIの `--project` / `--environment` で名前を受け、既定値を持てるようにする
- **IMP-41** CLIの `-o json` / `-o yaml` をprotoのJSON表現にする
- **IMP-42** SDKに待機の関数、CLIに `--wait` を足す
- **IMP-46** 初回ログインの接続設定を1つのURLから得る
- **IMP-47** protoのフィールド名とCLIのコマンド名・フラグ名を統一する
