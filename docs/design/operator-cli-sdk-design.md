# Operator CLI / SDK 設計

実装TODO（進捗の正本）: [operator-cli-sdk-implementation-todo](../todo/operator-cli-sdk-implementation-todo.md)

[ADR-0027](../adr/0027-separate-operator-cli-sdk-and-retire-bootstrap-cli-flags.md)の決定に基づき、[cli-sdk-design.md](./cli-sdk-design.md)（テナント向け）と対になるOperator向けCLI（`minerva-operator`コマンド）とGo SDKの設計をまとめる。テナント向け設計doc(以下「テナント設計doc」)の各章と対応する構造にしてあるため、共通する事項は差分のみを記述する。

## 1. 位置付けとスコープ

- 対象は**Platform Operator（minervaインスタンス自体の運用者）**であり、あるProjectの利用者(Tenant User)ではない([ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md))。呼び出し先は`IamPlatformAdminService`が中心で、`ProjectPlatformAdminService`（SDKのみ）と`ApplicationPlatformAdminService`（SDK＋CLI、孤児CRD一覧）が加わった
- テナント向けCLI/SDKとは**認証機構を共有しつつ、パッケージ・バイナリ・接続先を分離する**([ADR-0027](../adr/0027-separate-operator-cli-sdk-and-retire-bootstrap-cli-flags.md) Decision 1〜3)。OperatorもTenant Userと同じ`users`テーブルの1行であり([ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md) Decision 3)、新しいPrincipal型・新しいOAuth2クライアントは導入しない
- Web Consoleと同じ関係(ADR-0017の「Tenant Console/Operator Console分割」)がCLIにもそのまま当てはまる: デザイン(パッケージ共有)ではなくGoの`internal`可視性の都合上、共有部分は`cli/pkg/`という非`internal`のツリーに置く(3章)

## 2. リポジトリ構成

テナント設計doc 2章の構成に対し、以下を追加する。

```
/sdk/go/
  /operator/
    client.go              # operator.Client / operator.NewClient / functional options(paas.Client 8章と対の構造)
  /platformadmin/
    client.go              # IamPlatformAdminServiceClientの1:1ラッパー(sdk/go/iamと同じ形)
    catalog.go             # RegisterPermission/RegisterPredefinedRole
    bootstrap.go           # SeedIAMPermissions
    internalserviceaccount.go  # CreateInternalServiceAccount/ListInternalServiceAccounts/RotateServiceAccountSecret
    trustedsystemservice.go    # RegisterTrustedSystemService/InitializeServiceCatalog/RevokeTrustedSystemService/ListTrustedSystemServices/GrantRoleToServiceGroup
    operatoradmin.go       # WhoAmI/GrantOperator/RevokeOperator/ListOperators
    accessrequest.go       # CreateAccessRequest/WithdrawAccessRequest/ListAccessRequests
  /internal/dial/
    dial.go                # paas.NewClient・operator.NewClientが共有する「dial + bearer interceptor」ロジック(テナント設計doc 8章のNewClientから切り出し)
  # sdk/go/auth・sdk/go/internal/pagingはテナントSDKと完全に共用(変更なし)
/cli/
  /pkg/                    # 旧 /cli/internal から改称。cli-operatorから参照可能にするための非internal化(ロジックはほぼ無変更)
    /cmdutil/
    /config/
    /authcmd/
/cli-operator/
  /cmd/minerva-operator/main.go  # エントリポイント
  /internal/bootstrap/           # `minerva-operator bootstrap ...`
  /internal/serviceaccounts/     # `minerva-operator service-accounts ...`
  /internal/trustedsystemservices/  # `minerva-operator trusted-system-services ...`
  /internal/operators/           # `minerva-operator operators ...`
  /internal/orphanedresources/   # `minerva-operator orphaned-resources ...`
```

`sdk/go/operator`・`sdk/go/platformadmin`は`sdk/go/`配下に置く。Goの`internal`可視性は「`internal`という名前のディレクトリの直近の親配下」にのみ及ぶため、`sdk/go/`の外に置くと既存の`sdk/go/auth`・`sdk/go/internal/paging`を一切再利用できなくなる([ADR-0027](../adr/0027-separate-operator-cli-sdk-and-retire-bootstrap-cli-flags.md) Decision 1)。

## 3. `cli/pkg`化（既存テナントCLIの最小リファクタリング）

`cli/internal/{cmdutil,config,authcmd}`を`cli/pkg/{cmdutil,config,authcmd}`へ改称する。`cli-operator`はテナント設計doc内で「完全に汎用」と確認済みの以下をそのまま再利用する。

