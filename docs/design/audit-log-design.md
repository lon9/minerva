# Audit Log Service 設計

[control-plane-architecture.md](../architecture/control-plane-architecture.md)で定義したAudit Service（監査ログの集約、Phase5）の詳細設計。[ADR-0025](../adr/0025-trusted-system-service-role-binding-registry.md)が既に前提としている「Audit Log Serviceはテナント所有オブジェクトストレージへ監査ログをアーカイブする」という決定と、[ADR-0026](../adr/0026-generalize-internal-service-account-creation.md)が既に用意した内部ServiceAccount作成手段（`audit-log-service`という名前で登録される想定）を土台に、まだ何も実装されていないAudit Log Serviceを実際に構築するための設計をまとめる。

**設計の最優先事項はスケーラビリティ**（2026-09-21の指示）。ストレージ戦略は[ADR-0044](../adr/0044-audit-log-storage-strategy.md)（ClickHouse+アーカイブ）、配送経路は[ADR-0048](../adr/0048-audit-log-ingest-without-broker.md)（ブローカーなし、gRPC ingest。ADR-0047のKafkaを置き換え）で個別に決定済み（いずれもproposed）であり、本ドキュメントはそれらを前提とする。

## 1. スコープ方針

Audit Log Serviceが扱うのは「誰が・いつ・何に対して・何をして・結果はどうだったか」というアカウンタビリティ記録（監査証跡）であり、以下と明確に区別する。

| 概念 | 扱うサービス | 目的 |
|---|---|---|
| **監査証跡（audit trail）** | 本サービス（Audit Log Service） | テナント/Operatorに対する説明責任。「誰がRoleBindingを作ったか」「誰がProjectを削除したか」等、意味のあるビジネスイベント単位で記録。長期保持が求められる |
| アプリケーション運用ログ・トレース・メトリクス | Observability | デバッグ・障害調査目的。`log/slog`のJSON出力+trace_id/span_id相関が範囲。[observability-design.md](./observability-design.md)が既に扱っており、監査証跡とは無関係（同ドキュメントの「Logs」はこちらを指す） |

両ドキュメントが同じ「ログ」という言葉を別の意味で使っているため、混同を避ける目的で本ドキュメントで明記しておく。

**監査対象外**: ForwardAuthの認証判定（成功・失敗とも）は、監査証跡に含めない（[ADR-0050](../adr/0050-audit-log-ingest-authn-authz.md)）。リクエストごとの成功はノイズで、業務イベントに主体として残るため二重になる。失敗（401）は主体もProjectも不明で、テナントに見せる先がなく、未認証の相手が監査ストレージへイベントを注入できる経路にもなる。これらはメトリクス（401率など）と`slog`で扱う。一方、認可の拒否（`CheckPermission`のdeny）は、各サービスのハンドラが`outcome=denied`で記録する（6章）。

### 1.1 監査対象イベント（Phase 1、決定: 2026-09-21）

方針: **変更系と、セキュリティ上の判断を伴う操作を記録し、読み取り系は記録しない**。Google Cloud Audit LogsのAdmin Activity（常時ON）とData Access（既定OFF）の分け方に倣う。`outcome`が`denied`・`error`の試行も、対象操作については記録する（6章）。

**テナントスコープ（`project_id` = 対象Project）**

| リソース | 対象RPC |
|---|---|
| ServiceAccount | `CreateServiceAccount`、`DeleteServiceAccount`、`RotateServiceAccountKey` |
| Group | `CreateGroup`、`DeleteGroup`、`AddGroupMember`、`RemoveGroupMember` |
| CustomRole | `CreateCustomRole`、`UpdateCustomRole`、`DeleteCustomRole` |
| RoleBinding | `CreateRoleBinding`、`DeleteRoleBinding`。`GrantRoleToServiceGroup`（ADR-0098）・`GrantProjectAdminRole`も同じリソースとして記録し、actorで信頼済みシステムサービス経由かを区別する |
| AccessRequest | `CreateAccessRequest`、`WithdrawAccessRequest`、`ApproveAccessRequest`、`RejectAccessRequest` |
| Project | Project Serviceの作成・削除 |
| 保持ポリシー | `UpdateRetentionPolicy`（変更前後の保持期間・`archive_enabled`、アーカイブ無効化の確認フラグの有無。2026-10-03決定。成功・失敗の両方を記録する） |

**プラットフォームスコープ（内部用Projectの固定ID。4.1節の`project_id`の注記）**

| 種類 | 対象 |
|---|---|
| 権限管理 | `GrantOperator`、`RevokeOperator`、`RegisterTrustedSystemService`、`RevokeTrustedSystemService` |
| 内部SA | `CreateInternalServiceAccount`、`RotateServiceAccountSecret` |
| 認証 | ログイン成功・失敗、初回ログイン時のUserのJITプロビジョニング。発行点はIAM Adminの`/iam/login/callback`（iam-service-design.md 7章）で、Hydraのtoken hookは要らない |

ログインは特定のProjectに属さないため、Phase 1ではプラットフォームスコープにのみ記録する。テナントからは見えず、Operatorが3.4節の専用APIで照会する。テナント向けの提供（UserがRoleBindingを持つ各Projectへの複製）は、要件が出た時点で検討する。

**対象外**

- 全ての`Get`/`List`/`WhoAmI`
- `CheckPermission`系、`ListEffectivePermissions`（ホットパスの読み取り）
- カタログ登録系（`RegisterPermission`、`RegisterPredefinedRole`、`InitializeServiceCatalog`、`SeedIAMPermissions`）。デプロイ時に冪等に流す操作で、ユーザー操作ではない
- SAのトークン発行（`client_credentials`）。最も高頻度で、個々の発行に監査価値が乏しい。SAの作成・削除・シークレットローテーションは上の表で記録する。Google Cloudも既定では記録しない

**設計原則**

- 変更系イベントは、テナントが無効化できない（監査の信頼性のため）
- 読み取り系の記録（Data Access相当のopt-in）はPhase 1では設計しない（YAGNI）。ただし`action`は、後から`*.read`系を追加できる名前空間にしておく
- 他サービス（未実装）の対象は、各サービスの実装時に洗い出す

Audit Log Serviceの責務は3つに分解できる:

1. **記録（ingestion）**: 他のcontrol planeサービスから、意味のあるイベントを受け取り永続化する
2. **照会（query）**: テナント/Operatorが自分のProjectの監査証跡を検索・閲覧する
3. **アーカイブ（archival）**: ホット層の保持期間を過ぎたレコードを、テナント所有オブジェクトストレージへ長期保持用にエクスポートする（[ADR-0044](../adr/0044-audit-log-storage-strategy.md)、[ADR-0025](../adr/0025-trusted-system-service-role-binding-registry.md)）

## 2. サービス構成（プロセス分離）

認可判断そのものは常にIAM Authzが行うため、Audit Log Service自身が認可判断のホットパスを持つわけではない。**最初から2つのプロセスに分ける**理由は2つあり、主たる理由は後者である。

1. **スケール単位の違い**: 記録（ingestion）は書き込み量に比例してスケールし、照会APIは読み取り負荷でスケールする。IAMがAdmin/Authzに分離したのと同じ理由
2. **資格情報と権限の分離**（主たる理由）: 4.4節とADR-0044「Tamper Resistance」が要求するDBユーザー分離は、プロセスを分けて初めて意味を持つ。writerはClickHouseの`INSERT`のみを持ちingest専用audienceのトークンを検証する。adminは`SELECT`とテナント認可（`pkg/authz`）とPostgresを持ち、ingestのトークンを受け取らない。プルーニングは`ALTER DROP PARTITION`のみを持つ別プロセス（CronJob）。1プロセスに同居させると、いずれかの経路を奪われた攻撃者がすべての権限に到達する

Phase 1の想定ピークは500件/s以下（7章）であり、スケール単位の違い（理由1）だけでは分離を正当化できない。理由2が独立して成り立つため、量が想定を下回っても分離は維持する。単一プロセスとしていた初版の判断（YAGNI）は、この2つの理由で取り下げた。

