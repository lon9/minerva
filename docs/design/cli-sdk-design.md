# CLI / SDK 設計

実装TODO（進捗の正本）: [cli-sdk-implementation-todo](../todo/cli-sdk-implementation-todo.md)

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 2章・6章・9章で定義した Client Layer のうち、CLI（`minerva`コマンド）とGo SDKの設計をまとめる。現時点でコントロールプレーンのサービスはIAMのみだが、[control-plane-architecture.md](../architecture/control-plane-architecture.md) 3章の通りProject/Application/Build等が今後追加される前提であり、**新サービス追加のたびにCLI/SDKの既存コード（他サービスのコマンド・パッケージ）へ手を入れずに拡張できること**を設計上の最優先事項とする。

## 1. 位置付けとスコープ

- CLIはSDKの上に構築する（CLI → SDK → 生成gRPCスタブ、の一方向依存）。CLI自身はgRPC呼び出しを直接書かず、必ずSDKの`Client`経由で呼ぶ。これにより「SDKでできることは全てCLIでもできる」を構造的に保証し、SDKのテストカバレッジがCLIの動作保証を兼ねる
- 対象は**外部クライアントとして Gateway 経由でControl Plane Servicesを呼ぶ**利用者（人間の対話的操作、CI/CDスクリプト、Terraform provider等の将来の自動化ツール）。`pkg/authz`（[iam-service-design.md](./iam-service-design.md) 6.3章）のようなサービス間内部通信のクライアントとは別物であり、混同しない
- Web Console（ブラウザSPA）とは同じprotoから生成するが実装は共有しない。ブラウザはgRPC-Webの制約からConnect Protocolを使う（[ADR-0014](../adr/0014-connect-rpc-for-browser-api-access.md)）のに対し、CLI/SDKはネイティブGoバイナリでその制約がないため**素のgRPC**をGateway経由で直接話す。TraefikはgRPC/HTTP2をネイティブサポート済み（[control-plane-architecture.md](../architecture/control-plane-architecture.md) 4.1章）であり追加のGateway側実装は不要

## 2. リポジトリ構成

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 6章のリポジトリ構成案に以下を追加する。

```
/sdk/
  /go/
    client.go              # Client構造体本体、NewClient、認証・接続の共通処理
    auth/                  # トークン取得・資格情報キャッシュ（4章）。CLIと共用
    iam/                   # IamAdminService/IamAuthzServiceのSDKラッパー（8章）
    internal/paging/       # page_token/page_sizeのイテレータ共通実装
    # 将来: /project/ /application/ ... サービスが増えるたびにサブパッケージを追加するだけ
/cli/
  /cmd/minerva/main.go     # エントリポイント。各サービスのコマンドツリーを登録するだけ
  /pkg/cmdutil/            # 設定読み込み、SDK Client構築、出力フォーマッタ等の共通処理（cli-operatorからも再利用、docs/design/operator-cli-sdk-design.md 3章）
  /pkg/config/             # 5章のprofile/context管理（同上）
  /internal/iam/           # `minerva iam ...` サブコマンド群（6章、テナントCLI専用）
    # 将来: /internal/project/ ... サービスが増えるたびにパッケージを追加するだけ
```

**モジュール構成の決定**: `/sdk/go`は`proto/paas`とともにネストされた独立Goモジュール（`github.com/lon9/minerva/sdk/go`、`github.com/lon9/minerva/proto/paas`）として切り出し済み。`/cli`・`/cli-operator`は引き続き既存の単一Goモジュール（`github.com/lon9/minerva`、`go.mod`）に含める。**`/sdk/go`配下は`services/...`や`pkg/rbac`等サーバー内部実装への`import`を一切行わない**（生成された`proto/paas/**/*.pb.go`のみに依存する）という制約は、モジュール分割後は`sdk/go`のgo.modが`services/...`・`pkg/...`を含むルートモジュールを`require`していない（依存グラフに存在しない）ことで構造的に保証される — `sdk/go/importconstraint_test.go`の`go list -deps`チェックは分割後も念のため残す。開発時はリポジトリルートの`go.work`（`use: . ./proto/paas ./sdk/go`）がワークスペース内の相互参照を解決し、各モジュールの`go.mod`は`replace`ディレクティブでローカルパスを指す（未公開モジュールをworkspace外で解決しようとすると`go list -m`等がVCS取得を試みて失敗するため、`replace`は`go.work`の`use`だけでは代替できない）。SDKを将来サーバー本体と異なるリリースサイクルで配布したくなった場合（[control-plane-architecture.md](../architecture/control-plane-architecture.md) 9章の`gcloud`的アプローチを踏襲するなら独立バージョニングが自然）、`sdk/go/vX.Y.Z`・`proto/paas/vX.Y.Z`のようなnested moduleタグを打つだけでよく、リポジトリ分割は不要。

