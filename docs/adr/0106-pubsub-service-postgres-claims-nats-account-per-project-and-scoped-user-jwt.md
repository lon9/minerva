# ADR-0106: PubSub ServiceはTopic/SubscriptionをPostgresで管理しTenantクラスタのNATSへ収束させ、データ系の認証情報はAccount署名鍵で発行する短命user JWTにする

**Date**: 2026-10-12
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0046](0046-tenant-pubsub-hybrid-exposure.md)は、テナント向けPubSubを「管理系gRPC＋データ系NATS直接接続」のハイブリッドとし、基盤を1 Project = 1 NATS Account（[ADR-0045](0045-nats-jetstream-as-platform-message-broker.md)）にすると決めた。一方で、次はPubSub Serviceの設計時に決めるとして残っている: user JWTの有効期限、署名鍵の保管、失効の運用、そしてTopic/Subscriptionの正本をどこに置くか。

既存サービスの作法は、請求・状態の正をPostgresに置き、実体化は別の層に任せる形（[ADR-0103](0103-routing-service-claims-in-postgres-realization-via-customdomain-crd.md)）。PubSubの実体はK8sリソースではなくNATSのStream/Consumerなので、CRDは使えない。

## Decision

1. **正本はPostgres**: `pubsub_topics`と`pubsub_subscriptions`（とProjectごとのAccount行）を正とする。NATSの状態は派生物で、いつでもPostgresから再構築できる。
2. **実体化は`pubsub-admin`内の収束ループ**: DBの行をTenantクラスタへ冪等に適用する（Account JWTのpush、Stream、durable Consumerの作成・更新・削除）。別プロセスのcontrollerは作らない（Tenantクラスタは1つで、K8s APIを介さないため）。
3. **リソースの写像**:
   - `Topic` = そのAccount内の1つのStream（subject = `t.<topic_name>`、Limits保持、保持期間・最大サイズ・最大メッセージサイズに上限）
   - `Subscription` = そのStreamのdurable pull Consumer（ack明示、`max_deliver`・`ack_wait`・DLQ用の`max_deliver`超過アドバイザリ購読を設定可能）
   - 1 Topicに複数Subscriptionを持てる（fan-out）。同一Subscriptionへの複数consumerは競合消費（ワークキュー）になる
4. **Account**: Project単位で`pubsub-admin`が遅延作成（最初のTopic作成時）し、`max_mem`・`max_streams`・`max_consumers`・接続数・payload上限を必ず設定する（`max_file`は2026-12-12から設定しない。[ADR-0045](0045-nats-jetstream-as-platform-message-broker.md)の改訂。ディスク容量は`pubsub-admin`が検査する）。Account上限は全Project共通の静的値（`pubsub-admin`のenv）から導き、Topic数・Subscription数の上限（`max_streams`/`max_consumers`と同じ値）と揃える。`project_quotas`（[ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)）はワークロードクラスタの容量予約でありTopic数上限とは性質が違うため使わない。Projectごとに上限を変える要件（プラン・課金）が生じるまでper-Projectの設定は持たず、`QuotaProvider`/`LimitsProvider`の実装差し替えで対応する。operator modeの`nats-resolver`（full）でAccount JWTを管理する。
5. **データ系の認証情報**: `IssueCredentials`はIAM Authzの`CheckPermission`の後に、クライアントが生成したNKey公開鍵を受け取り、**Accountのscoped signing key**で署名したuser JWTを返す。
   - 権限は`role`（`PUBLISHER`/`SUBSCRIBER`）と対象Topic/Subscriptionで決まる最小のsubject集合。JetStream APIのsubjectも対象リソースに限定する（`$JS.API.CONSUMER.MSG.NEXT.<stream>.<consumer>`等）。`PUBLISHER`はpublishのみ、`SUBSCRIBER`は対象Subscriptionのpull/ackのみ
   - 有効期間は既定1時間、最大24時間。クライアントは期限前に再発行する。この値で確定（スパイク16で否定する結果は出なかった）
   - 接続数・データ量の上限はAccount側で効かせる（user JWTでは信用しない）