- `services/audit`: ビジネスロジック（`services/project`に相当する配置）。両プロセスが共有する
- `cmd/audit-writer`: 内部専用のgRPC ingest（`AuditIngestService.RecordEvents`、6章）を受け、バッチ化してClickHouseへ書き込む。**writerのレプリカ数でスケールする**。ステートレス
- `cmd/audit-admin`: テナント向けConnectハンドラ（`ListAuditEvents`、`GetAuditEvent`、保持ポリシーの取得・更新）。読み取り負荷に応じてスケールする。ステートレス
- アーカイブ・プルーニングは周期ジョブで、Kubernetes CronJobから`cmd/audit-admin`のサブコマンド（`archive`、`prune`）として実行する（初期案）。二重実行は、Postgresのadvisory lockで防ぐ

命名について: サービス名は「Audit Log Service」だが、protoパッケージ・ディレクトリ名は他サービスと同じ省略規則（"Project Service" → `project`）に倣い`audit`とする。一方、IAM上に登録するServiceAccount名は、既存のテスト・プレースホルダで`audit-log-service`が使われているためそれに合わせる（ディレクトリ名とServiceAccount名が一致しないのは意図的な差異）。

## 3. 認可

3つの異なる認可の関心事があり、それぞれ別の仕組みで扱う。

### 3.1 記録（イベント送信）の認可

記録を送れるのは他のcontrol planeサービス自身（Project Service、IAM Admin等）であり、エンドユーザーではない。記録はaudit-writerが公開する内部専用のgRPC `AuditIngestService.RecordEvents`で行う（[ADR-0048](../adr/0048-audit-log-ingest-without-broker.md)、6章）。この経路は外部に公開しないバックエンド専用のため、**IAM Authzの`CheckPermission`は使わない**。これにより、監査の記録がIAMの可用性に依存しない。

認証・認可はingest RPCのサービス間認証で行う（[ADR-0050](../adr/0050-audit-log-ingest-authn-authz.md)、決定: 2026-09-21）。

- **認証**: 各内部サービスは、Hydraが発行したaccess token（既存のClient Credentials JWT）を`WithPerRPCCredentials`で付けて、writerへ**直接**接続する（Traefikは経由しない）。トークンは、ingest専用のaudience `minerva-audit-ingest`で取得する（他サービス向けの`minerva-gateway`用トークンとは別。理由は下記）。writerはgRPCインターセプタで`pkg/tokenverify`を使い、署名・`iss`・`aud`（`minerva-audit-ingest`）・`exp`を**ローカル検証**する。IAMへの問い合わせはなく、記録がIAMの可用性に依存しない。ingest RPCのエンドポイントは外部に公開しない
- **専用audience**: writerは全ての信頼済みサービスのトークンを受け取る集約先になる。`minerva-gateway`を共有すると、writerが侵害された場合に、受け取ったトークンをIAM Adminへ再送して`CreateTrustedRoleBinding`を呼び、任意のProjectのOwnerになれる。専用audienceなら、writerが受け取るトークンは他サービスで無効になる。Hydraのclientの許可audienceは、`RegisterTrustedSystemService`/`RevokeTrustedSystemService`のときにIAM Adminが更新する（テナントのSAには付けない）。ADR-0034の単一audienceの、ingestのみの例外（[ADR-0050](../adr/0050-audit-log-ingest-authn-authz.md) Decision 5）
- **認可**: トークンに`trusted_system_service` claim（[ADR-0049](../adr/0049-platform-status-via-access-token-claims.md)。Operatorが登録した信頼済みシステムサービスにだけ、Hydraのtoken hookが発行時に付与する）が載っていることを必須とする。これで、同じHydraでトークンを取得できるテナントのServiceAccountを排除する
- **帰属**: writerは、claimの`service_name`から`source_service`を決め、ペイロードの`source_service`と一致することを検証する。不一致のイベントは拒否し、メトリクスに記録する。`service_name`は、必ず`trusted_system_service`とセットで解釈する（テナントが同名のSAを作れるため）
- **`action`プレフィックスの照合は、Phase 1では行わない**。防げるのはサービス間のなりすましだけで、侵害されたサービスが自身の名前で偽イベントを書くことは防げない。信頼済みシステムサービスは、すでに`CreateTrustedRoleBinding`で任意のProjectにOwnerを付与できる（ADR-0025）ため、新しい権限ではない。必要になれば、後から追加できる
- 認証情報の発行・ローテーションは、既存のServiceAccountの運用（`RotateServiceAccountSecret`）をそのまま使い、監査ログ用に新しい鍵は持たない
- **剥奪の反映**: 信頼済みSAをレジストリから外しても、発行済みのトークンはTTL（10分）の間有効。記録経路としては許容する

**残存リスク（偽イベントの注入）**: ingestのトークンは、既存の全サービス間通信と同じく**平文gRPC**を流れる（`insecure.NewCredentials()`、ADR-0050 Negative）。経路上でトークンを取得できる相手は、任意の`project_id`・`actor_id`・`action`の監査イベントを注入できる。他のRPCなら「不正な操作が1回通る」で済むが、監査ログでは**偽の証跡が「正」として残り、事後に本物と区別できない**ため影響が重い。4.4節とADR-0044「Tamper Resistance」が扱うのは保存**後**の改ざんであり、この保存**前**の偽造は別の脅威である（ADR-0044の脅威モデルの表に明記した）。プラットフォーム全体のTLS化（メッシュ決定）で解消するまでの残存リスクとして受け入れる。緩和は次の2点にとどまる。

- ingestのエンドポイントを外部に公開せず、Kubernetes NetworkPolicyで送信元を制限する（`deploy/helm/audit-network-policies`。ingestポートは`ingestSenders`のPodラベルからのみ、metricsポートはPrometheusからのみ。空の送信元リスト・空のセレクタは描画を拒否する。送信元を追加するときはレジストリ登録と同時にこのリストも更新する。CNIがNetworkPolicyを強制しないクラスタでは効かない。**送信元Podの内部や同一ノードにいる相手は防げないため、根本的な解消はTLS化を待つ**）
- イベントに`source_service`が残るため、事後に「どのサービスの名前で書かれたか」までは絞り込める（サービス自身の侵害は区別できない）

ADR-0025の`IsTrustedSystemService`をリクエストごとに問い合わせる方式は使わない。あのガードが解く「対象project_idにまだ誰もRoleBindingを持たない」という鶏と卵問題は、記録経路がIAMのRoleBindingを使わないため生じない。送信元が信頼済みサービスであることの確認は、上記のclaimで行う。`audit.write`権限キーと、内部用Project（ADR-0025）へのRoleBinding付与運用は廃止する。

### 3.2 照会（ListAuditEvents / GetAuditEvent）の認可

他サービスと同じ標準パターン。呼び出し元に対し、`pkg/authz`経由で対象`project_id`への`audit.events.read`を`CheckPermission`する。`audit.events.read`はIAMの権限カタログにreaderティアとして登録し（ADR-0029、`DescribeCatalog`のpull登録）、基本ロールに自動的に含まれる。resource名を`event`とするのは、permission_keyを`<service>.<resource>.<action>`の3セグメント固定にするため（[iam-service-design.md 9.1節](./iam-service-design.md)）。

### 3.3 アーカイブ書き込みの自己認可（ADR-0025、ADR-0051）

アーカイブ対象のProjectを検知した時点で、Audit Log Service自身が`GrantRoleToServiceGroup(project_id, role_name)`を呼んで、自分のサービスグループにストレージサービスの**書き込み専用の事前定義ロール**を付与する（付与できるロールは`DescribeCatalog`の`grantable_roles`で宣言する。ADR-0098）。書き込みの認可は、ストレージサービスが書き込みリクエストごとに、Audit Log Service自身のprincipalに対して行う。Audit Log Service側で書き込み前に`CheckPermission`を呼ぶことはしない。