## 3. 通信方式

- CLI/SDKはGatewayに対し標準の`google.golang.org/grpc`クライアントで接続する。TLSはGatewayの証明書に対して通常のCA検証を行う（サービス間mTLSとは別軸。Gatewayから外側は通常の公開エンドポイントに対するTLS）
- リクエストには`Authorization: Bearer <access_token>`をgRPCメタデータとして付与する。付与とトークン更新は`sdk/go/client.go`の`grpc.UnaryClientInterceptor`に閉じ込め、各サービスラッパー（8章）はトークンの存在を意識しない
- 呼び出し先エンドポイント（Gatewayのホスト名）は5章のprofile設定から解決する。ハードコードしない（OSSセルフホスト前提、[ADR-0016](../adr/0016-oss-public-cloud-positioning-web-console.md)のため、指す先のminervaインスタンスは利用者ごとに異なる）

## 4. 認証

Userの認証フローはOAuth2 Device Authorization Grant（RFC 8628）を採用する。決定の背景・却下した代替案は[ADR-0018](../adr/0018-cli-device-authorization-grant.md)を参照。エンドポイントはHydra標準のRFC 8628で、承認画面だけをIAM Adminが持つ（[ADR-0166](../adr/0166-device-authorization-is-unified-on-hydra-native-rfc-8628-and-mcp-uses-it.md)）。クライアントは固定の公開クライアント`minerva-cli`。ServiceAccount認証は既存方針（[iam-service-design.md](./iam-service-design.md) 3章）どおりClient Credentialsグラントを使う。

| 認証方式 | コマンド | 用途 |
|---|---|---|
| Device Authorization Grant | `minerva auth login` | 対話的な個人利用 |
| Client Credentials | `minerva auth login --service-account-key=<file>` または環境変数 | CI/CD等の非対話的利用 |

### 4.1 資格情報の解決順序

SDKは以下の優先順位で資格情報を解決する（Google Cloud SDKのApplication Default Credentialsに類似したパターン）。CLIとSDKはこの解決ロジックを`sdk/go/auth`として共有する。

1. `paas.WithServiceAccountKey(...)`等、コード上で明示された資格情報（SDKを直接使うプログラムのみ）
2. 環境変数 `MINERVA_SERVICE_ACCOUNT_CLIENT_ID` / `MINERVA_SERVICE_ACCOUNT_CLIENT_SECRET`
3. `minerva auth login`で保存済みのUser資格情報（4.2節のキャッシュファイル）

これにより、`minerva`でログイン済みの開発者が同じ認証情報を使ってSDKベースのスクリプトをそのまま動かせる。

### 4.2 資格情報の永続化

- 保存先: `os.UserConfigDir()`基準（Linux: `$XDG_CONFIG_HOME/minerva`、既定`~/.config/minerva`）配下の`credentials.json`。ファイルパーミッションは`0600`で作成する
- 保存内容: profile（5章）ごとのrefresh token、access tokenとその`exp`（次回起動時に無駄なリフレッシュを避けるため）。access tokenそのものをキャッシュしても[iam-service-design.md](./iam-service-design.md) 3章の短いTTL（5〜15分目安）によりすぐ失効するため、**実質的な永続化対象はrefresh token**
- [ADR-0015](../adr/0015-spa-token-storage-without-bff.md)（Web Consoleはメモリ内保持のみ・永続化しない）との関係: Web Consoleの脅威モデルはブラウザのXSSによる窃取であり、「ページリロードで消える」ことが対策として意味を持つ。CLIはブラウザJSではなくローカルファイルシステム上で完結するネイティブプロセスであり、そもそもプロセスをまたいで状態を持たない限りCLIとして機能しない（`kubectl`の`~/.kube/config`、`gcloud`の`~/.config/gcloud`と同じ前提）。したがって脅威モデルが異なり、ADR-0015の対象外として扱う。ファイルパーミッション`0600`とTTLの短さ（10分、`deploy/dev/compose/hydra/hydra.yml`）が対応する防御線になる
- `minerva auth revoke`でHydraの`/oauth2/revoke`を呼びrefresh tokenを失効させたうえで、ローカルの`credentials.json`から該当profileのエントリを削除する

