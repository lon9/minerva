# Notification Service 設計

実装TODO（進捗の正本）: [notification-service-implementation-todo](../todo/notification-service-implementation-todo.md)

## 1. スコープ方針

Notification Serviceは、プラットフォーム内部で発生したイベント（Project作成、Build完了、AccessRequestの承認等）を集約し、テナントおよびPlatform Operatorへ配信する。[control-plane-architecture.md](../architecture/control-plane-architecture.md) 3章の「内部イベントのpub/sub、Webhook配信」を具体化したものだが、配信チャネルの優先順位は以下の通り決定した（2026-09-23）。

### 1.1 配信チャネルの優先順位

1. **Phase 1（本ドキュメントのスコープ）**: Web Consoleのアプリ内通知センター（開いている間だけリアルタイムに届く）＋ Go SDK/CLI（`ListNotifications`/`WatchNotifications`、protoから自動生成されるため追加実装不要）
2. **Phase 2（後続）**: テナント向けWebhook配信、プラットフォーム内部アラート（Slack/Email）

OSレベルのWeb Push（Service Worker/VAPID）は採用しない。タブを開いている間のみの配信で十分と判断した。

### 1.2 責務の境界

| サービス | 役割 | 本サービスとの関係 |
|---|---|---|
| **PubSub Service**（未着手、ADR-0046） | テナントが自分でtopic/subscriptionを作る汎用pub/subプロダクト。データ系はテナントが直接NATS Tenantクラスタへ接続 | 別物。本サービスはNATSを使わない（3章）ため、基盤も共有しない |
| **IAM**（既存） | ユーザー招待・パスワードリセット等の認証フロー固有メール | 対象外。既存実装（Hydra/デバイスフロー）を変更しない |
| **Audit Service**（既存） | 監査証跡としてのイベント記録（コンプライアンス目的、照会中心） | 別の目的・別のストア。Notification Serviceは「人に知らせる」ことが目的で、既読管理・実効通知権限を持つ点が異なる |

## 2. サービス構成（プロセス分離）

IAM/Auditと同じ「低頻度の管理系 / 高頻度のホットパス」分離パターンを踏襲する。

| プロセス | 役割 | 特性 |
|---|---|---|
| **`notification-admin`** | テナント/CLI向け`NotificationService`（Connect-RPC + gRPC、ADR-0014）。`ListNotifications`/`WatchNotifications`/`MarkAsRead`/`MarkAllAsRead`/`GetUnreadCount`。Operator向けには別ポートで`NotificationPlatformAdminService`（ADR-0022のIAM Platform Admin踏襲、Traefik内部entryPoint経由） | 低頻度・読み取り中心。Postgres LISTENを常時張るため、コネクション管理に注意（6章） |
| **`notification-worker`** | 内部専用`NotificationIngestService`（送信元サービスからのイベント受信、3章）。受信者解決（4章）とPostgres書き込みを担当 | 高頻度寄り。外部へは公開しない |

CLI/SDKは既存パターン通りprotoから生成されるため、`minerva notifications list`/`watch`は`notification-admin`のproto定義を書けば自動的に得られる。

## 3. イベントモデルと配送経路

ブローカー（NATS/Kafka）は使わない。[ADR-0053](../adr/0053-notification-ingest-without-broker.md)の通り、監査ログ（ADR-0048）と同じ理由（現時点で購読者はNotification Serviceのみ、想定量は低頻度、複数購読者・リプレイ要件が今のところ存在しない）で、送信元プロセスからgRPCで直接送る方式を採用する。

```
送信元サービス → pkg/platformevents（プロセス内有界キュー、pkg/auditlogと同型）
→ gRPC NotificationIngestService.PublishEvents（unaryバッチ）
→ notification-worker（K8s Service、round-robin、MaxConnectionAgeでスケール追従）
→ 受信者解決（4章） → Postgresへ書き込み（notification_events + notification_recipients）
```

### 3.1 イベント封筒

