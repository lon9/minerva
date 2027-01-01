# ADR-0027: テナントCLI/SDKとは別にOperator向けCLI/SDK（`minerva-operator`）を新設し、`cmd/iam-admin`のブートストラップCLIフラグを廃止する

**Date**: 2026-09-10
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[cli-sdk-design.md](../design/cli-sdk-design.md)は`/cli`・`/sdk/go`を「Gateway経由でControl Plane Servicesを呼ぶテナント向け利用者（人間・CI/CDスクリプト・将来のTerraform provider等）」専用と位置付けている。一方、`cmd/iam-admin`は現在も`-seed-iam-permissions`/`-bootstrap-project-service-account`/`-rotate-project-service-account-secret`/`-rehome-project-service-account`という4つのCLIフラグ（`flag.Bool`/`flag.String`でパースし、該当すれば該当処理だけ実行して即終了する隠しモード）を持ち続けている。

[ADR-0022](0022-iam-platform-admin-network-boundary.md)・[ADR-0024](0024-extend-operator-guard-to-catalog-bootstrap-rpcs.md)により、この4操作は既に`IamPlatformAdminService`の`SeedIAMPermissions`/`BootstrapProjectServiceAccount`/`RotateProjectServiceAccountSecret`/`RehomeProjectServiceAccount`としてRPC化され、`requireOperator`ガードの下でOperator Console（`web/operator-console/src/features/bootstrap/*`）から実行できるようになっている（`cmd/iam-admin/main.go`自身のコメントが「両者は同じ実装への2つの薄い入口」と明記している通り、CLIフラグとRPCハンドラは`admin.SeedIAMPermissions`等の同じGo関数を呼ぶだけの重複した入口）。加えて[ADR-0025](0025-trusted-system-service-role-binding-registry.md)・[ADR-0026](0026-generalize-internal-service-account-creation.md)により、内部ServiceAccountの作成/一覧・信頼済みシステムサービス登録もOperator Console専用のRPC/UIとして追加済みである。

この状態には2つの課題が残っている。

1. **CLIフラグがRPCの重複した入口のまま残っている。** 新しいOperator向けの到達手段（RPC）が存在するにもかかわらず、`cmd/iam-admin`のプロセス起動オプションという形の古い入口が廃止されずに残っており、「初期化はどこから行うのが正しいか」が2通り存在してしまっている。
2. **Operator ConsoleはWebブラウザ経由のGUIであり、CI/CDパイプラインやbrowserを開けない環境から自動化・スクリプト化する手段がない。** [cli-sdk-design.md](../design/cli-sdk-design.md)がテナント向けに提供している「CLI/SDK」に相当するものが、Operator向けには存在しない。

[ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md)は同じ構図（Operatorとテナント利用者は権限モデル・IA・ブラストラディウスが異なる）についてWeb Consoleを2つの別アプリに分割する決定を既に下している。CLI/SDKについても同じ論拠がそのまま当てはまる。

## Decision

1. **`/cli`・`/sdk/go`（テナント向け）とは別に、Operator向けのCLI/SDKを新設する。**
   - SDK: `sdk/go/platformadmin`（`iamv1.IamPlatformAdminServiceClient`を包む、`sdk/go/iam`・`sdk/go/project`と同じ「1:1・UX判断を持ち込まない」薄いラッパー）と、それを束ねるfacade `sdk/go/operator`（`paas.Client`と対になる`operator.Client{PlatformAdmin *platformadmin.Client}`）。いずれも`sdk/go/`配下に置くことで、既存の`sdk/go/auth`（device flow・resolver・credentials store）と`sdk/go/internal/paging`をそのまま再利用する（Goの`internal`可視性は`internal`ディレクトリの直近の親配下にのみ及ぶため、`sdk/go/`の外に置くとこれらを一切再利用できなくなる）。
   - CLI: 新しい別バイナリ`cli-operator/cmd/minerva-operator`。コマンド体系は`minerva-operator <resource> <verb>`(6.1章の命名規則を踏襲)で、`bootstrap`・`service-accounts`(`CreateInternalServiceAccount`/`ListInternalServiceAccounts`)・`trusted-system-services`・`operators`の4リソースを持つ。
   - `cli/internal/{cmdutil,config,authcmd}`は`internal`ディレクトリの可視性制約により兄弟ツリー`cli-operator/`から参照できないため、`cli/pkg/{cmdutil,config,authcmd}`へリネームして共有する(ロジック自体はほぼ無変更。`config.Store`の設定ディレクトリ名と`authcmd`のデフォルトclient-idのみ呼び出し元が指定できるよう最小限パラメータ化する)。

2. **認証は新設せず、既存のUser認証（Device Authorization Grant, [ADR-0018](0018-cli-device-authorization-grant.md)/[ADR-0019](0019-iam-admin-bridges-device-flow-to-hydra.md)）をそのまま再利用する。** OperatorはTenant Userと同じ`users`テーブルの1行に過ぎず([ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md) Decision 3)、`platform_operators`所属の有無はサーバー側の`requireOperator`/`IsOperator`が判定する。Operator CLI固有の新しいHydra OAuth2クライアントは登録しない——既存の`cfg.CLIClientID`・`/iam/device/*`ブリッジをそのまま使う。「別のCLIである」ことは、別バイナリ・別コマンド体系・別の接続先エンドポイント・別のローカル設定/資格情報ファイル(`~/.config/minerva-operator/`)で表現する。