### 4.3 トークン更新

- gRPC呼び出し前に`exp`を見て事前更新（Web Consoleの5.2章と同様の方針）。同時に複数のgRPC呼び出しが飛ぶケース（バッチ処理等）に備え、更新処理はsingle-flightにする
- リフレッシュ自体が失敗した場合（refresh token失効・Hydra側でのServiceAccount/Client無効化等）、CLIは`unauthenticated`エラーとともに`minerva auth login`への再ログインを促すメッセージを表示する（7章のエラーメッセージ方針）

## 5. 設定・プロファイル管理

minervaはOSS配布・セルフホスト前提（[ADR-0016](../adr/0016-oss-public-cloud-positioning-web-console.md)）であり、1人の利用者が複数のminervaインスタンス（自宅の検証環境、会社のインスタンス等）を使い分ける状況を最初から想定する。`kubectl`のcontext、`gcloud`のconfigurationsと同様に**名前付きprofile**で管理する。

- 設定ファイル: `~/.config/minerva/config.yaml`（`os.UserConfigDir()`基準）。秘匿情報は含まない(Gatewayエンドポイント、OAuth2クライアントID、デフォルトprofile名等のみ)。資格情報は4.2節の通り別ファイル
- コマンド:
  - `minerva config profiles create <name> --url=<public-url>`（接続設定は `<url>/iam/device/config` から取得、IMP-46）
  - `minerva config profiles list` / `minerva config profiles use <name>`
  - グローバルフラグ`--profile=<name>`で一時的に切り替え可能(未指定時はconfig.yamlの既定profile)
- Project ID等の「よく使うが毎回打つと冗長な値」は将来的にprofileへのデフォルト値保存を検討できるが、Phase1ではコマンドライン引数必須とする(黙示のコンテキストで誤ったProjectを操作する事故を避けるため。破壊的操作が多いIAM領域では明示性を優先する)

## 6. コマンド体系とサービス拡張性

### 6.1 命名規則

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 9章の方針どおり`gcloud`的な体系を踏襲する。

```
minerva <service> <resource> <verb> [args] [flags]
```

例: `minerva iam service-accounts create --project=<id> --name=ci-bot`、`minerva iam role-bindings list --project=<id>`

### 6.2 生成 vs 手書きの決定

CLIのコマンド実装(フラグ定義・確認プロンプト・出力整形)は**protoから自動生成せず手書きする**。理由:

- RPCとCLIコマンドは1:1に対応するとは限らない。例えば`CreateServiceAccountResponse`が一度きり返す`client_secret`は、CLIでは目立つ警告付きで表示する必要があるなど、RPC単位の自動変換では表現しづらいUX上の配慮が多い
- 破壊的操作(`Delete*`)には7章の確認プロンプトが必要で、これは機械的なマッピングでは決定できない
- `gcloud`/AWS CLIも生成クライアントの上に手書きコマンド層を置く構成であり、実績のあるパターンに従う

一方、**SDK(8章)の各サービスラッパーはproto定義に忠実な1:1のメソッド**とし、コマンド側の判断(プロンプト表示、出力整形)はCLI側(`/cli`)にのみ持たせる。将来的にRPC数が増え手書きコストが無視できなくなった場合、定型部分(ページネーション付き`List`のコマンド化等)だけをテンプレートから生成する余地は残すが、現時点では対象RPC数が少なくYAGNI

### 6.3 サービス追加時の拡張パターン

新しいサービス(例: Project Service)を追加する際、既存コード(`/cli/pkg/iam`等)への変更は一切不要にする。

```go
// cli/pkg/<service>/cmd.go が満たすべき最小の形
package project

func NewCommand(f *cmdutil.Factory) *cobra.Command {
    root := &cobra.Command{Use: "project"}
    root.AddCommand(newListCommand(f), newCreateCommand(f) /* ... */)
    return root
}
```