```
id               ULID（重複排除・冪等性のキー）
event_type       string（例: "build.completed"、表示用。workerは値を検証しない）
source_service   string（送信元サービス名。リクエストには含めず、ingestの認証済みピアから決める）
scope            PRINCIPAL | PROJECT | GLOBAL | OPERATOR（送信元が申告する。3.3節）
project_id       nullable（scope=PROJECTで必須）
principal_id     nullable（scope=PRINCIPALで必須）
occurred_at      timestamp
payload          JSON（イベント固有のデータ、Web Console側の表示に使う）
```

### 3.2 配送保証・欠落の扱い

ADR-0048と同型の方針を採用する。

- at-least-once。exactly-onceは目指さない
- 送信元の`pkg/platformevents`は有界キューで、キュー溢れ時はドロップを許容する（監査ログと異なり`outcome`優先度のような区別は不要。通知は「知らせ」であり、1件の欠落が業務トランザクションの正しさに影響しない）
- `notification-worker`はイベントIDで冪等に扱う（同じIDの再送は無視する）
- 送信元の認証は[ADR-0050](../adr/0050-audit-log-ingest-authn-authz.md)と同じ仕組み（access tokenのローカル検証＋信頼済みシステムサービスclaim）を再利用し、新しい認証方式は作らない

### 3.3 スコープの自己申告と検証の範囲（2026-09-23決定）

`notification-worker`は、`event_type`ごとの中央カタログを持たない。何を・どのscopeで送るかは送信元サービス自身の責任とし、workerは構造的な検証のみ行う。

- `source_service`は認証済みピアから決める（3.2節）。サービスグループがあればグループ名、無ければ`service_name`。クラスタ別のSA（`build-<cluster>`、グループ`build`）のイベントも`build`のものになり、fan-outの権限キー`build.notifications.receive`が一致する（`pkg/caller`の`ServiceIdentity`、ADR-0092と同じ優先順。2026-11-28改訂）
- scopeに応じた必須フィールドの有無（`scope=PROJECT`なら`project_id`必須、`scope=PRINCIPAL`なら`principal_id`必須等）
- `event_type`自体は表示用の自由文字列として扱い、値の意味的な正しさ（「このevent_typeは本当にこのscopeで正しいか」等）は検証しない

これは監査ログの`audit-writer`と同じ考え方である（[audit-log-design.md](./audit-log-design.md) 3章）。`audit-writer`も、認証済みピアとの`source_service`一致・必須フィールド・`occurred_at`の許容窓は検証するが、「どのイベントを記録すべきか」「`action`に何を入れるべきか」という意味的な妥当性は送信元サービスの実装時の判断に委ねており、中央カタログでの事前登録・検証は行っていない。

当初案では`notification_event_types`カタログ（PostgresテーブルとADR-0029の`DescribeCatalog`pull機構の流用）を置き、未登録`event_type`をworkerが拒否する設計だったが、以下の理由で撤回した。

- Notification Serviceは配送するだけで、通知内容の意味的な正しさを決定する立場にない（IAMが認可の意思決定者としてpermission_keyの正本を持つ必要があるのとは事情が異なる）
- 何を送るかは各送信元サービス自身の責任であり、通知サービス側に中央カタログを置くと、サービスが増えるたびに双方向の登録・同期という結合が生まれる
- 監査ログという直接の先例が、同種の検証範囲（構造検証のみ、意味検証なし）ですでに運用されている

PROJECT/OPERATORスコープのfan-outに必要な通知専用permission_keyも、カタログ参照ではなく`<source_service>.notifications.receive`という固定の命名規約（4.2節）から導出する。サービスごとに1つの通知専用permission_keyがあれば足りる設計のため、event_type単位の登録は元々不要だった。

## 4. スコープと受信者解決

[ADR-0054](../adr/0054-notification-scope-and-permission-gated-fanout.md)で決定。

| scope | 受信者解決 |
|---|---|
| `PRINCIPAL` | イベント自体の`principal_id`。fan-out不要 |
| `PROJECT` | 4.1節のアルゴリズム。`notification_recipients`へfan-outする |
| `GLOBAL` | 全テナントユーザー。fan-out不要（5章のクエリで直接判定） |
| `OPERATOR` | `IamPlatformAdminService.ListOperators()`の`user_ids`と、`ListTrustedSystemServices()`で`receives_operator_notifications`が立っているSA（ADR-0126）。`notification_recipients`へfan-outする |

