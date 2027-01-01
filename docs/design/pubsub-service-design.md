# PubSub Service 設計（`pubsub-admin`）

[control-plane-architecture.md](../architecture/control-plane-architecture.md)のテナント向けPubSubの詳細設計。方針は[ADR-0046](../adr/0046-tenant-pubsub-hybrid-exposure.md)（管理系gRPC＋データ系NATS直接接続）、基盤は[ADR-0045](../adr/0045-nats-jetstream-as-platform-message-broker.md)（NATS JetStream、1 Project = 1 Account）、本設計の具体は[ADR-0106](../adr/0106-pubsub-service-postgres-claims-nats-account-per-project-and-scoped-user-jwt.md)。

実装状況（2026-10-16）: スパイク16とPhase 0〜6（収束ループ、gRPC・認可、Operator・監査・通知・メトリクス、SDK/CLI/Web Console、Helm・本番Traefik router・RUNBOOK、署名鍵ローテーション）まで実装済み。ADR-0045・0046・0106・0107はaccepted。残りは[pubsub-service-implementation-todo.md](../todo/pubsub-service-implementation-todo.md)を参照。

## 1. スコープ方針

| 対象 | 扱い |
|---|---|
| Topic（Stream）・Subscription（durable pull Consumer）のCRUD | 本設計の対象 |
| publish/consume用の短命user JWTの発行 | 本設計の対象 |
| クォータ（Topic数・Subscription数・保持量） | 本設計の対象。全Project共通の静的上限（per-Projectの設定は、プラン・課金の要件が出るまで持たない） |
| Account単位の利用量メトリクス | 本設計の対象。課金は対象外（[ADR-0087](../adr/0087-supply-chain-scan-sbom-and-usage-signals-without-metering-service.md)） |
| 公開経路（TLSパススルー or WebSocket） | **スパイク16の結果待ち**。本設計では抽象化して扱う |
| push型Subscription（HTTP webhook配信） | **スコープ外**（v2）。FaaSのPubSubトリガーは、PubSubにpush型を足さず、FaaS側の専用ディスパッチャがpull Consumerから配信する（[ADR-0110](../adr/0110-function-triggers-http-and-schedule-first-pubsub-via-dispatcher.md)、proposed） |
| スキーマ検証・メッセージ変換・Exactly-once・順序保証（パーティション） | **スコープ外** |
| Key-Value/Object Store | **スコープ外**（JetStreamの機能だが公開しない） |
| 長期リプレイ | **スコープ外**（保持期間は上限つき、ADR-0045 Decision 8） |

## 2. サービス構成

| プロセス | 置き場所 | 責務 |
|---|---|---|
| `pubsub-admin`（`services/pubsub`） | Platform | gRPC（`PubSubService`）、Postgresが正、**収束ループ**（DB→NATS）、署名鍵（`Signer`）、user JWT発行、`ServiceOperatorService`、掃除 |
| NATS（Tenantクラスタ） | 専用 | operator mode＋`nats-resolver`（full）。3ノード、`sync_interval: always`、R3（ADR-0045 Decision 2・4） |

```mermaid
flowchart LR
    user["利用者"] -->|"Create/Delete/IssueCredentials<br/>(Traefik: ForwardAuth)"| admin["pubsub-admin"]
    admin -->|正本| pg[("Postgres<br/>pubsub_*")]
    admin -->|"Account JWT push / Stream・Consumer 収束<br/>(system account)"| nats["NATS Tenantクラスタ"]
    client["テナントのNATSクライアント"] -->|"user JWT + NKey<br/>(TLS、経路はスパイク16)"| nats
    admin -.->|"$SYS / accstatz"| nats
```

## 3. データモデル（Postgres）