3. **Operator CLI/SDKの接続先は、Traefikの`internal`エントリポイント(ForwardAuthを経由する`platform-admin-routers.yml`)に固定する。** `IamPlatformAdminService`のハンドラ(`connect_platform_admin.go`の`requireOperator`/`callerPrincipal`)はTraefikのForwardAuthミドルウェアが付与する`X-Minerva-Principal-*`ヘッダにのみ依存しており、これを経由しない直接ダイヤル(`iam-admin`のPlatform HTTPポートへの直接アクセス)では呼び出し元を識別できず、事実上機能しない。この制約はテナントCLIが今日Gatewayに対して行っているのと全く同じ仕組みであり、新しい種類の認可経路を追加するものではない。

4. **`cmd/iam-admin/main.go`の4つのCLIフラグと対応する`run()`内の分岐を削除する。** Operator CLIが同じ操作をRPC経由で提供するため、CLIフラグという重複した入口を維持する理由がなくなる。呼び出し先のGo関数(`admin.SeedIAMPermissions`等)自体・RPCハンドラの実装は変更しない。あわせて`README.md`のLocal development手順・`Makefile`の`seed`/`bootstrap-project-service-account`/`rotate-project-service-account-secret`ターゲットを、`minerva-operator bootstrap ...`を呼ぶ形に更新する。

## Alternatives Considered

### Alternative 1: `cli/internal/iam`と並べて`cli/internal/operator`を追加し、既存の`minerva`バイナリに`minerva operator ...`サブコマンドとして同居させる
- **Pros**: 新しいバイナリ・別リポジトリレイアウトが不要。`cli/internal/cmdutil`等のリネームも不要
- **Cons**: [ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md)がWeb Consoleについて却下した「単一アプリ内でnav/権限を分ける」構成をCLIで再現することになる。1つのバイナリにテナント向け操作とOperator向けの特権操作が同居すると、配布・公開範囲(「Operator CLIは内部ネットワーク/VPN配下でのみ配布する」等の運用judgment)を独立に制御できない。誤って`minerva operator bootstrap ...`をテナント利用者に案内してしまう事故のリスクも上がる
- **Why not**: Web Consoleの分割と同じ理由(利用者層・ブラストラディウス・到達性制御の独立性)がそのまま当てはまり、一貫性の観点からも別バイナリが妥当

### Alternative 2: Operator向けの認証にも専用のHydra OAuth2クライアント・専用のaudienceを新設する
- **Pros**: Hydraの管理画面でテナントCLIログインとOperator CLIログインを完全に区別できる
- **Cons**: ForwardAuthの検証(`services/iam/authz/forwardauth`)はAudienceベースで、テナント・Operator問わず単一の`"minerva-gateway"`audienceを既に共有しており(Web Console/Operator Console間でも同様)、Operator性の判定自体がaudienceではなく`platform_operators`テーブルの存在確認である以上、新しいOAuth2クライアントを増やしても認可上の意味を持たない。`devicegrant`ハンドラ群(`AuthorizeHandler`/`VerifyHandler`/`CallbackHandler`/`TokenHandler`)は現在単一の固定`ClientID`を前提にしており、複数クライアントを受け付けるには再設計が必要になる
- **Why not**: 認可上の実益がないまま`cmd/iam-admin`のdevice flowブリッジに複数クライアント対応という新たな複雑性を持ち込むことになり、コストに見合わない

### Alternative 3: `sdk/go/operator`・`cli-operator`を独立したGoモジュールとして切り出す
- **Pros**: テナントSDK/CLIとの依存関係が完全に分離される
- **Cons**: [cli-sdk-design.md](../design/cli-sdk-design.md) 2章が定めた「`/sdk/go`・`/cli`は当面単一モジュール」という方針を覆すことになる。現時点でOperator SDK/CLIを異なるリリースサイクルで配布する具体的要求がなく、YAGNI
- **Why not**: パッケージレベルの分離(`sdk/go/operator`・別バイナリ`cli-operator`)で「別のCLI/SDK」という要求は十分満たせ、モジュール分割のコストに見合わない

## Consequences

### Positive
- Operator専用の初期化操作(IAM permission seed、Project Serviceの信頼済みServiceAccount管理、内部ServiceAccount作成、信頼済みシステムサービス登録、Operator任命)を、ブラウザなしでCI/CD・スクリプトから実行できるようになる
- `cmd/iam-admin`のプロセス起動オプションという「隠れた」初期化経路が廃止され、初期化手段がOperator ConsoleとOperator CLIの2つ(いずれもRPC経由・`platform_operators`ベースの個人単位の監査証跡付き)に統一される
- `sdk/go/auth`・`cli/pkg/cmdutil`等の既存の汎用実装をそのまま再利用でき、認証・出力整形・確認プロンプトのロジックが2重化しない

### Negative
- リポジトリに`cli`/`cli-operator`という2つのCLIバイナリ、`sdk/go`配下に`iam`/`project`(テナント向け)と`operator`/`platformadmin`(Operator向け)という2系統のクライアントコードが存在することになり、新しいコントリビューターが把握すべき構成要素が増える
- `cli/internal/{cmdutil,config,authcmd}`のリネーム(`pkg/`化)に伴い、既存のテナントCLIのimportパスにも変更が入る(ロジック自体は不変)

### Risks
- Operator CLIの接続先が誤って公開Traefik routeの`web`エントリポイント(テナントGateway)に向けられた場合、`requireOperator`が呼び出し元を識別できずに全リクエストを拒否する(ADR-0022 Risksと同種の「意図しない設定ミス」のリスク。設定ミス自体はネットワーク到達性の問題であり、これによってOperator権限が不正に露出することはない——fail-closed)
- `cli/internal`から`cli/pkg`へのリネームを機に、将来「`cli/pkg`は外部にも公開されたAPIである」という誤解が生じる可能性がある。現時点では「`cli-operator`という同一モジュール内の別ツリーから参照可能にする」ことのみが目的であり、モジュール外への公開・後方互換性コミットメントは意図していないことをパッケージのdocコメントに明記する

## TDD Evidence

実装時に追記する。
