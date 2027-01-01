# ADR-0110: Functionのトリガーは HTTP と スケジュールをv1とし、PubSubは専用ディスパッチャで後続フェーズにする

**Date**: 2026-10-12
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[pubsub-service-design.md](../design/pubsub-service-design.md)は、push型Subscription（HTTP配信）を「FaaSのトリガー連携で必要になったら足す」としてスコープ外にし、FaaS設計と同時に決めるとした。PubSubのデータ系は、テナントのNATSクライアントがuser JWTでNATSへ直接接続する方式（[ADR-0046](0046-tenant-pubsub-hybrid-exposure.md)・[ADR-0106](0106-pubsub-service-postgres-claims-nats-account-per-project-and-scoped-user-jwt.md)）で、Subscriptionはdurable pull Consumer。Functionはscale-to-zeroで常駐しないため、自分でpullし続けられない。トリガーの種類は次の3つが考えられる。

1. HTTPリクエスト（既定ホスト名）
2. スケジュール（cron）
3. PubSubのメッセージ

## Decision

### 1. v1: HTTP とスケジュール

- **HTTP**: [ADR-0109](0109-function-model-immutable-versions-http-contract-and-limits.md)の既定ホスト名。トリガーとしての追加設定は要らない
- **スケジュール**: `Function.spec.schedules[]`（`name`・5フィールドのcron式（UTC）・`method`・`path`・`body`（最大数KB）・`headers`）。`FunctionReconciler`が、スケジュールごとにK8sの`CronJob`を生成する。Podは小さな呼び出し専用のバイナリ（`cmd/function-invoker`）で、Knativeのクラスタ内URL（`<name>.<namespace>.svc`）へHTTPを1回送り、2xxなら成功、それ以外は失敗とする。cronの評価は自前で行わず、[ADR-0085](0085-worker-application-kind-and-job-crd-on-native-batch.md)のJobと同じくK8sネイティブに任せる（`concurrencyPolicy: Forbid`、`startingDeadlineSeconds`は有限値、履歴は各10件）。最短の間隔は1分。呼び出しPodもgVisor・PSS・Quotaに従い、`paas.dev/workload-kind=function-schedule`のログを残す。上限はFunctionあたり10件

### 2. 後続: PubSubトリガーは専用のディスパッチャ

PubSub Serviceにpush型Subscriptionを足さず、FaaS側に**`function-trigger-dispatcher`**を置く（Phase 10。本ADRでは方針のみ決める）。

- `Function.spec.triggers[]`に`{type: pubsub, topic, subscription, batchSize}`を持たせる。ディスパッチャは、対応するdurable pull ConsumerからPullし、Functionへ CloudEvents（binary mode）のHTTPで配信して、2xxでAck、それ以外でNak（再配信は`max_deliver`・`ack_wait`に従う）とする
- ディスパッチャは**Project単位のuser JWT**（`SUBSCRIBER`ロール、短命）を`pubsub-admin`の`IssueCredentials`から取得して使う。つまり、ディスパッチャはPubSubの利用者の一人として振る舞い、PubSub Serviceに特権の経路を作らない。呼び出すのはFunctionの公開エンドポイントではなく、クラスタ内URL
- ディスパッチャが落ちている間はメッセージがConsumerに溜まるだけで、Function側のscale-to-zeroとは独立に回復できる。0のFunctionへの配信は、Knativeのactivatorが保持して起動する
- 配置はワークロードクラスタ。NATS（Tenantクラスタ）への接続はPubSubの公開経路を使う。多数のFunction・Projectを少数のディスパッチャで捌くための分割（シャーディング）と、1メッセージあたりの呼び出しコストの上限は、PubSubの実装が安定してから実測で決める

## Alternatives Considered

### Alternative 1: PubSub Serviceにpush型Subscriptionを足す
- **Pros**: FaaS以外の購読者（外部のwebhook）にも使える
- **Cons**: PubSub Serviceが、テナント指定のURLへの送信（SSRF対策・再試行・バックオフ・署名）という新しい責務を持つ。NATSへ到達する新しい経路が`pubsub-admin`側に増える
- **Why not**: v1の利用者はFunctionだけで、宛先がクラスタ内のFunctionに限られるなら、SSRFを避けられるディスパッチャの方が単純

### Alternative 2: Knative Eventingを入れる
- **Pros**: Broker・Triggerの仕組みが揃っている
- **Cons**: 別のコントロールプレーンとメッセージ基盤（Channel/Broker）を持ち込み、すでにあるNATS JetStreamと二重になる。省リソース方針に反する（[ADR-0064](0064-faas-as-separate-function-crd-caas-first.md)も同様）
- **Why not**: PubSub（NATS）が既にイベント基盤である

### Alternative 3: スケジュールにKnativeのPingSource
- **Pros**: 追加のコードが要らない
- **Cons**: Knative Eventingが前提になる
- **Why not**: 上記と同じ

## Consequences

### Positive
- v1の範囲を、既存のK8sネイティブ機能（CronJob）だけで実現できる
- PubSub Serviceの責務とセキュリティ境界を変えずにトリガー連携を足せる

### Negative
- ディスパッチャという常駐コンポーネントがPhase 10で増える
- スケジュールの実行ごとにPodを起こすため、1分間隔ではコールドスタートと起動コストが毎回かかる

### Risks
- 配信の保証は「少なくとも1回」で、Functionは冪等である必要がある。ドキュメントで明示する
- ディスパッチャのuser JWTの更新と、Project単位のNATS接続数の上限（Accountの`conn`）に当たる場合は、接続の共有方式を見直す

## Related

- [ADR-0106](0106-pubsub-service-postgres-claims-nats-account-per-project-and-scoped-user-jwt.md)・[ADR-0085](0085-worker-application-kind-and-job-crd-on-native-batch.md)・[ADR-0109](0109-function-model-immutable-versions-http-contract-and-limits.md)
- [pubsub-service-design.md](../design/pubsub-service-design.md)・[function-design.md](../design/function-design.md)