| テーブル | 主な列 | 備考 |
|---|---|---|
| `pubsub_accounts` | `project_id` PK、`account_public_key`、`signing_key_ref`、`jwt_version`、`state` | Projectごとに1行。最初のTopic作成時に作る |
| `pubsub_topics` | `id`、`project_id`、`name`、`retention_seconds`、`max_bytes`、`max_msg_bytes`、`state`、`created_at`、`updated_at`、`deleted_at` | `UNIQUE (project_id, name) WHERE state <> 'DELETED'` |
| `pubsub_subscriptions` | `id`、`topic_id`、`name`、`ack_wait_seconds`、`max_deliver`、`state`、`updated_at` | `UNIQUE (topic_id, name)` |
| `pubsub_credential_revocations` | `project_id`、`user_public_key`、`revoked_at` | Account JWTのrevocationsの元データ。期限切れ分は掃除 |

- `state`: `PENDING`/`ACTIVE`/`DELETING`/`DELETED`（収束ループが`PENDING`→`ACTIVE`、`DELETING`→`DELETED`へ進める）
- `updated_at`は`etag`の元（ADR-0130）。利用者のUpdateだけが進め、収束ループの状態遷移・失敗記録では変えない（変えると読んだ直後のetagが常に食い違う）
- 収束ループは`SELECT ... FOR UPDATE SKIP LOCKED`で行を取り、複数レプリカでも動く。ドリフト検出のため、一定間隔でNATS側の実体と突き合わせる

## 4. NATSへの写像

- **Account**: `max_mem`/`max_streams`/`max_consumers`/`conn`/`payload`を全Project共通の静的上限から導いて必ず設定。`max_file`は無制限（単一サーバーはAccountの上限の全量を予約し、Project数が止まるため。ADR-0045の改訂）。`max_bytes`必須。JetStream有効
- **Topicの既定の`max_bytes`は64MiB**。NATSは使っていなくても`max_bytes`を予約するので、この値が置けるTopicの総数を決める。処理済みのメッセージも上限か保持期間まで残るため、購読が長く止まる用途は大きい値を指定する（最大は、下の Project の合計の上限と10GiBの小さい方。3レプリカの既定では約3.3GiB）
- **Topic → Stream**: 名前は`<topic_name>`、subject `t.<topic_name>`、`retention: limits`、`max_age`/`max_bytes`/`max_msg_size`はTopicの値（上限つき）、`storage: file`、`num_replicas: 3`、`discard: old`、重複排除窓2分（`Nats-Msg-Id`をクライアントが付けられる）
- **Subscription → Consumer**: durable、`ack_policy: explicit`、`deliver_policy: all`（作成時点以降のみにするオプションは`start_from`で提供）、`max_deliver`/`ack_wait`はSubscriptionの値、`filter_subject: t.<topic_name>`
- **DLQ**: `max_deliver`超過は`$JS.EVENT.ADVISORY.CONSUMER.MAX_DELIVERIES.*`で通知される。v1ではadvisoryを`pubsub-admin`が購読せず、利用者が自分で購読できるようにAccountのexportを設定するにとどめる（リソースの先回りをしない）

## 5. 認可と認証情報

### 5.1 管理系（IAM Authz）

| 権限 | 内容 |
|---|---|
| `pubsub.topics.create` / `get` / `list` / `update` / `delete` | Topic |
| `pubsub.subscriptions.create` / `get` / `list` / `update` / `delete` | Subscription |
| `pubsub.credentials.issuePublisher` | `IssueCredentials`（`role=PUBLISHER`） |
| `pubsub.credentials.issueSubscriber` | `IssueCredentials`（`role=SUBSCRIBER`） |
| `pubsub.credentials.revoke` | `RevokeCredentials` |

スコープはProject。`OPT_IN`、`handles_project_deletion: true`。`pkg/authz`の`CheckPermission`を**全RPCの先頭**で呼ぶ（Project Service・IAM Adminの過去の認可欠落を繰り返さないため、RED第一テストは認可拒否にする）。運営向け（Operator）は`PubSubPlatformAdminService`に、cross-projectの一覧と強制遮断（Account停止）を置く（v1に含める。Routingと同じ方針）。