**専用の権限キー・ロールは設けない**（[ADR-0051](../adr/0051-audit-archive-uses-storage-write-role-not-dedicated-permission.md)）。当初は`audit.archive.write`と`audit.archiver`ロールを定義する設計だったが、テナントが使わない権限がテナントにも手動で付与できてしまうため（`CreateRoleBinding`は任意のロール、`CreateCustomRole`は任意の権限キーを受け付ける）、廃止した。ストレージサービスの書き込み専用ロールは、テナントも通常のロールとして使える。テナントがバインドしても、自分のバケットへ書き込めるだけで、権限の逸脱にはならない。

- ロールの権限は書き込みのみとし、削除・上書きは含めない（ADR-0044 方針2）
- `audit.events.read`は含めない。アーカイブジョブはClickHouseから内部で直接読み出すため、IAMの認可を経由しない
- ストレージサービスが未構築のため、ロールの名前と権限キーは、ストレージサービスの設計時に決める

### 3.4 Operator向けの照会（プラットフォームスコープ）の認可（決定: 2026-09-21）

- **テナントのデータの横断参照は提供しない**。[ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md) Decision 2により、OperatorがTenant Projectに関与するには、アクセス申請を出し、Projectの既存Ownerが承認して通常のRoleBindingを得る。運用者が特定テナントの監査ログを見るには、この経路で`audit.events.read`を含むRoleBindingを得る（テナントの同意が入る）。特別な認可経路は作らない
- **プラットフォームスコープのイベント**（1.1節のログイン、Operator権限管理、内部SA。内部用Projectの固定ID）は、Operatorと信頼済みシステムサービス向けの別サービス`AuditPlatformAdminService`（`ListPlatformAuditEvents`、`GetPlatformAuditEvent`）で照会する。[ADR-0023](../adr/0023-operator-only-rpcs-on-platform-admin-service.md)の`IamPlatformAdminService`と同じパターン
  - **`project_id`を引数に取らない**。対象は内部用Projectに固定されるため、テナントのデータを引ける経路がない
  - ガードは、[ADR-0049](../adr/0049-platform-status-via-access-token-claims.md)の`is_operator` claim。トークンをローカル検証するだけで、IAMへの問い合わせはない。claimがなければ`PermissionDenied`
  - ルートは外部非公開の内部ルートで、AuthNのみのForwardAuthを通す（ADR-0023と同じ）
  - プロセスは、既存の`cmd/audit-admin`に同居させる（新しいプロセスは増えない）。保持期間は内部用Projectの`365d`固定（4.3節）
- **Operatorの操作の帰属**: Operatorが（承認されたRoleBindingで）テナントのリソースを操作した場合は、通常のテナント向けRPCとして、そのテナントの`project_id`に記録される。送信元サービスは、呼び出し元のトークンに`is_operator` claimがあれば、`actor_type='operator'`で記録する（反映は最大約10分遅れる。ADR-0049 Decision 6）。テナントは`ListAuditEvents`を`actor_type`で絞り込み、自分のProjectで運用者が何をしたかを確認できる（Google CloudのAccess Transparency相当）。アクセス申請の作成・承認・RoleBinding作成は、1.1節で記録済み
- Operator ConsoleのUIは、7章の「Web Console/CLI連携」で決める

#### 追記（2026-09-22）

`services/audit/query_server.go`の`requirePermission`は、上記の設計とは別に、`project_id`が内部用Projectの固定IDと一致する呼び出しを`CheckPermission`すら呼ばず無条件で`PermissionDenied`にしていた。これは意図的な実装だったが、[ADR-0025の2026-09-22追記](../adr/0025-trusted-system-service-role-binding-registry.md)でブートストラップ運用者が内部用Projectのadminになり（`services/iam/admin/internal_project_admin.go`）、Project Serviceの`ListProjects`も内部用Projectを通常のProjectとして扱うよう戻されたのに合わせ、この無条件拒否も撤廃した。内部用Projectは`ListAuditEvents`/`GetAuditEvent`/`GetRetentionPolicy`/`UpdateRetentionPolicy`のテナントAPIでも、他のProjectと同じく`CheckPermission`（`audit.events.read`/`audit.retentionpolicies.update`）で認可される。`AuditPlatformAdminService`は変更なく残り、`is_operator` claimのみで認可される別経路として引き続き提供する。`UpdateRetentionPolicy`で内部用Projectの保持期間を変更できるようになったが、`cmd/audit-writer`のingestは内部用Projectのイベントを`365d`に無条件で固定する（4.3節）ため、保存された値は実際のingestには反映されない。

## 4. データモデル

ADR-0044の2層構成（ホット層=ClickHouse、アーカイブ層=テナント所有オブジェクトストレージ）に基づく。イベント本体（大量・追記のみ）はClickHouseに、小さくトランザクションが要るメタデータは**自前のPostgresデータベース**（`db/audit`。IAM/Projectとは別DB、`project_id`は文字列参照のみで外部キー結合しない）に置く。

### 4.1 ClickHouse: `audit_events`

```sql
CREATE TABLE audit_events (
  id              FixedString(26),                          -- ULID。送信元がイベント生成時に採番し。時系列ソート可能でkeysetページネーションの副キー、重複排除のキーでもある
  project_id      String,                                   -- スコープ。プラットフォームレベルのイベントは内部用Projectの固定IDを使う
  occurred_at     DateTime64(3, 'UTC'),                     -- 送信元サービスが主張する操作の発生時刻。writerが許容窓を検証する(下記)
  recorded_at     DateTime64(3, 'UTC') DEFAULT now64(3),    -- writerが受理した時刻。アーカイブのwatermarkとクロックスキュー把握に使う
  actor_type      LowCardinality(String),                   -- 'user' | 'service_account' | 'operator'
  actor_id        String,                                   -- IAM側のID。外部キーではなく文字列参照
  action          LowCardinality(String),                   -- ドット区切り、permission_keyと同じ命名規則 (例: 'iam.rolebindings.create')
  resource_type   LowCardinality(String),
  resource_id     String,
  outcome         LowCardinality(String),                   -- 'success' | 'denied' | 'error'
  retention_class LowCardinality(String),                   -- 書き込み時点のProjectのポリシーから決まる保持クラス（例: '30d' | '90d' | '365d'）。パーティションキーの一部。ポリシーを後から変えても既存行には効かせない
  source_service  LowCardinality(String),                   -- 送信元 (例: 'iam-admin', 'project-admin')。認証されたピアから決める（3.1節）
  trace_id        String,                                   -- OTelのトレースIDとの相関用(任意。無ければ空文字)
  request_id      String,
  metadata        String                                    -- action固有の追加情報。JSON文字列
)
ENGINE = ReplicatedReplacingMergeTree('/clickhouse/tables/{shard}/audit_events', '{replica}')
PARTITION BY (retention_class, toYYYYMM(occurred_at))
ORDER BY (project_id, occurred_at, id);
```

- **ソートキー** `(project_id, occurred_at, id)` がテナントクエリの主経路。`ReplacingMergeTree`の重複排除キーもこのソートキーなので、再配信された同一イベント（`occurred_at`・`id`が同じ）はマージ時に1行になる
- **パーティション**は`(retention_class, toYYYYMM(occurred_at))`。期限切れは`DROP PARTITION`で処理する（4.3節）
- **`occurred_at`の許容窓**（決定: 2026-09-21）: `occurred_at`は送信元が主張する値であり、パーティションキー（＝保持期限の起点）でもある。検証しないと、バグや侵害された送信元が過去日時のイベントを**すでに期限切れのパーティション**へ着地させられ、次のプルーニングで即座に消える（あるいはdrop済みのパーティションを復活させる）。これを防ぐため、writerは次を検証し、外れたイベントは`REJECTED_VALIDATION`で拒否する（6章）。
  - 過去方向: `recorded_at - occurred_at <= 7日`
  - 未来方向: `occurred_at - recorded_at <= 5分`（クロックスキュー）
  
  過去側の窓は、**最短の`retention_class`（30日）+ 月末までの猶予より十分短い**必要がある。7日なら、受理されたイベントが着地するパーティションが期限切れであることはない。同時に、writer・ClickHouseの停止中に送信元のキューへ滞留したイベント（6章の欠落経路(c)の手前）を取りこぼさないだけの余裕がある（キューはメモリ上のバウンデッドキューで、滞留しうる時間は長くても数時間）