| パッケージ | 変更内容 |
|---|---|
| `cmdutil`(output/confirm/terminal/collect/flags) | 変更なし(コピーではなくimport) |
| `cmdutil.FriendlyError` | `PermissionDenied`等のメッセージ文言を呼び出し元が上書きできるようテーブル引数化。Operator CLIは「RoleBinding不足」ではなく「Operator権限が必要(`platform_operators`未登録。`minerva-operator operators whoami`で確認可能)」という文言を渡す |
| `config.Store` | 設定ディレクトリ名(`"minerva"`)を引数化。テナントCLIは`"minerva"`(既定値、後方互換)、Operator CLIは`"minerva-operator"`を指定し、`~/.config/minerva-operator/config.yaml`に分離する |
| `authcmd` | `--client-id`のデフォルト値(`"minerva-cli"`)をコンストラクタ引数化。値自体はテナント・Operator双方で当面同じ`"minerva-cli"`のままでよい(4章) |

いずれも外部契約(コマンドのUX)は変わらない、内部実装のみのリファクタリング。既存テナントCLIの全テストがリネーム後もGREENであることを確認する。

パッケージのdocコメントに、「`cli-operator`という同一Goモジュール内の別ツリーから参照可能にすることのみが目的であり、モジュール外への公開・後方互換性コミットメントは意図していない」旨を明記する([ADR-0027](../adr/0027-separate-operator-cli-sdk-and-retire-bootstrap-cli-flags.md) Risks)。

## 4. 認証

テナント設計doc 4章と**完全に同じ仕組みを再利用する**。新しいOAuth2クライアント・新しいscope/audienceは追加しない([ADR-0027](../adr/0027-separate-operator-cli-sdk-and-retire-bootstrap-cli-flags.md) Decision 2、Alternative 2で「新設しない」を選んだ理由を参照)。

- `minerva-operator auth login`は`cli/pkg/authcmd`をそのまま呼ぶ。device flowの相手先(HydraのRFC 8628のエンドポイント、ADR-0166)・Hydraクライアント(`minerva-cli`)はテナントCLIと同一
- Operator性(`platform_operators`所属)はaudience/scopeではなく、サーバー側`requireOperator`/`IsOperator`がトークンの`sub`(User ID)から都度判定する。CLI側は資格情報を何ら区別しない
- 資格情報の永続化先はテナントCLIと分離する: `~/.config/minerva-operator/credentials.json`(3章の`config.Store`と同じ理由。`sdk/go/auth.Store`は既にパス引数化されているため変更不要)

## 5. 設定・プロファイル管理

テナント設計doc 5章の`Profile{Endpoint, ClientID, DeviceAuthURL, TokenURL}`をそのまま再利用する(`cli/pkg/config`)。相違点は**`Endpoint`が指す先**のみ。

- テナントCLIの`Endpoint`はTraefikの`web`エントリポイント(公開Gateway)
- Operator CLIの`Endpoint`は**Traefikの`internal`エントリポイント**(`platform-admin-routers.yml`、ForwardAuthを経由する`IamPlatformAdminService`専用ルート)を指す。`iam-admin`のPlatform HTTPポートに直接ダイヤルしてはいけない — `requireOperator`/`callerPrincipal`はTraefikのForwardAuthミドルウェアが付与する`X-Minerva-Principal-*`ヘッダにのみ依存しており、これを経由しないアクセスは呼び出し元を識別できず機能しない([ADR-0027](../adr/0027-separate-operator-cli-sdk-and-retire-bootstrap-cli-flags.md) Decision 3)。ローカル開発では`localhost:8001`(Procfileの`--entrypoints.internal.address=:8001`)
- `IamPlatformAdminService`は本番運用上、外部非公開のIngress/ルーティング境界の内側にのみ存在する([ADR-0022](../adr/0022-iam-platform-admin-network-boundary.md) Decision 3)。Operator CLIはこの内部ネットワーク/VPN配下の端末から実行することを前提とする運用上の制約であり、CLI自体がこれを技術的に強制するものではない(到達できなければ単に接続が失敗する)

## 6. コマンド体系

```
minerva-operator <resource> <verb> [args] [flags]
```