### 4.1 PROJECTスコープの受信者解決アルゴリズム

「そのイベントの発行元が本来持つ業務パーミッション（例: `build.view`）」ではなく、**通知専用のパーミッション**でフィルタする。理由は4.2節。

```
1. candidates = IamAdminService.ListRoleBindings(project_id) の principal 一覧
   - PRINCIPAL_TYPE_USER / PRINCIPAL_TYPE_SERVICE_ACCOUNT はそのまま候補に追加
   - PRINCIPAL_TYPE_GROUP は IamAdminService.ListGroupMembers(group_id) で展開してから候補に追加
     （ネストしたGroupがある場合は再帰的に展開する）
2. pkg/authz（既存の内部サービス共通クライアント、UDS優先→IAM Authzフォールバック）で
   CheckPermissions(project_id, candidates, "<source_service>.notifications.receive") をバッチ呼び出し
3. true が返った principal だけを notification_recipients へfan-outする
```

ビットマスクRBAC・Group階層の実効権限計算はNotification Service側で再実装しない。判定は既存の`CheckPermission`/`CheckPermissions`（IAM Authz、L1/L2キャッシュ経由）にそのまま委譲する。`IamAdminService`（低頻度・書き込み中心のプロセス）への呼び出しはRoleBinding/Group一覧の取得のみで、頻度が高い判定はIAM Authz側（キャッシュ済み）に寄る。

**受信者解決の共有（2026-12-23）**: 1回に取り出したイベント（最大50件）のうち、ProjectとSource Serviceが同じものは、受信者を1回だけ解決して共有する。保持するのはそのバッチの処理中だけで、次のバッチは解決し直す。権限を外された人に届き続ける時間を持つTTLキャッシュは採らない。失敗した解決は保持しない。バッチをまたぐ解決の繰り返し（SCALE-019）は残る。

**fan-outの失敗の扱い（2026-11-29改訂）**: 失敗したイベントは`fanout_pending`のまま残り、リース（2分）が切れるたびに再試行する。回数の上限は無い。例外は2つある。1つは、IAMが`InvalidArgument`を返した場合で、どのサービスも宣言していない権限キーがこれに当たる。もう1つは、保存（`stored_at`）から24時間を過ぎても`PermissionDenied`のままの場合である。削除されたProjectや、実在しないProject（`clusters verify`の通しの検査の検査用Project）のイベントは、何度再試行しても拒否される（2026-11-29に利用者が選択）。どちらも再試行しても直らないので、ワーカーはイベントを`fanout_pending = false`にして、`fanout_failed_at`と`fanout_failure`に時刻と理由を残し、Errorログと`minerva.notification.fanout.failed`（`source_service`別）を出す。このイベントは誰にも届かない。ほかのコードは、時間がたてば直る可能性があるので、期限なく再試行する。`Unavailable`やDBの失敗は24時間を過ぎても打ち切らない。長い障害で通知を失わないためである。fan-outのRoleBindingがまだ無い場合の`PermissionDenied`も、24時間以内は再試行する。**fan-out用のRoleBindingの欠落や、`notification-worker`の信頼の不備が24時間続くと、その間のイベントは打ち切られる**（`minerva.notification.fanout.failed`とErrorログで分かる）。権限キーの登録より先にイベントが届く順でデプロイすると、そのイベントも打ち切られる。原因を直した後は、該当の行を`fanout_pending = true`に戻すと再処理される。24時間を過ぎた行は、再び拒否されるとすぐに打ち切られる。

### 4.2 通知専用permission_keyの新設

イベントの発行元が本来持つ表示/操作パーミッション（`build.view`等）を流用せず、**サービス単位の専用permission_key**を新設する。

