# Operator CLI / SDK 実装 TODOリスト

[operator-cli-sdk-design.md](../design/operator-cli-sdk-design.md)を実装可能な単位に分解したもの。[cli-sdk-implementation-todo.md](./cli-sdk-implementation-todo.md)と同じ粒度感にしてある。`IamPlatformAdminService`のRPC群は既に実装済みのため、これはそれをラップするクライアント層の実装であり、サーバー側の変更は`cmd/iam-admin`のCLIフラグ削除のみ。

## Phase 0: 基盤セットアップ・ドキュメント

- [x] [ADR-0027](../adr/0027-separate-operator-cli-sdk-and-retire-bootstrap-cli-flags.md)・[operator-cli-sdk-design.md](../design/operator-cli-sdk-design.md)・本ファイルを作成
- [x] `sdk/go/internal/dial`: `paas.NewClient`の「dial + bearer interceptor」ロジックを切り出す。既存`sdk/go`のテストが無変更でGREENのままであることを確認(振る舞い保存のリファクタリング) — 直接のbufconnテストも追加(カバレッジ94.1%)
- [x] `cli/internal/{cmdutil,config,authcmd}` → `cli/pkg/{cmdutil,config,authcmd}`にリネーム。`cli/cmd/minerva/main.go`・`cli/internal/iam/*.go`・`cli/internal/project/*.go`のimportパスを追随。既存テナントCLIの全テストがGREENのままであることを確認(振る舞い保存のリファクタリング、各パッケージのdocコメントにGo可視性都合の改名である旨を明記)
- [x] `cli/pkg/config.DefaultConfigPath`を`DefaultConfigPathIn(dirName string)`ベースに再実装(既定値`"minerva"`で後方互換)。`cli/pkg/authcmd.NewCommand`を`NewCommandWithDefaultClientID(..., defaultClientID string)`ベースに再実装(既定値`"minerva-cli"`)。`cli/pkg/cmdutil.FriendlyError`を`FriendlyErrorWithMessages(..., overrides map[codes.Code]string)`ベースに再実装(既定値`nil`)。いずれも既存関数はこの新関数への薄いラッパーとし、`cli/cmd/minerva/main.go`側の呼び出しは無変更(RED→GREEN、`go test ./cli/... -cover`で83.4〜91.6%)

## Phase 1: SDK コア(認証なし・接続まわり)

- [x] `sdk/go/operator.Client`/`NewClient`/functional options(`paas.Client`と対の構造、8章)の骨格。`sdk/go/internal/dial`を使って接続確立。`bufconn`で疎通確認(カバレッジ94.7%)

## Phase 2: `sdk/go/platformadmin`(IamPlatformAdminServiceラッパー)

`iam_platform_admin.proto`の全RPCに対応する1:1ラッパーを実装する。方針(UX判断を持ち込まない薄いラッパー)は[cli-sdk-design.md](../design/cli-sdk-design.md) 8.1章と同じ。

- [x] Catalog(`RegisterPermission`/`RegisterPredefinedRole`)
- [x] Bootstrap(`SeedIAMPermissions`/`BootstrapProjectServiceAccount`/`RotateProjectServiceAccountSecret`/`RehomeProjectServiceAccount`)
- [x] InternalServiceAccount(`CreateInternalServiceAccount`/`ListInternalServiceAccounts`)
- [x] TrustedSystemService(`RegisterTrustedSystemService`/`RevokeTrustedSystemService`/`ListTrustedSystemServices`。`CreateTrustedRoleBinding`はADR-0098で`GrantRoleToServiceGroup`に置き換え)
- [x] OperatorAdmin(`WhoAmI`/`GrantOperator`/`RevokeOperator`/`ListOperators`)
- [x] AccessRequest(`CreateAccessRequest`/`WithdrawAccessRequest`/`ListAccessRequests`)
- [x] `bufconn`によるモックサーバーを使った単体テスト一式(`sdk/go/iam`と同じ手法、カバレッジ90.5%)。あわせて`operator.Client.PlatformAdmin`を配線し疎通確認済み

## Phase 3: `cli-operator`共通基盤

