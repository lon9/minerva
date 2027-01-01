# サービス間連携シーケンス図

RPC が呼ばれたとき、どのサービスがどの順で何をするかをシーケンス図で示す資料集です。
サービスの全体構成（誰が誰を呼ぶか）は [control-plane-architecture.md](../control-plane-architecture.md) の 2.1〜2.5 のフローチャートが正本で、本資料はそれを **RPC 単位の時系列** に展開したものです（同 2.7 から本資料へリンクしています）。

## 読み方

1. まず [00-common-flows.md](./00-common-flows.md) を読む。ほぼ全 RPC が通る「認証 → 認可 → 監査・通知の記録」と、Environment を持つ RPC が通る「ワークロードクラスタの振り分け」を 1 回だけ説明している。
2. 各サービスのファイルでは、共通フローを **「共通 B」のように参照するだけ** にして、そのRPC固有の処理だけを描く。

## 収録の方針

全 RPC（proto の `rpc` 定義で約 300 本。数は変わるので目安）は網羅しない。次の RPC だけを図にする。

- 他サービスを呼ぶ RPC
- 副作用が大きい RPC（複数ステップ、補償処理、非同期の後続処理を持つ）

単純な Get / List は各ファイルの RPC 一覧表に 1 行で書く。

## 表記

- 実線の矢印は同期呼び出し、破線の矢印は応答、`-)` は応答を待たない非同期送信。
- 参加者名は `cmd/` のバイナリ名に合わせる（例: `project-admin`、`iam-admin`）。`cmd/` に無い外部コンポーネント（Traefik、Hydra、zot、CNPG、Postgres など）は、その製品名で書く。
- 各図の下に、根拠にしたコードの場所を書く。場所はファイルパスと関数名で示し、行番号は書かない（コードの変更ですぐにずれるため）。コードを変えたらここも直す。
- 内部サービス間の呼び出しは、Traefik を経由するか直接 gRPC かを注記する（混在しているため）。

## 収録状況