- 命名規約は既存パターン（`<service>.<resource>.<action>`、例: `project.projects.read`）に合わせ、`<service>.notifications.receive`とする（例: `build.notifications.receive`）
- `tier=reader`で登録する（ADR-0029）。基本ロール（Scout/Tactician/Strategos）の権限集合はtierから自動再計算されるため、登録するだけで「Projectに何らかの形でアクセスできる人は通知も受け取る」という妥当な初期状態になる
- カスタムロールでこのpermission_keyだけを外せば「アクセスはできるが通知はいらない」という構成も表現できる
- 「アクセス権」と「通知権」を分離したことによる負荷面の懸念（L1/L2キャッシュへの影響）は無視できる規模と判断した。L2はprincipal単位でビットマスク全体をキャッシュするため影響なし、L1はpermission_key単位でキーが増えるが既存のTTL 5秒・LRU上限10万エントリの範囲内に収まる想定
- **Orchestratorのイベント（2026-10-17）**: `release.rollout_*`・`function.deployed/failed`・`database.*`は、送信元の認証済みサービス名が`orchestrator`なので、キーは`orchestrator.notifications.receive`の1つ（writer tier）。`<service>`をリソース種別ごとの名前（`function`等）にしても、ingestは送信元と認証済みピアの一致を要求するため効かず、宣言されていないキーはIAMが失敗として扱う（fail-closed）。宣言はApplication Serviceの`PermissionSpecs`が担う
- **登録手順（Phase 6）**: `<service>.notifications.receive`はIAM側で一切特別扱いしない。各送信元サービスが自分自身の`permissions.go`の`PermissionSpecs`に`tier=reader`で追記するだけの、他のpermission_key（例: `project.projects.read`）と全く同じADR-0029標準手順（`ServiceOperatorService.DescribeCatalog` → IAMの`InitializeServiceCatalog` → `RegisterPermission` → `recomputeBasicRolePermissions`）に従う。通知専用の登録API・レビューフローは新設しない。`tier=reader`のため、登録するだけでScout/Tactician/Strategos全ロールへ自動的に含まれる（`TestCatalogService_RegisterPermission_notificationReceiveKeyAtReaderTierReachesBasicRoles`、services/iam/admin/catalog_test.goで確認済み）。最初の登録者はPhase 7でProject Serviceが`project.notifications.receive`を追加する

### 4.3 OPERATORスコープ

`platform_operators`はuser_idのみをキーにする（ADR-0017）。ServiceAccountをOperatorにする仕組みは存在しないため、OPERATORスコープの受信者は、人間のOperatorユーザーに加えて、**信頼済みレジストリで`receives_operator_notifications`が立っているServiceAccount**とする（[ADR-0126](../adr/0126-deliver-operator-scope-notifications-to-flagged-trusted-service-accounts.md)。イベント駆動の自動化がSAとして通知を受けるため）。フラグの既定は配信しない。切り替えは人間のOperatorだけが`SetOperatorNotificationRecipient`で行う。

Operator全員一律に配信する（Operator内のrole enumによる絞り込みは行わない）。将来必要になれば、PROJECTスコープと同じ枠組み（`ListOperators`にrole情報を含めて絞る）で拡張する。

## 5. データモデル

```sql
CREATE TABLE notification_events (
    id             TEXT PRIMARY KEY,        -- ULID
    event_type     TEXT NOT NULL,
    source_service TEXT NOT NULL,
    scope          TEXT NOT NULL,           -- PRINCIPAL | PROJECT | GLOBAL | OPERATOR
    project_id     TEXT,                    -- scope=PROJECTで必須
    principal_id   TEXT,                    -- scope=PRINCIPALで必須
    occurred_at    TIMESTAMPTZ NOT NULL,
    payload        JSONB NOT NULL
);

CREATE TABLE notification_recipients (
    notification_event_id TEXT NOT NULL REFERENCES notification_events(id),
    recipient_id           TEXT NOT NULL,   -- users.id または platform_operatorsのuser_id
    PRIMARY KEY (notification_event_id, recipient_id)
);
-- PROJECT/OPERATORスコープのみ書き込む。PRINCIPAL/GLOBALは不要（4章）

CREATE TABLE notification_reads (
    recipient_id           TEXT NOT NULL,
    notification_event_id  TEXT NOT NULL REFERENCES notification_events(id),
    read_at                TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (recipient_id, notification_event_id)
);
-- 全scope共通。既読になった時だけ行を作る（未読を先回りして行を作らない）
```