- [x] `cli-operator/cmd/minerva-operator/main.go`: ルートコマンド、`cli/pkg/config.DefaultConfigPathIn("minerva-operator")`・`cli/pkg/authcmd.NewCommandWithDefaultClientID`・`cli/pkg/cmdutil`(`FlagOutput`/`FlagVerbose`)を配線。`minerva-operator version`でビルド・実行できることを確認(`go run ./cli-operator/cmd/minerva-operator version`)。`cmdutil.Factory`相当(SDK Client構築)はまだ使う側のコマンドが無いため、Phase 4の最初のコマンド実装まで作成を見送る(YAGNI)
- [x] `minerva-operator auth login|revoke`(`cli/pkg/authcmd`を再利用、`--client-id`既定値は`defaultClientID`定数`"minerva-cli"`)
- [x] `minerva-operator config profiles create|list|use`(`cli/pkg/config`を再利用、無変更)
- [x] テスト: `cli-operator/cmd/minerva-operator/main_test.go`(`newRootCmd`のversion/config/auth配線、`defaultCredentialsPath`、`go test ./cli-operator/... -cover` → 78.9%。`main()`自体は`cli/cmd/minerva`と同じくテスト対象外の慣習を踏襲)

## Phase 4: `cli-operator`コマンド

Phase 2のSDKラッパーの上に、6章の命名規則で手書きコマンドを実装する(`cli/pkg/iam/serviceaccounts.go`のcobraパターンを踏襲)。

- [x] `cli-operator/internal/opfactory.Factory`: `cmdutil.Factory`と対の構造(プロファイル解決 → `operator.Client`構築)。コマンドパッケージが実際に必要とする最初のタイミング(本フェーズ)まで作成を見送っていた(Phase 3のYAGNI注記)。`bufconn`ではなくループバックTCP実サーバーでテスト(`cmdutil/factory_test.go`と同じ手法、カバレッジ90.5%)
- [x] `minerva-operator bootstrap seed-iam-permissions`
- [x] `minerva-operator bootstrap project-service-account {create,rotate-secret,rehome}`(`create`はhydra_client_id/client_secretを表示、`already_existed`時はclient_secretを省略)
- [x] `minerva-operator service-accounts {create,list}`(`create --name=<x>`はhydra_client_id/client_secretを表示、`already_existed`時はclient_secretを省略。カバレッジ93.0%)
- [x] `minerva-operator trusted-system-services {register,revoke,list}`(`revoke`は`cmdutil.Confirm`/`--yes`、テナントCLIの`delete`パターンを踏襲。カバレッジ85.7%)
- [x] `minerva-operator operators {whoami,grant,revoke,list}`(`revoke`は`trusted-system-services revoke`と同じ確認プロンプトパターン。カバレッジ86.4%)
- [x] `cobra.Command.Execute`ベースの統合テスト一式(ループバックTCP実gRPCサーバー、`cli/pkg/iam`と同じ手法)を4パッケージ全てに追加済み。`cli-operator/cmd/minerva-operator/main.go`に4コマンドツリー全てと`--profile`/`--output`/`--verbose`のグローバルフラグを配線済み(`--profile`はPhase 3では未バインドだったのをPhase 4冒頭で`opfactory.Factory.Profile`に接続)
- [x] `cobra.Command.Execute`ベースの統合テスト(`cli/pkg/iam`と同じ手法、ループバックTCPの実gRPCサーバー)を`bootstrap`パッケージに追加。`cli-operator/cmd/minerva-operator/main.go`に`bootstrap`コマンドツリーを配線し、`--profile`を`opfactory.Factory.Profile`にバインド(Phase 3では未バインドの空フラグのままだった)。カバレッジ: `bootstrap` 88.1%、`main` 81.0%

## Phase 5: `cmd/iam-admin`のCLIフラグ廃止