### 5.2 データ系（user JWT）

`IssueCredentials(project_id, role, topic|subscription, user_public_key, ttl)`:

1. `CheckPermission`
2. 対象のTopic/SubscriptionがProjectに属し`ACTIVE`か検証
3. 公開鍵がNKey user（`U`始まり）として妥当か検証。秘密鍵は受け取らない
4. 権限テンプレートから最小のsubject集合を生成（**純関数**。`PUBLISHER`: `t.<topic>`へのpublishと`$JS.API.STREAM.INFO.<stream>`程度。`SUBSCRIBER`: `$JS.API.CONSUMER.MSG.NEXT.<stream>.<consumer>`・`$JS.API.CONSUMER.INFO.*`・`$JS.ACK.<stream>.<consumer>.>`（v1、既定）と`$JS.ACK.*.*.<stream>.<consumer>.>`（v2）、`_INBOX.<ユーザー公開鍵>.>`のsubscribe。他の保持者の応答を傍受させないため。クライアントは `nats.CustomInboxPrefix("_INBOX.<公開鍵>")` で接続する必要があり、CLIは `Inbox prefix` を表示する。SEC-014）
5. Accountのsigning keyで署名。TTLは既定1時間、最大24時間。`bearer`ではなく`NKey`による接続時の署名検証を必須にする
6. 監査ログに`pubsub.credentials.issue`（発行先公開鍵、role、対象、TTL）を記録

### 5.3 失効

短命が主。即時失効は`RevokeCredentials`（公開鍵指定）または対象リソースの削除時に`pubsub_credential_revocations`へ追加し、Account JWTのrevocationsを更新してpushする。

## 6. API（`paas.pubsub.v1.PubSubService`）

| RPC | 概要 |
|---|---|
| `CreateTopic` / `GetTopic` / `ListTopics` / `UpdateTopic` / `DeleteTopic` | Topic。Deleteは`DELETING`にして収束ループが消す（Subscriptionも同時に） |
| `CreateSubscription` / `GetSubscription` / `ListSubscriptions` / `UpdateSubscription` / `DeleteSubscription` | Subscription |
| `IssueCredentials` | 5.2。応答に接続先URL（公開経路）と有効期限 |
| `RevokeCredentials` | 5.3 |
| `GetUsage` | Account別の保持バイト数・メッセージ数・接続数（直近値） |

- `ListTopics`/`ListSubscriptions`は`pkg/apipage`のページング作法に従う。`name`（Subscriptionは`topic_id`と併用）で完全一致の絞り込みができる（宣言的applyが名前から引くため。ADR-0130）
- `UpdateTopic`/`UpdateSubscription`は`resource`＋`update_mask`（`pkg/fieldmask`）。更新できるのはTopicの`retention_seconds`/`max_bytes`/`max_msg_bytes`とSubscriptionの`ack_wait_seconds`/`max_deliver`で、0は既定値。`name`・`topic_id`・`start_from`は`immutable`（FAILED_PRECONDITION）。`resource.etag`が現在値と違えばABORTED、空なら無条件。行を更新して`next_attempt_at`を現在にし、収束ループが`UpdateStream`/`UpdateConsumer`で反映する。保持中のメッセージと配信位置は保たれる（Phase 0 S1、`nats_backend_test`で検証）。上限を下げると超えた分のメッセージはNATSが破棄する。収束ループは変更を「ドリフト修復」として数えるため、Update直後は`drift`メトリクスが1つ増える
- クォータ（Topic数・Subscription数）は`Create*`時に生きている行数と静的上限を比較して強制する（並行作成で1件超過しうるが、Accountの`max_streams`/`max_consumers`がNATS側の最終防壁になる）
- 保持量の上限: Project の生きている Topic（`DELETING` を含む）の `max_bytes` の合計は、Project の保存容量（`PUBSUB_ADMIN_ACCOUNT_MAX_DISK_BYTES`、既定 10GiB。全レプリカ分で数える）÷ Stream のレプリカ数まで。NATS の Account には設定しないので、守るのは pubsub-admin だけである。`CreateTopic` と `max_bytes` を増やす `UpdateTopic` が、Project ごとの advisory lock を取ったトランザクションで検査し、超過は `resource_exhausted`。advisory lock は、同時作成がまとめて超えるのを防ぐ（NATS の検査では防げなかった。2026-12-12 Kind で確認）。上限を下げた後の既存の Topic は、増やさない更新なら通る