未読一覧のクエリ（4スコープ共通）:

```sql
SELECT e.* FROM notification_events e
LEFT JOIN notification_reads r
  ON r.notification_event_id = e.id AND r.recipient_id = :recipient_id
WHERE r.read_at IS NULL
  AND (
    (e.scope = 'PRINCIPAL' AND e.principal_id = :recipient_id)
    OR e.scope = 'GLOBAL'
    OR (e.scope IN ('PROJECT', 'OPERATOR')
        AND EXISTS (SELECT 1 FROM notification_recipients nr
                    WHERE nr.notification_event_id = e.id AND nr.recipient_id = :recipient_id))
  )
ORDER BY e.occurred_at DESC;
```

GLOBALスコープは行を複製しない（全ユーザー分の`notification_recipients`行を作ると規模に比例して肥大化するため）。上記クエリの`OR e.scope = 'GLOBAL'`が無条件にヒットする形で表現する。

### 保持期限（2026-12-23決定、CF-37）

通知は保存（`stored_at`）から**90日**で、既読・未読を問わず削除する。受信者・既読・外部宛先への配信の行も一緒に消える。`notification-worker`が1時間ごとに1,000件ずつ削除する。期間は`NOTIFICATION_WORKER_RETENTION`（chartの`retention`）で変えられる。消した通知は戻せない。長く残す必要のある事象は、監査ログに記録されている。

## 6. リアルタイム配送

[ADR-0054](../adr/0054-notification-scope-and-permission-gated-fanout.md)決定。Postgres `LISTEN`/`NOTIFY`を使う（Valkeyは使わない）。

```
notification-worker: INSERT ... ; NOTIFY notification_events, '<recipient_id>'
  -- INSERTと同一トランザクション内でNOTIFYする（book-keepingと通知の原子性を保証）
notification-admin（各レプリカ）: LISTEN notification_events
  → 該当recipient_idを持つローカルのWatchNotificationsストリームがあれば即座にpush
```

- ストリームは、接続時のアクセストークンの期限（長くても10分）で、エラーなしに閉じる。認証は接続の時にしか行わないので、閉じないと無効化した利用者に届き続ける（[ADR-0139](../adr/0139-user-deactivation-and-revocation-bounded-by-the-access-token-lifetime.md)の上限に合わせる）。クライアントは開き直し、切れていた間の分は`ListNotifications`で取る
- `notification-admin`はPgBouncer等の外部プーラーを経由しない（本リポジトリはpgxpoolのクライアント側プールのみで、LISTEN専用のセッション接続を確保できる）
- Postgres NOTIFYはfire-and-forget（未接続時は届かない）だが、正本は`notification_events`テーブルなので、再接続時は`ListNotifications`で埋め合わせられる。表示の遅延はあり得るが欠落はしない
- GLOBALスコープの`NOTIFY`ペイロードは`recipient_id`ではなく固定の`*`のような値にし、各レプリカが「GLOBAL宛のローカルストリーム全員」に転送する

## 7. proto定義（`paas.notification.v1`）

`/proto/paas/notification/v1/`配下に配置する。詳細は実ファイルを参照（RPCの一覧を設計書に複製するとずれるため）。