- **パーティションキーに`recorded_at`を使わない理由**: 保持期限の起点としては`recorded_at`（writerの受理時刻）の方が素直だが、`recorded_at`は再送のたびに変わるため、月境界をまたいだ再送が別パーティションに入り、冪等性の層(b)（`ReplacingMergeTree`のマージ）が効かなくなる。`occurred_at`は送信元が採番時に固定するので再送しても不変であり、上記の許容窓で保持期限の起点としての妥当性を担保できる
- `action`や`actor_id`での絞り込みは、まず`project_id`と期間で範囲を絞る。それで不足する場合のみ、スキップインデックスをベンチマークで判断して追加する（YAGNI）
- スキーマ変更（マイグレーション）の方式は7章（決定済み。`db/auditch`の自前アプライヤ、状態とロックはPostgres、成功後に記録するのでdirty状態を持たない、`audit-admin migrate`のJob、1ファイル1文で冪等）

**読み取りクエリの形**（テナント向け`ListAuditEvents`。重複は`LIMIT 1 BY id`で除く。ADR-0044の冪等性(c)）:

```sql
SELECT ... FROM audit_events
WHERE project_id = {project_id}
  AND occurred_at BETWEEN {from} AND {to}
  AND (occurred_at, id) < ({cursor_occurred_at}, {cursor_id})   -- keyset。page_tokenの中身
  -- 任意: AND actor_id = ... / action = ... / resource_type = ... / outcome = ...
ORDER BY occurred_at DESC, id DESC
LIMIT 1 BY id
LIMIT {page_size}
```

クエリ形とコストは、実装時にベンチマークで確認する（`LIMIT 1 BY`の位置と`FINAL`との比較）。

### 4.2 Postgres: メタデータ

```sql
audit_retention_policies (
  project_id          TEXT PRIMARY KEY,
  retention_class     TEXT NOT NULL DEFAULT '90d',   -- 新規イベントに適用する保持クラス。既存行には効かない
  archive_enabled     BOOLEAN NOT NULL DEFAULT false,
  archive_bucket      TEXT,                          -- アーカイブ先の同一ProjectのBucket名。archive_enabled=trueには必須（4.5節）
  updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
)

audit_archive_runs (
  id            TEXT PRIMARY KEY,
  project_id    TEXT NOT NULL,
  watermark     TIMESTAMPTZ NOT NULL,   -- このrunがexportしたrecorded_atの上限（現在時刻 − 安全マージン以下）
  status        TEXT NOT NULL,          -- 'running' | 'succeeded' | 'failed'
  started_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  completed_at  TIMESTAMPTZ,
  error         TEXT
)
```

`hot_retention_days`（任意の整数）は、パーティションdropと両立しないため廃止し、有限個の`retention_class`に置き換えた。writerは`audit_retention_policies`を（短いTTLでキャッシュして）読み、`retention_class`をイベントに付与してからClickHouseへ書く。

**ポリシーストア（Postgres）が読めない場合は、既定の`90d`で受理する**（決定: 2026-09-21）。ADR-0048・ADR-0050は「記録がIAMの可用性に依存しない」ことを要件としたが、`retention_class`の解決のためにwriterのホットパスにPostgresへの依存が入る。ここで記録自体を拒否すると、IAM依存を外した意味がなくなる。`retention_class`は分類値であり、読めないときは安全側（既定値で受理）に倒す。フォールバックが発生した件数はメトリクスに記録し、継続したらアラートにする。

### 4.3 期限切れ削除（プルーニング）

ADR-0044 Decision 6に従う。プルーニングジョブは、期限を過ぎたパーティション（`retention_class`ごとの保持期間 + 月末）について、そのパーティションにデータを持つ**すべてのアーカイブ有効Project**の最新の成功runの`watermark`が、パーティション内の`recorded_at`の最大値を超えていることを確認してから`DROP PARTITION`する。1つのProjectのアーカイブが滞ると、そのパーティションのdropは保留される（ストレージが増えるだけでデータは失われない）。滞留はアラートにする。

前提として、**受理されたイベントが期限切れのパーティションへ着地することはない**。writerが`occurred_at`の許容窓（過去7日、4.1節）を検証しており、最短の`retention_class`（30日）+月末の猶予より十分短いためである。この検証がないと、過去日時を主張するイベントがdrop対象のパーティションに入り、プルーニングで即座に消える（4.1節）。

**アーカイブ未設定Projectの扱い**（決定: 2026-09-21）: `archive_enabled=false`のProjectは、上記のwatermarkの条件から**除外**する。`retention_class`の期間を過ぎたパーティションは、そのProjectのデータが未エクスポートでも`DROP PARTITION`する。無期限保持は、パーティションを複数Projectが共有するため1Projectでも残ればパーティション全体が落とせず、ストレージが単調に増えるため採らない。長く残したいテナントは、`retention_class`を長いものにするか、アーカイブを有効にする。

- アーカイブを有効から無効へ切り替えると、未エクスポート分が期限切れで消えるようになる。`UpdateRetentionPolicy`は、この切替のときだけ`destructive: true`+確認フィールドの対象にする（5章）
- プラットフォームスコープのイベント（1.1節）を持つ内部用Projectはテナントのバケットを持たずアーカイブできないため、`retention_class`を最長（`365d`）に固定し、変更できないようにする
- テナント向けドキュメントに「アーカイブ未設定の場合、`retention_class`の期間を過ぎたイベントは削除される」と明記する（6章の欠落経路の注記と同じ扱い）

### 4.4 追記専用の担保とユーザー分離

監査証跡の完全性のため、`audit_events`は追記専用とし、アプリケーション層にUPDATE/DELETE用のAPIを設けない（削除はプルーニングジョブのみ）。これをDB側でも担保する（[ADR-0044](../adr/0044-audit-log-storage-strategy.md)「Tamper Resistance」）。

- ランタイム用ユーザー（writer・admin）: `audit_events`への`INSERT`/`SELECT`のみ。`ALTER UPDATE`/`ALTER DELETE`（`DROP PARTITION`もこの権限）なし
- プルーニング用ユーザー: `ALTER DELETE`と、パーティション一覧用の`SELECT ON system.parts`のみ（別コネクション。`audit_events`自体の`SELECT`は持たない。2026-10-08）。ClickHouseに`DROP PARTITION`だけの権限はなく（検証済み、2026-09-21、ADR-0044 方針1）、この権限は`ALTER TABLE ... DELETE WHERE ...`による行単位の削除も許す。この差は受け入れる。`UPDATE`・`INSERT`・`SELECT`・`TRUNCATE`・テーブルのdrop・lightweight `DELETE FROM`は拒否される。資格情報はプルーニングのCronJobだけが持ち、writer・adminには渡さない
- **マイグレーションはランタイムとは別のユーザーで実行する**（DDL権限をランタイムに持たせない）。環境変数は`AUDIT_CLICKHOUSE_DSN`（ランタイム）、`AUDIT_CLICKHOUSE_PRUNE_DSN`（プルーニング）、`AUDIT_CLICKHOUSE_MIGRATE_DSN`（マイグレーション）に分ける。Postgresメタデータは`AUDIT_ADMIN_DATABASE_URL`（初案）
- 防げるのはクエリ経路（不正なクエリ、バグ）経由の改ざんまで。DBに直接触れる運用者は防げない。プルーニング用の資格情報は行単位の削除もできる（上記）。この限界はテナント向けドキュメントにも明記する（ADR-0044）

### 4.5 アーカイブ層

> **実装メモ（2026-10-08）**: マニフェスト・鎖・公開鍵の配布・テナントの検証手順は実装済み。検証手順は`web/packages/docs-content/content/audit-archive-verification.md`、CLIは`minerva audit archive-keys` / `verify-archive`。Object Lockの確認・警告は、ADR-0065（Object Lockを導入しない）と食い違うため未実装（[実装todo](../todo/audit-log-implementation-todo.md)の既知のギャップ）。