| コマンド | 対応RPC |
|---|---|
| `minerva-operator auth login\|revoke` | (`cli/pkg/authcmd`共有、RPC呼び出しなし) |
| `minerva-operator config profiles create\|list\|use` | (`cli/pkg/config`共有、RPC呼び出しなし) |
| `minerva-operator bootstrap seed-iam-permissions` | `SeedIAMPermissions` |
| `minerva-operator bootstrap enable-internal-project-core-services` | `ProjectPlatformAdminService.EnableCoreServicesForInternalProject`（ADR-0057） |
| `minerva-operator service-accounts create --name=<x>` | `CreateInternalServiceAccount` |
| `minerva-operator service-accounts list` | `ListInternalServiceAccounts` |
| `minerva-operator service-accounts rotate-secret <service_account_id>` | `RotateServiceAccountSecret`（ADR-0043） |
| `minerva-operator trusted-system-services register --service-account=<id> [--service-name=<name> --operator-endpoint=<addr>] [--service-group=<name>]` | `RegisterTrustedSystemService` |
| `minerva-operator trusted-system-services init-catalog --service-name=<name>` | `InitializeServiceCatalog` |
| `minerva-operator trusted-system-services revoke --service-account=<id>` | `RevokeTrustedSystemService` |
| `minerva-operator trusted-system-services list` | `ListTrustedSystemServices` |
| `minerva-operator identity-providers create --id=<id> --type=oidc\|github --client-id=<id> --client-secret-file=<path\|-> [--issuer=<url>] [--base-url=<url>] [--display-name=<x>] [--scope=<s>...] [--enabled=false]` | `CreateIdentityProvider`（ADR-0120。`client_secret`はフラグ値で受けず、ファイルまたは標準入力(`-`)から読む。シェル履歴・プロセス一覧に残さないため） |
| `minerva-operator identity-providers update --id=<id> [--display-name=… --issuer=… --base-url=… --client-id=… --scope=…] [--client-secret-file=<path\|->]` | `ListIdentityProviders`で現在値を取得し、指定したフラグだけ上書きして`UpdateIdentityProvider`（RPCは全項目置換のため、未指定フラグを空で送ると消えてしまう）。`--client-secret-file`省略時は保存済みsecretを保持 |
| `minerva-operator identity-providers enable\|disable --id=<id>` | `SetIdentityProviderEnabled` |
| `minerva-operator identity-providers delete --id=<id> [--yes]` | `DeleteIdentityProvider` |
| `minerva-operator identity-providers list` | `ListIdentityProviders` |
| `minerva-operator operators whoami` | `WhoAmI` |
| `minerva-operator operators grant --user=<id>` | `GrantOperator` |
| `minerva-operator operators revoke --user=<id>` | `RevokeOperator` |
| `minerva-operator operators list` | `ListOperators` |
| `minerva-operator orphaned-resources list [--kind=<kind>]` | `ApplicationPlatformAdminService.ListOrphanedResources`（ADR-0082。`IamPlatformAdminService`以外で初めて載るOperator RPC。参照のみ。合計件数・打ち切り通知はstderrへ出し、`-o json`を壊さない） |

`RegisterPermission`/`RegisterPredefinedRole`(サービス自身が起動時に呼ぶ)・`GrantRoleToServiceGroup`(信頼済みServiceAccount自身が自らの資格情報で呼ぶ。ADR-0098)は、人間のOperatorが対話的に叩く操作ではないため、SDK(`sdk/go/platformadmin`)には1:1で含めるがCLIコマンドは追加しない。

作成系コマンドの一度きりの`client_secret`表示・破壊的操作(`revoke`)の確認プロンプトは、テナント設計doc 7章の方針(`cmdutil.Confirm`、`--yes/-y`)をそのまま踏襲する。

## 7. 共通UX / 8. SDK設計 / 9. バージョニング / 10. テスト戦略

いずれもテナント設計doc 7〜10章と同一の方針を採る(出力フォーマット`--output`、ページネーション、エラー表示、1:1 SDKラッパー、`bufconn`による単体テスト、`cobra.Command.Execute`による統合テスト)。差分はSDKラッパーの対象が`IamPlatformAdminServiceClient`である点のみ。

## 11. 未決定・要検討事項

- Operator向けのアクセス申請CLI(`access-requests list/create/withdraw`)は、Operator Consoleで既にUX込みで実装済みのため、当面SDK(`sdk/go/platformadmin/accessrequest.go`)止まりとしCLIコマンド化は見送る(YAGNI、要求が出た時点で追加)
- ~~`minerva-operator`を公開リリース物に同梱するか~~: **決定（2026-10-03、lon9）**。本プロジェクトはOSSとして公開し、利用者は各インスタンスの運用者（セルフホスト）であるため、公開リリース物に同梱する。(1) 成果物は`minerva-<os>-<arch>`（テナント向け）と`minerva-operator-<os>-<arch>`（運用者向け）で別ファイルにし、同じアーカイブにまとめない（取り違え防止）。(2) READMEとリリースノートに「運用者向け。対象インスタンスの`internal` entryPointに到達できる環境が必要で、テナントは使わない」と明記する。(3) `scripts/build-cli.sh`は変更しない（無条件にビルドする現状のまま）。(4) 配布はGitHub Releasesとし、`v*`タグのpushで`.github/workflows/release.yml`が公開する（2026-10-31）。リリースノートの先頭には`.github/release-notes-header.md`（上記(2)の注意書き）が付く。運用者向けを別リポジトリ・別タグにする案は、リリース作業が二重になるため見送り