| ファイル | サービス | 公開範囲 |
|---|---|---|
| [`notification.proto`](../../proto/paas/notification/v1/notification.proto) | `NotificationService`（照会・既読化・`WatchNotifications`のserver streaming、通知先`Destination`のCRUD・`TestDestination`） | Traefik経由で公開 |
| [`notification_platform.proto`](../../proto/paas/notification/v1/notification_platform.proto) | `NotificationPlatformAdminService`（`NotificationService`と同一メッセージ型を再利用＋`SendNotification`・Destination管理。Traefik内部entryPoint経由でOperatorのみ） | 内部限定 |
| [`notification_ingest.proto`](../../proto/paas/notification/v1/notification_ingest.proto) | `NotificationIngestService`（`PublishEvents`のunaryバッチ。`AuditIngestService`と同型、ADR-0048） | 内部専用・外部非公開 |
| [`notification_common.proto`](../../proto/paas/notification/v1/notification_common.proto) / [`notification_destination.proto`](../../proto/paas/notification/v1/notification_destination.proto) | 共通メッセージ・Destination関連メッセージ | — |

## 8. 未確定事項 / Phase 2以降

- ADR-0045（NATS採用）をテナント向けPubSub専用に適用範囲を絞る改訂が必要（本サービスはNATSを使わないため）
- Webhook配信（署名・SSRF対策・リトライ）、プラットフォーム内部アラート（Slack/Email）
- ServiceAccountをOperatorにする仕組み（IAM側の別ADR）
- 通知の既読以外のユーザー設定（イベント種別ごとのミュート等）
- ~~`notification-admin`のPostgres LISTEN接続がレプリカ数に対してどこまでスケールするかの検証~~（解消済み、2026-09-23）: `notification.Listener`はレプリカごとに1本、`pool.Acquire`で恒久的に保持するセッション接続を使う（本章のとおり）。この保持分を`DatabaseMaxConns`の外側で確保していなかったため、実際のクエリ用コネクション数が設定値より1本少なく目減りしていた（`cmd/notification-admin/main.go`の`poolReservedConnsForListener`導入前）。`newPoolConfig`が`DatabaseMaxConns + poolReservedConnsForListener(=1)`を`pgxpool.MaxConns`に設定するよう修正し、`DatabaseMaxConns`は常に「クエリ用コネクション数」を表す値として扱えるようにした。これにより、レプリカ数に対するPostgresの必要コネクション総数は`レプリカ数 × (DatabaseMaxConns + 1)`という単純な式で見積もれる（既定値では1レプリカあたり6本）。実際の`max_connections`余裕とレプリカ数の上限をどこまで見るかは、他サービスとの合算値を含めた運用判断であり、本サービス固有の残課題ではない

（提案・2026-10-10、[ADR-0102](../adr/0102-provisioning-progress-ui-uses-get-as-truth-and-notifications-as-refetch-signal.md)）**プロビジョニング進捗のUI反映**: 通知は進捗の運び手にせず、終端・マイルストーンの通知を、UIがリソースの`Get`を再取得する合図としてのみ使う。通知サービス・通知センターは`event_type`・`payload`を解釈しない（3.3節のまま）。NOTIFYのみで配送する揮発イベントは後回し（Postgres NOTIFYはテーブルなしで使えるが、現状のペイロードは`recipient_id`のみで読み出し先のテーブルを前提にしているため、ペイロードへのイベント内容の格納と宛先の絞り込みの設計が要る）。

（決定済み・2026-09-23）GLOBALスコープの発行権限は、実行時の追加ガードを設けず各送信元サービスの責任とする（3.3節）。当初検討していたカタログ登録レビューによるゲートも、カタログ自体を撤回したため不要になった。

（決定・2026-09-29、[ADR-0074](../adr/0074-project-lifecycle-soft-delete-and-async-cascade.md)追記(c)）**Projectの削除ライフサイクルと通知**: 受信者は、RoleBinding・グループから解決される（[ADR-0055](../adr/0055-notification-fanout-role-binding-instead-of-platform-admin-bypass.md)）ため、IAMの後始末の後では、Projectのイベントを通知できない。このため、`project.delete_requested`（削除予約）・`project.undeleted`（復元）・`project.deleting`（カスケード開始、IAMの段より前）を、状態遷移の時点で発行し、最終の`project.deleted`は通知としては発行しない。Notification Serviceは基盤サービス（`ALWAYS_ON`）で、IAMに`HARD`依存し、`OnProjectDeleted`で当該ProjectのPROJECTスコープの通知を削除する（IAMより先の段で実行される）。