アーカイブ層は、テナントバケットへの書き込み専用権限（削除・上書き不可）で書き、各バッチに「対象オブジェクトのSHA-256・件数・`watermark`・直前のマニフェストのハッシュ・署名」を含むマニフェストを添える。テナントはこのチェーンで、エクスポート済みの分の欠落・差し替えを自分で検証できる。バケットの上書き防止は[ADR-0065](../adr/0065-bucket-creation-owned-by-environment-reconciler-versioning-for-overwrite-protection.md)に従いバージョニングで担い（Object Lockは導入しない。2026-10-08決定）、アーカイブ有効化時にバージョニングの状態を確認して無効なら警告する。

エクスポートは、Goサービス（`audit-admin archive`）がClickHouseからProject単位・`recorded_at`範囲で読み出し、テナントバケットへ書く。ClickHouseの`s3()`テーブル関数は使わない（テナントの認証情報をClickHouseに渡さないため）。watermarkは`recorded_at`で取り、安全マージン（暫定10分）を引く。複数のwriterレプリカが並行して書くため、`recorded_at`が早いバッチが遅れてコミットされうるからである。

**アーカイブ先の指定（決定: 2026-10-03、lon9）**:

- `audit_retention_policies.archive_bucket`に、同じProjectの`Bucket`名を持つ。`archive_enabled=true`にするには必須。Audit Log Serviceはバケットを作らない（テナントが先に作る）
- `UpdateRetentionPolicy`で有効化するとき、Storage Serviceに問い合わせて、そのバケットが同じProjectに存在することを確認する。Storageが未有効、またはバケットが存在しなければ`FAILED_PRECONDITION`（Storage未有効の場合は有効化すべきサービス名を返す、ADR-0076 Decision 3）
- 書き込み先のパスは`audit/<yyyy>/<mm>/…`の固定の接頭辞とする
- バケットの変更は、アーカイブが無効の間だけ許可する。変更後の最初のマニフェストは新しい鎖から始め、前のバケットの最終マニフェストのハッシュを記録する

## 5. proto定義（`paas.audit.v1`）

protoパッケージは`paas.audit.v1`で統一し、**サービスごとにファイルを分ける**（IAMの`iam_admin.proto`/`iam_platform_admin.proto`/`iam_authz.proto`と同じ先例に倣う。決定: 2026-09-21）。

| ファイル | 内容 | 公開範囲 |
|---|---|---|
| `proto/paas/audit/v1/audit.proto` | `AuditService`（テナント向け照会・保持ポリシー）、共有の`AuditEvent`メッセージ | Traefik経由で公開 |
| `proto/paas/audit/v1/audit_ingest.proto` | `AuditIngestService`（内部専用のingest） | 外部非公開 |
| `proto/paas/audit/v1/audit_platform.proto` | `AuditPlatformAdminService`（Operator・信頼済みシステムサービス向け） | 外部非公開の内部ルート |

`AuditEvent`メッセージは`audit.proto`に置き、ingestと照会の両方で共有する。`buf.gen.yaml`は全protoからTypeScriptスタブと公開APIリファレンス（`protoc-gen-doc`）を生成するため、**内部専用の`AuditIngestService`もリファレンスに載る**。これは既存の`IamPlatformAdminService`と同じ扱いであり、Phase 1では現状の挙動に合わせる（除外が必要になればADR-0037の範囲で別途扱う）。

```proto
service AuditService {
  // 記録(ingestion)は内部専用の別サービス`AuditIngestService`で行う(下記・6章)。このサービスにRecordEvents RPCは持たない

  // テナント向け照会API(3.2節)
  rpc ListAuditEvents(ListAuditEventsRequest) returns (ListAuditEventsResponse);
  rpc GetAuditEvent(GetAuditEventRequest) returns (AuditEvent);

  // Project単位の保持・アーカイブ設定(4.2節のaudit_retention_policies)
  rpc GetRetentionPolicy(GetRetentionPolicyRequest) returns (RetentionPolicy);
  rpc UpdateRetentionPolicy(UpdateRetentionPolicyRequest) returns (RetentionPolicy);

  // アーカイブ署名マニフェストの検証用公開鍵(Phase 7)。詳細はaudit.protoを参照
  rpc GetArchiveSigningKeys(GetArchiveSigningKeysRequest) returns (GetArchiveSigningKeysResponse);
}
```

`AuditPlatformAdminService`はOperatorと信頼済みシステムサービス向け（3.4節）。`cmd/audit-admin`が公開するが、外部非公開の内部ルートのみで、`is_operator` claimまたは信頼済みシステムサービスclaim（プラットフォーム自動化用）を必須とする:

```proto
service AuditPlatformAdminService {
  // プラットフォームスコープ(内部用Projectの固定ID)のイベントを照会する。project_idは取らない
  rpc ListPlatformAuditEvents(ListPlatformAuditEventsRequest) returns (ListPlatformAuditEventsResponse);
  rpc GetPlatformAuditEvent(GetPlatformAuditEventRequest) returns (AuditEvent);
  // アーカイブ先バケットの一覧(Phase 7)。詳細はaudit_platform.protoを参照
  rpc ListArchiveBuckets(ListArchiveBucketsRequest) returns (ListArchiveBucketsResponse);
}
```

`AuditIngestService`は内部専用（`cmd/audit-writer`が公開し、外部には公開しない。[ADR-0048](../adr/0048-audit-log-ingest-without-broker.md)）:

```proto
service AuditIngestService {
  // 送信元サービス(pkg/auditlog)がバッチで記録する。ClickHouseへのコミット後にのみ成功を返す(group commit)
  rpc RecordEvents(RecordEventsRequest) returns (RecordEventsResponse);
}
// RecordEventsResponseは、イベントごとの結果(ACCEPTED / REJECTED_VALIDATION)を返す。
// REJECTEDは再送しても成功しないため、送信元は再送しない
```

設計方針（iam-service-design.md 8章と共通）:

- ページネーションは`page_size`/`page_token`。`page_token`は`(occurred_at, id)`のkeysetカーソルを不透明にエンコードしたもの
- `ListAuditEvents`は`project_id`必須。Project Serviceの`ListProjects`と異なり、監査証跡は常にスコープを絞った照会を前提とし、全件返却はしない。絞り込み条件は期間・`actor_id`・`actor_type`・`action`・`resource_type`/`resource_id`・`outcome`
- 照会結果は、ClickHouseのレプリカ間の可視性の遅れにより、書き込み直後の数秒は反映されないことがある。この遅延は仕様として許容し、APIドキュメントに明記する
- 各RPCには他サービスと同様にMCP tool annotation（ADR-0035）を付与するか検討する。`UpdateRetentionPolicy`は保持クラスの変更（新規データにのみ効く）であり、既存データの削除は伴わないため、通常は`destructive`にしない。ただし、`archive_enabled`をtrueからfalseへ切り替える場合は、未エクスポート分が期限切れで消えるようになるため、`destructive: true`+確認フィールドの対象にする（4.3節）
- 権限キー: `audit.events.read`（reader）、`audit.retentionpolicies.read`と`audit.retentionpolicies.update`（writer）。アーカイブ書き込み用の権限キーは持たない（3.3節）。記録経路はサービス間認証で行うため`audit.events.write`は持たない（3.1節）

## 6. 記録の配送方式（配送保証についての設計判断）

[ADR-0048](../adr/0048-audit-log-ingest-without-broker.md)により、記録経路にブローカーもoutboxも置かない（[ADR-0047](../adr/0047-audit-log-ingest-via-kafka.md)のKafkaは取り下げ）。送信元のプロセス内キューから、audit-writerのgRPC ingestへ直接送る。想定流量は**平均約25件/s、Phase 1のピークは500件/s以下**で、1万件/sは**Phase 2のベンチマーク目標**である（7章。起草時の「暫定の設計目標1万イベント/s」という仮置きは、7章の見積もり確定に伴い差し替えた）。

