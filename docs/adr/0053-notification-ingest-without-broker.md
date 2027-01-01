# ADR-0053: Notification Serviceのingestにブローカーを置かず、送信元のプロセス内キューからnotification-workerへgRPCで直接送る

**Date**: 2026-09-23
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 10章は、内部イベント配信のメッセージブローカーとして「NATS vs Kafka」を未決定としていた。[ADR-0045](0045-nats-jetstream-as-platform-message-broker.md)は、テナント向けPubSubと低頻度の内部通知（Notification Service）の両方にNATS JetStreamを割り当て、ただし実際の構築はNotification Serviceの実装着手まで先送りするとしていた（同ADR Decision 5）。

Notification Serviceの設計（[notification-service-design.md](../design/notification-service-design.md)）を進める過程で、このタイミングが実際に到来した。ブローカーが値打ちを出すのは主に(a)複数の独立した購読者への配信、(b)consumer停止時のバッファリング、(c)過去イベントのリプレイ、の3点だが、Notification Serviceには次の事情がある。

- 現時点で内部イベントの購読者はNotification Serviceのみであり、他に同じイベントストリームを必要とする独立した購読者は存在しない（(a)が不要）
- 通知は「今起きたことを知らせる」用途であり、厳密な再処理・リプレイ要件を持たない（(c)が不要）
- 想定イベント量は、監査ログ（[ADR-0048](0048-audit-log-ingest-without-broker.md)）と同様に「意味のあるビジネスイベント」に限られ、低頻度である

これは監査ログがADR-0047（Kafka採用）からADR-0048（ブローカーなし）へ転換した際の状況とほぼ同一である。

## Decision

Notification Serviceのイベント記録経路に**ブローカーを置かない**。送信元サービスは、共有クライアントライブラリ`pkg/platformevents`（`pkg/auditlog`と同型）のプロセス内キューから、notification-workerが公開するgRPCのingest RPCへ、バッチで直接送る。

```
送信元サービス → pkg/platformevents（バウンデッドキュー、バッチ化）
→ gRPC NotificationIngestService.PublishEvents（unaryのバッチ）
→ notification-worker（受信者解決 → Postgresへ書き込み）
```

1. **ingest RPC**: 内部専用の`NotificationIngestService.PublishEvents`（unaryのバッチ）。`cmd/notification-worker`が公開し、外部には公開しない
2. **送信元の認証**: [ADR-0050](0050-audit-log-ingest-authn-authz.md)と同じ仕組み（access tokenのローカル検証＋信頼済みシステムサービスclaim）をそのまま再利用する。新しい認証方式は作らない
3. **at-least-once + 冪等性**: exactly-onceは目指さない。イベントIDをキーに、notification-worker側で同一IDの再受信を無視することで冪等に扱う。監査ログのような3層の重複排除は不要（通知の重複表示程度の実害しかなく、`notification_events.id`のPRIMARY KEY制約で十分）
4. **バックプレッシャーと欠落**: `pkg/platformevents`のキューは上限つきで、満杯なら新規イベントをドロップする。監査ログの`outcome`優先度付きドロップのような区別は設けない（通知には「denied相当の優先度」という概念がなく、単純なドロップでよい）。ドロップ数はメトリクスに記録する
5. **検証失敗の扱い**: notification-workerはイベント単位の拒否を応答で返す（`source_service`の不一致、scopeに応じた必須フィールド欠落等の構造的検証失敗）。`event_type`は中央カタログを持たず検証しない（設計変更、2026-09-23、[notification-service-design.md](../design/notification-service-design.md) 3.3節。監査ログの`audit-writer`と同じ検証範囲に揃えた）。送信元は拒否されたイベントを再送しない
6. **見直しの条件**: 次のいずれかを満たした場合、ブローカーの追加を再検討する（[ADR-0048](0048-audit-log-ingest-without-broker.md) Decision 10と同型）。
   - Notification Service以外の独立した購読者が必要になる（例: 将来のMetering Serviceが同じイベントストリームを別目的で使いたい場合）
   - 過去イベントのリプレイが必須要件になる
   - 流入がnotification-workerの処理能力を継続的に超える規模になる

## Alternatives Considered

### Alternative 1: NATS JetStream（ADR-0045の適用範囲のまま）
- **Pros**: テナント向けPubSubと基盤を共有できる。複数購読者への配信が将来容易になる
- **Cons**: 現時点で購読者はNotification Serviceのみであり、複数購読者・リプレイという利点を活かす場面がない。Platformクラスタの構築・運用コスト（ADR-0045 Consequences）を、使われない機能のために今払うことになる
- **Why not**: YAGNI。ADR-0045 Decision 5自体が「利用者が現れるまで構築を先送りする」としていたが、実装着手のこのタイミングで再評価した結果、監査ログと同じ結論（ブローカー不要）に至った

### Alternative 2: 送信元のtransactional outbox + gRPC ingest
- **Pros**: 送信元プロセスのクラッシュ時の欠落を防げる
- **Cons**: 各サービスにoutbox対応が要り、業務DBへの書き込みが上乗せされる
- **Why not**: 通知の欠落は監査ログ以上に許容できる（「知らせ」であり証跡ではない）。この複雑さは不要

## Consequences

### Positive
- Platform NATSクラスタを構築・運用する必要がない（[ADR-0045](0045-nats-jetstream-as-platform-message-broker.md)の適用範囲はテナント向けPubSub専用に絞られる）
- 監査ログと同じ`pkg/auditlog`型のクライアントライブラリ設計をそのまま`pkg/platformevents`に転用でき、実装・運用のパターンが1つに統一される
- 送信元の認証をADR-0050の既存機構にそのまま乗せられ、新しい認証情報の発行・ローテーション運用が増えない

### Negative
- **複数の購読者に配れない**: 将来別のサービスが同じイベントストリームを必要とした場合、ブローカーの追加が要る（Decision 6）
- **リプレイができない**: notification-workerの障害後に再処理する元がない
- 送信元プロセスのクラッシュ時にキュー内にあった未送信イベント、キュー溢れによるドロップは許容する

### Risks
- 想定量は見積もりであって実測ではない。実際の量がnotification-workerの処理能力を継続的に超えれば、Decision 6の見直し条件に該当する

## Related

- [ADR-0048](0048-audit-log-ingest-without-broker.md): 監査ログの同種の決定。本ADRの構成・理由付けはこれを直接転用している
- [ADR-0045](0045-nats-jetstream-as-platform-message-broker.md): 本ADRにより、Notification Serviceへの適用は取り下げられ、テナント向けPubSub専用に改訂する
- [ADR-0050](0050-audit-log-ingest-authn-authz.md): ingestの認証・認可を本ADRでも再利用する
- [notification-service-design.md](../design/notification-service-design.md) 3章