```go
// cli/cmd/minerva/main.go — 新サービス追加時にここへ1行足すだけ
root.AddCommand(iam.NewCommand(f))
root.AddCommand(project.NewCommand(f)) // 新規サービス追加時に足す行
```

`cmdutil.Factory`は5章のprofile解決・8章のSDK `Client`構築・7章の出力フォーマッタ生成をまとめた共有コンテキストであり、各サービスパッケージはこれ経由でSDKクライアントを取得する(`f.Client().Project`のような形。8章)。サービスパッケージ間の相互依存は発生しない設計とする。

### 6.4 宣言的な `plan` / `apply`

`minerva plan -f <manifest>`と`minerva apply -f <manifest>`は、サービス別コマンド群とは別のトップレベルコマンド（`cli/pkg/manifestcmd`）。マニフェストの解析、依存順、差分、書き込みは`sdk/go/manifest`にあり（[ADR-0130](../adr/0130-declarative-apply-with-names-field-mask-updates-and-etag.md)）、CLIはファイル入力（`-f -`で標準入力）、フラグ、確認プロンプト、出力整形だけを持つ。確認プロンプトをSDKに持ち込まない（6.2章の方針）。

- フラグ: `--project`／`--environment`（`metadata`を上書き）、`--yes`（確認の省略）、`--allow-replace`、`--manager`、`--adopt`、`--prune`／`--force-prune`（マニフェストに無い、そのmanagerの印付きのApplication・Function・Job・CustomDomain・Database・Topic・Subscription・Bucket・Secretを削除。半数超は`--force-prune`が要る。データを持つ種別（Database・Bucketなど）は名前の再入力が必須で`--yes`では省略できない。`--prune-environments`で自分の印のEnvironmentも対象にでき、印の無い子（VolumeとWorkspaceを含む。Workspaceは印を持てないので1件でもあれば拒否）がいると拒否、名前の再入力が必須。ADR-0130決定16）、`--wait-timeout`、`-o table|json`。
- `plan`は何も書かない。`apply`は計画を表示→確認→適用。差分が無ければ何もしない。`-o json`のときは標準出力を結果のJSONだけにし、人向けの計画は標準エラーへ出す。
- `kind: Secret`は名前と`description`だけを宣言し、値は書けない。Secretの削除（`--prune`）はソフトデリートで、他のデータを持つ種別と同じく名前の再入力を求める（ADR-0130決定9）。
- 変更不可フィールドの差（置換）は`--allow-replace`が無ければ、何も変えずに拒否する。Database・Topic・Subscription・Bucketの置換は保存データが消えるため、`--yes`でも省略できない**リソース名の再入力**を標準入力から求める。
- 失敗は最初の1件で止め、巻き戻さない。途中で止まった（`skipped`が出た）ときは非ゼロで終了する。末尾の`pending`（CustomDomainのDNS待ちなど）は正常終了。
- `minerva export --project <p> [--environment <e>]`は、既存リソースを`apply`が読めるマニフェストとして標準出力へ書く（`sdk/go/manifest.ExportProject`）。リダイレクトでファイルにする。`spec`はCreateリクエストと同名のフィールドだけをライブから写し、id・状態・etagなどの出力専用の値は出さない。参照（SubscriptionのTopic、CustomDomainの対象）はidでなく名前で書く。Configは最新のrevisionだけを`config_name`で出し、秘密値は出さない（`secretRefs`の参照をそのまま書く）。出せないリソース（対象が消えたCustomDomain）は飛ばして標準エラーに警告を出し、一覧の読み取りに失敗したら途中までのマニフェストを出さずに失敗する。`--environment`を付けるとそのEnvironmentと中身だけを出し、Project直下のSecret・Topic・Subscription・Bucketは含めない。Secretはメタデータだけを出し、削除済みは含めない。`-o json`は受け付けない。Applicationの`release`は出さない（ライブのReleaseから宣言を復元する仕様が未定）。

## 7. 共通UX