```
送信元サービス → pkg/auditlog（プロセス内のバウンデッドキュー、バッチ化）
→ gRPC AuditIngestService.RecordEvents（unaryのバッチ）
→ audit-writer（検証: 認証されたピアとsource_serviceの一致、必須フィールド、
    occurred_atの許容窓(4.1節)。action プレフィックスの照合はPhase 1では行わない(3.1節)。
    複数リクエストのイベントをまとめて1バッチにする）
→ ClickHouseへバッチINSERT
    （insert_deduplication_token = バッチ内のイベントIDから決定的に導出、insert_quorum）
→ コミット成功後に、そのバッチに含まれる各リクエストへ成功を返す（group commit）
```

ビジネスロジックのクリティカルパスをブロックしないよう、各サービスはingest RPCを直接叩かず、共有クライアントライブラリ`pkg/auditlog`経由で送る。

- `pkg/auditlog`はイベントをプロセス内のバウンデッドキューに積み、バックグラウンドでバッチ化してingest RPCへ送り、応答を待つ（OTel SDKのbatch span processorと同種の設計）。応答を受けるまでバッチを保持し、UNAVAILABLE等は指数バックオフで再送する。gRPC固有の型は`pkg/auditlog`の内側に閉じる
- writerに到達できない間は、イベントをキューに溜める。キューが上限に達した場合は**`outcome='success'`のイベントを先に捨て、`denied`・`error`を優先して保持する**（決定: 2026-09-21）。キューが溢れる局面は、攻撃や障害で`denied`・`error`が大量発生しているときであり、一律に新規イベントを捨てると最も監査価値の高いイベントから失われる。キューが`denied`・`error`だけで埋まった場合は、そこで初めて新規イベントをドロップする。ドロップ件数は`outcome`別に`pkg/observability`のメトリクスとして記録する。「記録の欠落を許容してでも業務の可用性を優先する」という明示的トレードオフであり、[ADR-0048](../adr/0048-audit-log-ingest-without-broker.md)で許容すると決定済み。「1件も欠落しない」が必須要件になった場合に見直す
- **スケールの単位**: writerレプリカ数（ステートレス）。送信元のクライアント側負荷分散で、リクエストがレプリカに散る。イベントIDはULIDで`project_id`に依存しないため、巨大テナントによる偏りがない。将来ブローカーを追加した場合もパーティションキーに`project_id`は使わない（ADR-0044の制約6）
- **バッチとバックプレッシャー**: ClickHouseは小さな挿入を多数行うより、大きなバッチを少数回行うほうが効率的なため、writerはバッチ化する（1回あたりの行数・間隔は未計測、ベンチマークで決める）。writerは複数リクエストのイベントをまとめて1バッチにし、ClickHouseへのコミット後に各リクエストへ応答する（group commit）。ClickHouseが遅延した場合、応答が遅れて送信元のキューが滞留する。writerが過負荷ならRESOURCE_EXHAUSTED/UNAVAILABLEを返し、送信元のキュー滞留とドロップ件数をアラートにする
- **配送保証**: at-least-once（送信元がwriterの応答を受けるまで再送）と、ADR-0044の3層の冪等性（挿入ブロックの重複排除、`ReplacingMergeTree`、読み取り時の`LIMIT 1 BY id`）で、「writerが応答した分は欠落せず、重複は読み取りで無害」にする。exactly-onceは目指さない
- **バッチ境界と再試行**: writerは、失敗したバッチを**同じ境界・同じdedup tokenで**再試行する（メモリ上に保持）。dedup tokenはバッチ内のイベントIDから決定的に導出する（ADR-0048）。writerの再起動や障害で送信元が再送した場合は、別のwriterが別の境界でバッチを組みうるため、dedup tokenが一致せず挿入ブロックの重複排除は効かない。その場合は、`ReplacingMergeTree`のマージと読み取り時の`LIMIT 1 BY id`が吸収する。重複率は7章の実測項目
- **writerの挙動**: ClickHouseの一時障害時は、同じバッチを再試行し、上限を超えたらUNAVAILABLEを返して送信元の再送に任せる。検証失敗はイベント単位の拒否として応答に含め、メトリクスとログ（イベントID）に記録する（黙って捨てない）。dead-letter topicは持たない
- **送信元単位のレート制限**（決定: 2026-09-21）: writerは`source_service`ごとに受理レートの上限を持ち、超過分は`RESOURCE_EXHAUSTED`で返す。1つのサービスの暴走（ループ、設定ミス）がingest容量を食い切り、他サービスの監査記録を巻き添えでドロップさせることを防ぐ。上限値はベンチマーク後に決め、Helm valuesで設定できるようにする。`source_service`別の受理数・拒否数はメトリクスに出す（8章）
- **リプレイ**: できない。writer・ClickHouseの停止中の緩衝は送信元のキューのみで、容量は小さく、超えるとドロップする。正本はClickHouseとアーカイブ
- **失敗の記録**: `outcome`が`denied`・`error`のイベントも、業務トランザクションの成否とは独立に記録する（プロセス内キューに積むだけなので、業務がロールバックされた場合も記録できる）
- **許容する欠落経路**: (a) 送信元プロセスのクラッシュ時にキュー内にあった未送信イベント、(b) キュー溢れによるドロップ、(c) writer・ClickHouseの停止が送信元のキュー容量を超えた場合のドロップ。「操作は実行されたが記録がない」ことがありうるため、テナント向けドキュメントでは、監査証跡の網羅性を保証しない旨を明記する。許容できなくなった場合の強化策は、送信元のtransactional outboxまたはブローカーの追加（ADR-0048の見直しの条件）で、要件が決まるまで設計しない（YAGNI）
- 補足として、IAMなど既存サービスのgRPC/Connectハンドラに共通インターセプタで機械的に記録する案もあるが、インターセプタでは「意味のあるビジネスイベント」（例: RoleBinding作成の対象・付与ロール）の文脈が取れないため、Phase1は各サービスのビジネスロジックからの明示的な呼び出しを基本とし、インターセプタによる粗い記録は必要になった時点で追加する

## 7. 未確定事項