- [x] `cmd/iam-admin/main.go`から`-seed-iam-permissions`/`-bootstrap-project-service-account`/`-rotate-project-service-account-secret`/`-rehome-project-service-account`の4フラグと対応する`run()`内の早期return分岐を削除(呼び出し先のGo関数・RPCハンドラは無変更、`bootstrapProjectServiceAccountPlaceholderProjectID`定数はRPCハンドラ配線で引き続き使用するため残置)。あわせて[ADR-0024](../adr/0024-extend-operator-guard-to-catalog-bootstrap-rpcs.md)のRisks(「CLIフラグはOperatorゼロ状態を救済する唯一の手段」)が誤りだったことを追記で訂正 — この4フラグは`platform_operators`に一切書き込まず、実際の救済経路は`IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL`ログイン時の自動登録(iam-service-design.md 10.4章)でCLIフラグとは無関係
- [x] `README.md`のLocal development手順を`minerva-operator auth login`＋`minerva-operator bootstrap ...`に置き換え。`goreman start`より前に一発コマンドを直接DB叩きで実行していた旧フローから、`goreman start`後にRPC経由で実行し`goreman run restart project-admin`で.envの新しい値を反映させる新フローに手順の順序自体も改めた(旧フローの「goremanより前」という前提がRPC化により成立しなくなったため)。`trusted-system-services register`のbuf curl手動例も`minerva-operator trusted-system-services register`コマンドに置き換え
- [x] `Makefile`の`seed`/`bootstrap-project-service-account`/`rotate-project-service-account-secret`ターゲットを`go run ./cli-operator/cmd/minerva-operator bootstrap ...`に置き換え(`.env`の`source`は不要になったため削除 — 認証情報は`~/.config/minerva-operator/`側で管理)
- [x] `docs/todo/iam-implementation-todo.md`に「CLIフラグは廃止し`minerva-operator`/Operator Consoleに統一した」旨を追記

## Phase 6: 配布・E2E

- [x] `scripts/build-cli.sh`に`minerva-operator`のクロスコンパイルを追加(`minerva`と共通のターゲットループに一般化、`e2e/build_test.go`に`TestBuildOperatorCLI_LdflagsVersionInjection`追加)
- [x] E2Eテスト(`e2e/operator_cli_device_login_flow_test.go`、`TestOperatorCLIDeviceLoginToSeedIAMPermissions`): `minerva-operator auth login`(実Hydraに対するdevice flow、`BootstrapOperatorEmail`一致アカウント)→ `minerva-operator bootstrap seed-iam-permissions`、の一連の流れ。`IamPlatformAdminService`のハンドラを`web_console_test.go`と同じ`forwardAuthMiddleware`(実`forwardauth.Verifier`/`Handler`をこのハーネス内でTraefik ForwardAuthの代わりに適用)経由で配線しないと`requireOperator`が呼び出し元を識別できず`Unauthenticated`になる点に注意(この配線漏れが原因で、既存`cli_device_login_flow_test.go`の`TestCLIDeviceLoginToServiceAccountLifecycle`は本セッション時点で実際に失敗する状態だったことが判明したが、テナントCLI側の既存バグでありスコープ外のため未修正)。2回連続実行でGREEN確認済み(11.05s/9.68s)
- [x] `minerva-operator`のインストール手順・最初の一歩を`docs/guides/operator-cli-guide.md`に記載(READMEの「Operator CLI」章からリンク)

---

各フェーズ内のタスクは`tdd-workflow`のRED→GREEN→REFACTORサイクルで1タスクずつ進める想定。

## 公開リリース時の作業（2026-10-03決定、設計書11章）

- [x] リリース成果物の整備（2026-10-31）: `minerva-<os>-<arch>`と`minerva-operator-<os>-<arch>`を別ファイルで公開する（同一アーカイブにまとめない）。配布はGitHub Releases: `v*`タグのpushで`.github/workflows/release.yml`が`scripts/build-cli.sh`（変更なし）を実行し、`dist/`の11ファイル（2 CLI × 5ターゲット＋`checksums.txt`）を`gh release create`で公開する（`-`を含むタグはpre-release）。`actionlint`は通過。**未確認**: 実際にタグを切って走らせてはいない（初回リリース時に確認する）
- [x] リリースノートに「`minerva-operator`は運用者向け。対象インスタンスの`internal` entryPointに到達できる環境が必要で、テナントは使わない」と明記する（2026-10-31）。`.github/release-notes-header.md`を毎回のリリースノートの先頭に付ける（自動生成ノートはその後ろ）。READMEには記載済み

---

## レビュー由来の項目（2026-11-17 追加）

Product Experience ReviewとWeb Consoleのデザインレビューから、本書の範囲に当たる項目。正本は [`docs/todo/review-followup-implementation-todo.md`](review-followup-implementation-todo.md) で、状態はそちらで管理する。ここは索引で、本書の既存の項目は変更していない。

- **DES-24** Operator Consoleでクラスタとプラットフォームの健全性をどこまで扱うかを決める
- **IMP-30** クライアント側の強化
- **IMP-68** Operator Consoleに、決めた範囲の健全性の表示を足す