- **出力フォーマット**: グローバルフラグ`--output`/`-o`(`table`(既定)、`json`、`yaml`)。`table`は人間向け、`json`/`yaml`はスクリプト向け。各コマンドはリソースの構造体をそのまま返し、`cmdutil`の共通プリンタが整形する。人間向けのカラム選定(`table`時にどのフィールドを出すか)のみ各コマンドが指定する
- **`json`/`yaml`の標準出力の契約**（2026-12-25。`minerva`と`minerva-operator`に共通）: リリース後は変えない。
  - 標準出力は1つの文書だけにする。確認、進み具合、案内、警告は標準エラーへ出す。1度しか見せない秘密は文書にだけ入れ、標準エラーには出さない。
  - 一覧は配列、1件はオブジェクト。作成と更新は`get`と同じ形を返す。返すリソースが無い操作は、RPCの応答をそのまま返す（空なら`{}`）。キーはprotoのJSON表現（`lowerCamelCase`）に揃える。
  - `--wait`を付けても形は変わらず、待った後の状態を1度だけ出す。待機に失敗した時も、IDが分かるように文書を出してから0以外で終わる。
  - 順に届くもの（ログ、通知の`watch`、対話の`ai chat`）は、1件ごとに1つの文書を出す。
  - 中身そのものを出すコマンド（`objects get`、`secrets access`、`builds logs`、`functions invoke`、`workspaces exec`など）、`auth`、`version`は`--output`に従わない。
  - 不明な`--output`は、RPCを呼ぶ前に断る。
  - 実装は`cmdutil`の`PrintResult`、`Notes`、`AwaitResult`。標準出力へ直接書く所は、`rootcmd`のテストが一覧で見張る。
- **ページネーション**: `List*`系はSDK側(8章)でイテレータとして`page_token`を隠蔽するため、CLIコマンドはページングを意識しない。ただし大量データ時に備え`--limit`フラグで打ち切れるようにする
- **破壊的操作の確認**: `Delete*`系コマンドは対話端末では確認プロンプトを表示し、`--yes`/`-y`の指定時だけスキップする。非TTY実行時(CI、パイプ)で`--yes`が無いときは、プロンプトを出さずに「`--yes`を付ける」旨のエラーで拒否する(付け忘れたスクリプトで削除が走らないようにするため、DES-18)。[control-plane-architecture.md](../architecture/control-plane-architecture.md) 3章のMCP Adapterにおける「dry-run→確認→実行」と同じ思想をCLIにも適用する
- **エラー表示**: gRPCの`status.Code`を人間向けメッセージにマッピングする。`NotFound`・`AlreadyExists`はサーバーのメッセージ(どのリソースかが入っている)をそのまま主文にし、`PermissionDenied`はサーバーのメッセージの後ろに次の行動を補足する(DES-18)。表に無いコードは、gRPCの枠(`rpc error: code = ...`)を外して`<code>: <メッセージ>`で出す。特に`Unauthenticated`→「`minerva auth login`を実行してください」、`PermissionDenied`→「この操作には対象Projectでの権限が必要です(RoleBinding不足の可能性)」等、[iam-service-design.md](./iam-service-design.md) の認可モデルを知らないユーザーでも次のアクションが分かる文言にする。生のgRPC statusは`--verbose`時のみ表示する。サービスの応答が無いまま終わった呼び出し（Traefikの本文の無い500、呼び出し側の期限切れ`context deadline exceeded`）は、認可などの依存サービスが使えない可能性を示す文にする。SDKの既定の期限とTraefikのForwardAuthの打ち切りがどちらも30秒で、どちらになるかは決まらない。呼び出し元が文脈を足して包んだエラーは書き換えない

## 8. SDK設計

```go
package paas // sdk/go

type Client struct {
    IAM *iam.Client // 8.1節。将来: Project *project.Client 等をフィールド追加するだけ
}

func NewClient(ctx context.Context, opts ...Option) (*Client, error)

// Option (functional options pattern)
func WithProfile(name string) Option        // 5章のprofileから解決
func WithEndpoint(gatewayHost string) Option // 明示指定(profileより優先)
func WithServiceAccountKey(clientID, clientSecret string) Option
```

### 8.1 サービスラッパーの形

`sdk/go/iam`は生成された`iamv1.IamAdminServiceClient`/`iamv1.IamAuthzServiceClient`をラップし、以下を提供する。

- 認証インターセプタ・エンドポイント解決を隠した接続確立(利用者は`grpc.Dial`を書かない)
- `List*`のページネーションをGoのイテレータ(`iter.Seq2[T, error]`、Go 1.26で標準化された`range-over-func`を利用)に変換し、呼び出し側で`page_token`を手で回さなくてよいようにする