- **記録の配送保証レベル**: 決定済み（2026-09-21、[ADR-0048](../adr/0048-audit-log-ingest-without-broker.md)）。6章の「許容する欠落経路」(a)(b)(c)を許容し、outboxもブローカーも置かない。「1件も欠落しない」が必須要件になった場合は、送信元のtransactional outboxまたはブローカーの追加を再検討する
- **想定イベント量とスケール目標**: 決定済み（2026-09-21）。1.1節の対象範囲での見積もりは、10万Project・1Projectあたり1日20操作・10万User・1日2ログインの仮定で、平均約25件/s、ピーク数百件/s（変更系のピークは平均の10倍、ログインの朝のピークは20倍と仮定。ログイン失敗はレート制限で上限を持たせる）。**Phase 1の想定ピークは500件/s以下**。**Phase 2のベンチマーク目標は1万件/s維持**（現在の範囲に対する約20倍の余裕。今後追加されるサービスの監査対象は未設計で、見積もりに含まれない）。実測した容量の30%を持続的に超えたらアラートを出してスケールアウトを始める。ADR-0044 Scale Pathの閾値の具体値は、ベンチマーク結果で決める。ブローカー再検討のトリガは、10万件/s級が必要になった場合と、「1件も欠落しない」要件が出た場合（ADR-0048）
- **冪等性3層の実測**: ADR-0044「実装着手前の検証項目」（`insert_deduplication_token`、`ReplacingMergeTree`、`insert_quorum`、`GRANT`の粒度）を一次情報で確認したうえで、リバランス・再試行・マージ遅延の下での重複率と、`LIMIT 1 BY id`の読み取りコストを測る。目標は「重複が読み取りでユーザーに見えない」こと
- **ClickHouseのシャーディングキー**: 最初のシャード追加時に決める。既定案は`cityHash64(project_id)`（ADR-0044 Scale Path）。巨大テナントの偏りが実測で問題になればsaltを検討する
- **ClickHouseのスキーママイグレーション方式**: 決定済み（2026-09-21。同日、golang-migrateの`database.Driver`を自作する案から下記の方式に変更した。経緯は「検討した代替案と結論」）。`db/auditch`に**自前の小さなアプライヤ**を置く。マイグレーションのソースは`//go:embed`のSQLファイル、バージョン状態とロックはPostgres（`db/audit`）に置き、SQLの実行だけを`clickhouse-go/v2`でClickHouseに対して行う。golang-migrateの公式ClickHouseドライバ（`database/clickhouse`）も、gooseも使わない。理由（golang-migrate v4.19.1、goose v3.28.0のソースで確認）: どちらのClickHouse対応も、ロックがない（golang-migrateはプロセス内のatomic boolのみ、gooseのロッカーはPostgres・MySQL用のみ）、クラスタモードが非公式または存在しない、バージョン表が非複製（`TinyLog`または`MergeTree`）で接続した1ノードに固定される。Postgres側の`db/audit`は、IAMと揃えてgolang-migrateのままにする。運用ルールは次のとおり
  1. `audit-admin migrate`サブコマンドを、マイグレーション用ユーザー（4.4節）で**別Job**として実行する（Helmのpre-install/upgradeフック、docker-composeではone-shotサービス）。サービスの起動時には流さない（ランタイムユーザーにDDL権限がないため）。Jobは、先にPostgresのマイグレーション（`db/audit`）を流し、続けてClickHouseのマイグレーションを流す
  2. **状態はPostgresに置く**。`db/audit`のマイグレーションで、適用済みバージョンのテーブル（`audit_clickhouse_schema_migrations`。1バージョン1行、`version`（主キー）、`applied_at`）を作る。アプライヤは、実行の間、Postgresのadvisory lockを専用の接続（セッション単位）で保持する。ロックの待機にはタイムアウトを設ける。これでJobが複数同時に走っても直列化され、アーカイブジョブの二重実行防止（2章）と同じ仕組みになる
  3. **成功してから記録する**。未適用のファイルをバージョンの昇順に、ファイル全体を**1文として**ClickHouseへ実行し、成功したらそのバージョンの行を挿入する。dirty状態と`force`は持たない。ClickHouseのDDLにはトランザクションがなく、ClickHouseの適用とPostgresへの記録は原子的でないため、間で失敗（プロセスの停止を含む）すると記録が残らないが、次の実行が同じファイルをもう一度流す。**1ファイル1文**とし、全DDLに`IF NOT EXISTS`（`DROP`は`IF EXISTS`）を付け、データを書き換えるマイグレーションは作らないので、再実行は安全である。このため、失敗したJobはリトライだけで復旧し、人手の操作を要しない
  4. **順序と整合性の検査**: ファイル名は`NNNNNN_name.sql`（upのみ。downは書かない）。未適用のバージョンが適用済みの最大より小さい場合（順序の逆転）、および適用済みのバージョンに対応するファイルがない場合は、何も実行せずエラーにする
  5. **全削除の経路を作らない**。アプライヤの公開APIは適用（`Apply`）のみとし、down・reset・dropに相当するものを持たない（追記専用の監査ストレージ。4.4節）
  6. DDLには`ON CLUSTER '{cluster}'`を書く（単一ノードでも、クラスタ定義を1レプリカで用意して同じファイルを使う）。状態がClickHouseにないため、接続先のノードを固定する必要はなく、ロードバランサ越しでもよい。分散DDLのタイムアウトでエラーが返ってもDDL自体は実行が続くことがあるが、冪等なので再実行で問題ない。migrate完了後に、全レプリカでスキーマが一致することを確認する
  7. クライアントは`clickhouse-go/v2`のみをリンクする。公式ClickHouseドライバ（`clickhouse-go`のv1を前提とするテストを持つ）をimportしないため、`sql.Register("clickhouse")`の二重登録を避けられる
  - **検討した代替案と結論**（2026-09-21）: 当初の決定は、golang-migrateの`database.Driver`を自作し、`iofs`のembedとバージョン算術だけを使うものだった。次の3案を評価した
    1. **goose**: 不採用。標準のClickHouse方言は、バージョン表が非複製の`MergeTree()`で`ON CLUSTER`がなく、ロックもClickHouseには使えない。したがって上記の3点の指摘がそのまま当てはまり、むしろクラスタモードは存在しない。`DialectCustom`+`WithStore`（6メソッド）+`WithLocker`（2メソッド）で状態とロックをPostgresへ逃がすことは可能だが、自作Driverと同量のコードを書くうえ、gooseのClickHouse方言は使わない。`db/migrate.go`がすでにgolang-migrateを使っているので、ツールとファイル規約が2系統になる
    2. **golang-migrateの`database.Driver`を自作**（当初の決定）: 不採用。`Up()`は`SetVersion(v, dirty=true)`を`Run`の前に書き、dirtyだと`ErrDirty`を返す（migrate.go）。ClickHouseの適用とPostgresへの記録が原子的でないため、途中の失敗のあとは`force`するまで再実行できず、K8sのJobのリトライ（`backoffLimit`）が`ErrDirty`で永続的に失敗して人手が要る。DDLが冪等なので、dirty状態は何も守っていない。また、契約に`Drop()`が含まれる。ドライバ適合テスト（`database/testing`）の`Test()`は最後に`TestDrop`の成功を要求するので丸ごとは使えない（`TestNilVersion`・`TestLockAndUnlock`・`TestRun`・`TestSetVersion`は個別にexportされており、`TestDrop`を外せば使える。`TestLockAndUnlock`は2回目の`Lock()`がエラーになることを期待するので、`pg_try_advisory_lock`が必要）
    3. **自前の小さなアプライヤ**（採用）: 約100〜150行（ファイルの並び替え、バージョン表、advisory lock、順次適用）。成功後に記録するので復旧が自己完結する。契約に合わせる制約（`Drop()`など）がない。失う機能（down、`force`、CLI、ファイル名の検証）は、要らないか、小さなテストつきで自前実装できる。Postgres側は変えない
  - **実装着手前の検証**（testcontainers、単一ノード+Keeper）: `ON CLUSTER`が動くこと。動かなければ、DDLを各レプリカへ個別に実行する方式にする。なお、gooseの`DialectCustom`による状態の分離は、インターフェースを読んで確認したのみで、実行していない（不採用のため検証しない）