| ファイル | 内容 | 状態 |
|---|---|---|
| [00-common-flows.md](./00-common-flows.md) | 認証 (ForwardAuth)、認可 (CheckPermission)、信頼済みサービス呼び出し、監査・通知の記録、ワークロードクラスタの振り分け | 作成済み |
| [project.md](./project.md) | CreateProject、ListProjects、プロビジョニングの再収束、EnableService、DeleteEnvironment、DeleteProject / UndeleteProject、Project 削除の後始末 | 作成済み |
| [iam.md](./iam.md) | Workload Identity 交換・Binding 作成/削除・信頼の同期、ロール付与、ServiceAccount の作成・削除・孤児の掃除、Group メンバー追加、Access Request、User の停止 | 作成済み |
| [organization.md](./organization.md) | Organization 作成、メンバー除外とアクセス権削除、内部 RPC の呼び出し元、Owner ブートストラップ | 作成済み |
| [application-release.md](./application-release.md) | CreateApplication、CreateRelease、Promote / Rollback、Orchestrator の rollout 収束、webhook 起点の自動 Release、Job の手動実行、GitCredential の作成、GitHub App の紐付けとトークン発行 | 作成済み |
| [build.md](./build.md) | TriggerBuild / CancelBuild、Build Pod の実行と push 資格情報の発行、ログのアーカイブ、タグ削除を含む後始末 | 作成済み |
| [storage-registry.md](./storage-registry.md) | Bucket の作成・削除・復元、資格情報の発行、システムバケット、Registry のトークン発行とタグ削除、zot の S3 資格情報の更新 | 作成済み |
| [audit-notification.md](./audit-notification.md) | 監査イベントの取り込み、保持ポリシー更新、アーカイブ / prune Job、通知の取り込みと fan-out、Webhook 配信、WatchNotifications、Operator の送信、Project 削除時の後始末 | 作成済み |
| [database.md](./database.md) | Database の作成、手動・定期バックアップ、バックアップ用 S3 資格情報の更新、バックアップからの復元、削除とバックアップの後始末、Project / 環境削除時の後始末 | 作成済み |
| [pubsub.md](./pubsub.md) | Topic / Subscription の作成と収束ループ、資格情報の発行と失効、コンソール向けの発行・覗き見、削除と Project 削除時の後始末、Account の強制停止と再開 | 作成済み |
| [kv.md](./kv.md) | KVStore の作成と削除、パスワードの再生成、Application への接続情報の注入（`kv_refs`）、Project / 環境削除時の後始末 | 作成済み |
| [manifest.md](./manifest.md) | マニフェストの plan / apply（本人のトークンでのゲートウェイ呼び出し）、テンプレートの参照範囲と公開・取り消し、Project 削除時の後始末 | 作成済み |
| [secret.md](./secret.md) | Secret の版の追加、値の読み出し（Workload Identity、レート制限、監査）、削除とパージ、Project 削除時の後始末、マスター鍵のローテーション | 作成済み |
| [function.md](./function.md) | Function の作成・削除、ソースからのデプロイ（Build 成功後の自動有効化）、バージョンの作成と有効化、公開エンドポイントの認証（workload-auth）、InvokeFunction、定期実行と PubSub トリガー | 作成済み |
| [routing.md](./routing.md) | 独自ドメインの申請・DNS 検証・実体化（Verifier）・状態の同期（Syncer）、routing-controller による証明書とルート、削除と強制解放、Project の有効化と削除時の後始末 | 作成済み |
| [config.md](./config.md) | Environment ごとの ConfigRevision の作成（Secret 先書き・孤児の置き換え）、削除と GC、クラスタの振り分け、Project の有効化 | 作成済み |
| [metering.md](./metering.md) | UsageSourceService からの使用量の収集（リーダー選出、interval / snapshot、gap の閉じ方、日次の畳み込み）、Organization Owner による過去使用量の照会 | 作成済み |
| [workloadobs.md](./workloadobs.md) | ログ・メトリクスの読み取り（認可・Environment 解決・存在確認の順序、service proxy 経由）、Metering への使用量の提供、Project の有効化、alertmanager-bridge | 作成済み |
| [ai.md](./ai.md) | BYOK 資格情報の作成・更新・検証（疎通確認、暗号化、Organization owner の判定）、使う資格情報の解決、AnalyzeFailure / Chat（本人の Bearer による mcp-adapter 経由のツール使用、範囲検査、マスク、証拠の裏取り）、DesignArchitecture（マニフェストの検証）、Project 削除時の後始末 | 作成済み |
| [workspace.md](./workspace.md) | Workspace の作成（Volume のマウントと Application への通信許可を含む）、コマンドの実行、Project / 環境削除時の後始末 | 作成済み |
| [task.md](./task.md) | Task の期限切れ・クローズから Environment と資源の掃除、Task が持つ Volume の作成と掃除 | 作成済み |

### 未確認

次の RPC は、どのファイルにも載っていない。他サービスを呼ぶかどうかを、まだコードで確かめていない。呼ぶものがあれば、図か表を足す。

| サービス | 載っていない RPC |
|---|---|
| IamPlatformAdminService | CreateIdentityProvider、UpdateIdentityProvider、DeleteIdentityProvider、SetIdentityProviderEnabled、RegisterTrustedSystemService、RevokeTrustedSystemService、InitializeServiceCatalog、SeedIAMPermissions、GrantRoleToProjectAgent、GrantOperator、RevokeOperator、RotateServiceAccountSecret ほか |
| IamAdminService | CreateCustomRole、UpdateCustomRole、DeleteCustomRole |
| NotificationPlatformAdminService | CreateDestination、UpdateDestination、DeleteDestination |
| AiOperatorService | Operator 用の AI 資格情報の作成・更新・削除・検証 |
| ProjectPlatformAdminService | ReconcileQuota、FindMissingResources ほか |

単純な Get / List の多くも載っていない（IAM、Application、Release、Job、GitCredential など）。全 RPC の一覧が必要になったら、proto から作る。

`cmd/` のバイナリは、いずれかのファイルに登場する。

## 検証

図は読んだコードに基づく。各ファイル末尾の「根拠」にある関数が変わったら再確認する。
最終確認の日付とコミット（main の短縮ハッシュ）は各ファイルの冒頭に書く。確認は手作業で、自動のチェックは無い。コードを変えた PR では、該当する図と根拠を同じ PR で直す。