```go
for sa, err := range client.IAM.ListServiceAccounts(ctx, projectID) {
    if err != nil { /* ... */ }
    // sa は *iamv1.ServiceAccount
}
```

- RPC自体の意味(引数・返り値の型)はproto定義に忠実な1:1マッピングに留める。6.2節の通りUX上の判断(確認プロンプト等)はSDK層には持ち込まず、常にCLI(呼び出し側)の責務とする。これによりSDKは「Terraform providerやMCP Adapterなど、対話的な確認プロンプトが不要な別のクライアントからも安全に再利用できる」薄いライブラリであり続ける

### 8.2 将来のサービス追加時の拡張パターン

`sdk/go/project`のような新しいサブパッケージを追加し、`Client`構造体に`Project *project.Client`フィールドを1つ足すだけで済む。既存の`sdk/go/iam`のコードには一切変更が入らない(2章のモジュール分割制約と同じ「他パッケージへの依存を持たない」設計にしておくことで保証する)。

## 9. バージョニングと後方互換性

- CLI自体のバージョン(`minerva version`で表示)は、個々のサービスのproto APIバージョン(`paas.iam.v1`等)とは独立してリリースする。将来複数サービスが混在した時点で、`minerva version`は「CLIバージョン + ビルド時にリンクされた各サービスのprotoバージョン一覧」を表示する形に拡張する。現時点ではサービスがIAMのみのためこの一覧表示は自明であり、実装は先送りする(YAGNI)
- proto側のフィールド追加は後方互換([iam-service-design.md](./iam-service-design.md) 8章の方針と同じ)なので、CLI/SDKの出力に新フィールドが増えても既存の`--output=json`利用者のスクリプトを壊さない。ただし`table`出力のデフォルト列に新フィールドを追加するかはコマンドごとに判断する(無条件に全フィールドを表示すると出力が肥大化するため)
- `v1`→`v1alpha1`のような非互換版が将来並行提供された場合、CLIは常に安定版(`v1`)のみを既定で使い、プレビュー機能は`--api-version`のような明示フラグの下に隠す方針とするが、該当するケースが出るまで具体的な実装は未着手のままにする

## 10. テスト戦略

[AGENTS.md](../../AGENTS.md)・`.claude/rules`のtesting方針のTDD方針に合わせ、以下の3層で構成する。

| 層 | 対象 | 手法 |
|---|---|---|
| Unit | `sdk/go`の各サービスラッパー、`cli/pkg/cmdutil`の出力フォーマッタ | `google.golang.org/grpc/test/bufconn`でモックgRPCサーバーを起動し、実際のgRPC経路でSDKをテストする(ネットワークI/Oなし) |
| Integration | CLIコマンド(`cobra.Command.Execute`)とSDKの結合 | コマンドの標準出力・終了コードを検証。認証部分は4章のresolverをモック資格情報プロバイダに差し替える |
| E2E | `minerva auth login`(device flow)からリソース操作までの一連の流れ | 既存の「real-Hydra E2E」パターン(`e2e/...`、実Hydra + testcontainers)を踏襲し、device flowのポーリング・承認・トークン取得を実際のHydraに対して検証する。[AGENTS.md](../../AGENTS.md)のDocker/WSL2の制約に従い、Docker不可時はビルド確認のみに留める |

## 11. 未決定・要検討事項

- Terraform provider等、SDKを利用する追加のクライアントの要否とタイミング(現時点で具体的要求はなくYAGNI)
- `/sdk/go`の外部公開(Go modules proxy経由での配布)タイミング。現状はmonorepo内利用のみを想定し、公開パッケージとしてのAPI安定性コミットメントは未定義
- シェル補完(`minerva completion bash/zsh/fish`)、`minerva` self-update機構は、コマンド体系が複数サービスに広がり利用者数が増えてから優先度を判断する(現時点でYAGNI)
- ~~Device flowの検証用URLを表示するUIは、Hydra自体が提供するのか、IAM Admin側で簡易画面を用意する必要があるのか~~ → 解決済み。HydraはRFC 8628を提供するが画面は持たないので、入力・確認・完了の画面はIAM Adminが持つ（[ADR-0166](../adr/0166-device-authorization-is-unified-on-hydra-native-rfc-8628-and-mcp-uses-it.md)）