- **ingest RPCのサービス間認証の方式**: 決定済み（2026-09-21、[ADR-0050](../adr/0050-audit-log-ingest-authn-authz.md)）。access tokenのローカル検証と、信頼済みシステムサービスclaim（[ADR-0049](../adr/0049-platform-status-via-access-token-claims.md)）。新しい認証情報の保管は発生せず、control-plane-architecture.md 234行目の未確定事項とは切り離された。ingest専用audience（`minerva-audit-ingest`）を使うことも決定済み（2026-09-21、ADR-0050 Decision 5。writerが信頼済みサービスのトークンの集約先になるため）。残る確認事項は、検証コストのベンチマーク（Phase 2）。実装はADR-0049の実装（[platform-status-claims-implementation-todo.md](../todo/platform-status-claims-implementation-todo.md)）に依存する
- **ingestのバッチ設計**: group commitのレイテンシ・スループット、送信キューの容量、gRPCクライアント側の負荷分散（writerの増減への追従）、`async_insert`とdedup tokenの併用可否（ADR-0048「実装着手前の検証項目」）。**併用可否・負荷分散・group commitの粗いレイテンシは検証済み**（2026-09-21、ADR-0048）: dedup tokenは`async_insert`とも併用でき、grpc-goのDNSリゾルバは接続が切れたときにしか再解決しないので、writerは`MaxConnectionAge`を設定し（`AUDIT_WRITER_GRPC_MAX_CONNECTION_AGE`、既定5分）、送信元は`dns:///`のheadless Service+`round_robin`で接続する。1バッチの挿入は1,000件までほぼ10〜12ms（単一ノード）。**Phase 2のベンチマークで決めるのは**、2レプリカ・`insert_quorum=2`・ネットワークを挟んだ場合の値、送信キューの容量、重複率
- **小規模・ローカル環境の最小構成**: 決定済み（2026-09-21）。ClickHouseの公式ドキュメントで、**単一ノード・1レプリカでもReplicatedテーブルにはKeeper（またはZooKeeper）が必要**と確認した（`zookeeper`設定がないとReplicatedテーブルは作成できず、Keeperが使えない状態での`INSERT`は例外、起動時に到達できなければread-onlyになる）。方針は次のとおり
  1. **テーブル定義は規模によらず`ReplicatedReplacingMergeTree`で統一する**。単一ノード用に非Replicatedのエンジンを使うとDDLが2系統になり、後からReplicatedへ移す際にテーブルの作り直しが要る（ADR-0044の「最初からReplicatedで作る」の理由）
  2. **ローカル・小規模は、ClickHouseを1コンテナとし、Keeperをサーバー内蔵の1台にする**。docker-composeのコンテナは増えない。`keeper_server`の設定と、`{shard}`・`{replica}`・`{cluster}`のマクロ、クラスタ定義（`remote_servers`）を設定ファイルで用意し、`ON CLUSTER`を含む本番と同じDDLをそのまま流せるようにする。本番は1シャード×2レプリカ+Keeper 3台（ADR-0044）で、本番のKeeperを内蔵にするか独立にするかは、Helm chart化の段階で決める（未検証）
  3. **`insert_quorum`は設定値として外に出す**（writerの環境変数`AUDIT_WRITER_INSERT_QUORUM`、既定1、本番のHelm valuesで2）。レプリカ1台でクォーラム2を要求すると挿入が`TOO_FEW_LIVE_REPLICAS`で失敗し、行は入らない（**検証済み**、2026-09-21、testcontainersの1ノード。`db/auditch/semantics_test.go`と、`AUDIT_WRITER_INSERT_QUORUM`をwriterの接続に配線した`db/auditch/conn_test.go`）。本番の2レプリカでの`select_sequential_consistency`の要否は未検証（ADR-0044）
  4. **小規模構成は冗長性がない**。1ノードが壊れるとホット層のデータが失われる（ADR-0044 Risks）。アーカイブを有効にしている分はテナントのバケットに残る。導入ドキュメント（[RUNBOOK](../guides/RUNBOOK.md)の「Audit Log Service」）に明記した
- ~~アーカイブ先オブジェクトストレージの外部クレデンシャル保管方式~~: **解消**。アーカイブ先はStorage Serviceのテナントバケットに決まり（ADR-0051）、外部クレデンシャルは不要。アーカイブ先の指定方法は4.5節（2026-10-03決定）。テナント自前の他社クラウドストレージは別問題（control-plane-architecture.md 10章）
- **署名付きマニフェストの署名鍵の保管方式**: 決定済み（2026-10-03）。プラットフォーム共通のEd25519鍵をK8s Secretに置き、署名は`ManifestSigner`のインターフェースの背後に置く（将来のKMSサービスへ差し替え可能）。マニフェストに`key_id`を入れ、公開鍵はAPIとバケットへのコピー（Object Lock下）で配る。ローテーションは旧鍵を検証用に残す手動方式。詳細は[実装todo](../todo/audit-log-implementation-todo.md)のPhase 7。アーカイブ先は自前のStorage Serviceなので、外部クレデンシャルの問題は署名鍵から切り離された。鍵を持つ運用者は将来バッチのマニフェストを偽造できる（ADR-0044 Tamper Resistance）
- **アーカイブ未設定Projectのホット層保持期限**: 決定済み（2026-09-21、4.3節）。`retention_class`の期間で強制削除する（watermarkの条件から除外）。アーカイブ有効→無効の切替は破壊的操作として扱い、内部用Projectは`365d`固定
- **監査対象イベントの網羅的な洗い出し**: 決定済み（2026-09-21、1.1節）。IAMの変更系とログイン成功・失敗を対象とし、SAのトークン発行・読み取り系・カタログ登録系は対象外。他サービス（未実装）は各サービスの実装時に洗い出す
- **MCP Adapterのツール呼び出し監査との統合**: 決定済み（2026-09-21）。MCP Adapterは、検証したユーザーのトークンをそのままバックエンドへ渡す（mcp-adapter-design.md）ため、MCP経由の変更操作も、バックエンドがユーザー本人の操作として通常どおり記録する（1.1節）。取れていない「MCP（LLMエージェント）経由か、CLI・Console経由か」の区別は、**トークンの`client_id`を、送信元がイベントの`metadata['client_id']`に記録**して、事後に判別できるようにする（`pkg/tokenverify`が`client_id`を返す。トークンはHydraが署名しており、なりすませない）。記録していない過去のイベントは後から分類できないため、Phase 1から記録する。**MCP Adapter自身がイベントを送る案は採らない**: Adapterを信頼済みシステムサービスにする必要があり、信頼済みSAは`CreateTrustedRoleBinding`などの強い権限を持つ（ADR-0025）。外部から到達でき、LLMが操作を駆動するAdapterに、この権限とサービス認証情報を持たせるリスクが大きすぎる。elicitationで拒否・キャンセルされた呼び出しは、何も起きていないため、要件が出るまで対象外（読み取り系は1.1節の方針どおり対象外）。**未検証**: (1) Hydraが発行するJWTアクセストークンに`client_id`が入っているか、(2) MCPクライアントはDynamic Client Registration（RFC 7591）で`client_id`が動的に払い出されるため、`client_id`から「MCP用」と分類する方法（登録時の`client_name`を見る、またはHydraのtoken hookで`client_kind`を付ける）。分類はPhase 1では行わず、`client_id`を残すだけにする。
- **Operator向けの横断照会**: 決定済み（2026-09-21、3.4節）。テナントのデータの横断参照は提供せず（ADR-0017 Decision 2のアクセス申請を使う）、プラットフォームスコープのイベントはOperator専用の`AuditPlatformAdminService`（`project_id`を取らない、`is_operator` claimでガード）で照会する。Operatorの操作は、承認されたRoleBindingのもとでテナントの`project_id`に`actor_type='operator'`で記録され、テナントは`actor_type`で絞り込める
- **Web Console/CLI連携**: 決定済み（2026-09-21）。UIの詳細設計は実装フェーズ（TODO Phase 8）に持ち越し、画面構成はproject-service-design.md 7章と同じ構成（`web/console/src/features/audit`）で、実装時に決める。APIから決まる要件は次のとおり
  1. **テナント向けの監査ログ画面**（`ListAuditEvents`）: 絞り込みは期間・`actor_id`・`actor_type`・`action`・リソース・`outcome`。「運用者の操作だけを表示」を1クリックで切り替えられるようにする（3.4節のAccess Transparency相当）。書き込み直後の数秒は反映されないことがある（5章）点をUIに示す。アーカイブ未設定のテナントには、「`retention_class`の期間を過ぎたイベントは削除される」旨の注記を出す（4.3節）
  2. **Operator Console**: `AuditPlatformAdminService`（3.4節）用の画面を1つ持つ（ログイン、Operator権限管理、内部SAのイベントの照会）
  3. **CLI/SDK**: `audit list`などを、cli-sdk-design.mdの構成に倣って追加する
- **Project削除との連携**: 決定済み（2026-09-29、[ADR-0074](../adr/0074-project-lifecycle-soft-delete-and-async-cascade.md)追記(b)・[ADR-0076](../adr/0076-service-enablement-policy-core-always-on-workload-opt-in.md)）。監査ログは基盤サービス（`ALWAYS_ON`）で、イベント本体はProject削除で消さず、保持期間に従う。`OnProjectDeleted`では、Projectごとのアーカイブ設定（`archive_enabled`）を停止し、実行中のアーカイブジョブを打ち切る。アーカイブ先のBucketは、Storageの削除で消えるため、Storageより先に実行される（依存グラフの`SOFT`辺、[ADR-0075](../adr/0075-service-lifecycle-declaration-in-service-operator-contract.md)）。`archive_enabled=true`の設定時は、そのProjectでStorageが有効かを確認し、未有効なら有効化を促すエラーを返す。Projectの削除の要求・開始・完了は、監査イベントとして記録される