6. **失効**: 短命であることを主とする。即時失効が要る場合（Topic/Subscription削除、Project停止、Operatorの強制遮断）は、Account JWTのrevocationsに`(user nkey, 時刻)`を追加してpushする。Project削除はAccountごと削除する。
7. **署名鍵の保管**: Operator鍵とAccount signing keyは、`Signer`インターフェースの背後に置き、初期実装はK8s Secret（監査ログのアーカイブ署名鍵と同じ方針、ADR-0046 Decision 8の第一候補）。Account signing keyはProjectごとに`pubsub-admin`が生成し、同じ`Signer`の背後で保持する。将来のKMSサービスへ差し替え可能にする。
8. **ID/名前**: Topic名は`[a-z0-9-]{1,63}`、Project内で一意。subjectへの埋め込み前に検証する（NATSのワイルドカード・区切り文字の混入を防ぐ）。
9. **サービス有効化**: `OPT_IN`、`handles_project_deletion: true`（[ADR-0075](0075-service-lifecycle-declaration-in-service-operator-contract.md)、[ADR-0100](0100-service-enablement-masks-effective-permissions-with-distinct-deny-reason.md)）。`depends_on`は無し。
10. **利用量**: NATSの`$SYS`/`/accstatz`を`pubsub-admin`がメトリクス（Account別の保持バイト数・メッセージ数・接続数）として公開する。Meteringの専用サービスは作らない（[ADR-0087](0087-supply-chain-scan-sbom-and-usage-signals-without-metering-service.md)）。
11. **公開経路**は本ADRで確定しない。[スパイク16](../spikes/application-execution-spike-plan.md)の結果で、ADR-0046 Decision 6（TLSパススルーのSNI、またはWebSocket）を確定する。

## Alternatives Considered

### Alternative 1: NATSの状態を正本にする（DBを持たない）
- **Pros**: 二重管理が無い
- **Cons**: 一覧・ページング・認可の紐付け・削除カスケード・監査の整合を、NATSのAPIで賄うことになる。再構築もできない
- **Why not**: 既存サービスの作法（正はPostgres）から外れ、運用で詰む

### Alternative 2: K8s CRD（Topic/Subscription）＋controller
- **Pros**: Orchestrator・Routingと同じ型。reconcileの基盤がある
- **Cons**: 実体はK8sではなくNATS。CRDがetcdに載る分のコストが増え、Tenantクラスタのapiserverへの依存が加わる
- **Why not**: 収束ループで足りる

### Alternative 3: user JWTをサービスが全リクエストで中継（ADR-0046のB案）
- **Why not**: ADR-0046で却下済み（省リソース）

## Consequences

### Positive
- 管理系は既存パターン（IAM Authz、監査、通知、クォータ、削除カスケード）にそのまま載る
- データ系は最短経路で、サービスはメッセージを見ない
- NATS側が壊れてもPostgresから再構築できる

### Negative
- 収束ループという新しい常駐ロジックを持つ（冪等性とドリフト検出が必要）
- 失効は即時でなく、短命JWTの有効期限またはrevocation pushに依存する
- 署名鍵がK8s Secretにある間は、`pubsub-admin`の侵害＝全Accountの権限偽造になる

### Risks
- Account数・Account JWTサイズのスケール上限は未検証（スパイク16(c)）
- JetStreamの耐久性（ADR-0045 Risks）はテナントSLAに直結する。Tenantクラスタ構築時に最新状況を確認する
- scoped signing keyの権限テンプレートの書き違いで、他Topicへの越境が起きうる。権限生成は純関数にして、越境しないことをテーブルテストで固定する

## Related

- [ADR-0045](0045-nats-jetstream-as-platform-message-broker.md), [ADR-0046](0046-tenant-pubsub-hybrid-exposure.md), [ADR-0090](0090-nats-jetstream-for-platform-state-events-and-project-state-authz.md)
- [ADR-0103](0103-routing-service-claims-in-postgres-realization-via-customdomain-crd.md): 正をPostgresに置く作法の先行例
- [pubsub-service-design.md](../design/pubsub-service-design.md)