## 7. 横断的関心事

- **監査ログ**: `pubsub.topics.create/update/delete`、`pubsub.subscriptions.create/update/delete`、`pubsub.credentials.issue/revoke`。`pkg/auditlog`の既存recorderパターン
- **通知**: Account上限への接近（保持量80%）、収束の連続失敗
- **メトリクス**: 収束ループの結果別カウンタとレイテンシ、ドリフト件数、Account別使用量、署名の件数
- **Project削除**: `OnProjectDeleted`でAccountごと削除（Stream・Consumer・JWT）。冪等で、再実行がポーリング（ADR-0074/0075）
- **セキュリティ**: Topic名の厳格な検証（subjectへの埋め込み前）、NKey公開鍵の検証、TLS必須、Accountの接続数・payload・slow consumer制限、署名鍵は`Signer`の背後
- **署名鍵**: 初期はK8s Secret。`Signer`インターフェースで隠し、KMSへ差し替え可能にする

## 8. 未決定・要検討事項

- **公開経路**: スパイク16（TLSパススルーのSNI、PROXY protocol、Account数スケール）の結果待ち。成立しなければWebSocketに変更し、ADR-0046 Decision 6を新ADRで置き換える
- **Tenantクラスタ**の構築（Helm、3ノード、operator mode、`sync_interval`の適用単位の確認）
- **Account JWTのサイズ上限**とrevocationsの肥大（期限切れ掃除の頻度）
- **ローカルdev**: `nats-server`をoperator modeで起動する構成（既存の`deploy/dev/compose/nats/nats.conf`は認証なしのPlatform用。別のconfを足す）
- ~~FaaSトリガー連携~~: **[ADR-0110](../adr/0110-function-triggers-http-and-schedule-first-pubsub-via-dispatcher.md)で決定（2026-10-12、proposed）**。push型Subscriptionは足さず、FaaSの`function-trigger-dispatcher`が`IssueCredentials`のSUBSCRIBER user JWTでPullして配信する。PubSub側の変更は不要

## 9. リポジトリ構成への追加

```
cmd/pubsub-admin/
services/pubsub/              # gRPC、収束ループ、署名、権限テンプレート
proto/paas/pubsub/v1/pubsub.proto
db/migrations/                # pubsub_*
db/pubsubrepo/
pkg/natsaccount/              # operator/account/user JWT生成（nats-io/jwt、nkeys）
deploy/helm/nats-tenant/           # Tenantクラスタ（operator mode、resolver）
deploy/helm/pubsub/
```

## 10. 他サービスとの関係

| 相手 | 関係 |
|---|---|
| IAM | 権限・ロールの`DescribeCatalog`登録、`CheckPermission` |
| Project Service | サービス有効化、`OnProjectDeleted` |
| Audit / Notification | 送信側 |
| Traefik | 管理APIのrouter（ForwardAuth）と、データ系の公開経路（スパイク16） |
| Function（FaaS、将来） | `function-trigger-dispatcher`が通常の利用者として`IssueCredentials`を呼ぶ（[function-design.md](./function-design.md)、ADR-0110） |
| Web Console / CLI / SDK / MCP | Topics/Subscriptionsタブ、`minerva pubsub ...`、SDK、MCPツール |
