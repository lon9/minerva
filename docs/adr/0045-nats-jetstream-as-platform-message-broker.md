# ADR-0045: メッセージブローカーにNATS JetStreamを採用し、テナント向けPubSubと内部通知に用いる

**Date**: 2026-09-21
**Status**: accepted
**Deciders**: lon9, Claude

> **改訂（2026-09-21）**: 初版は監査ログの配送経路にもNATS JetStreamを採用していた。その後スケーラビリティを最優先とする指示があり、監査ログの配送経路は[ADR-0047](0047-audit-log-ingest-via-kafka.md)でApache Kafkaに変更し、さらに[ADR-0048](0048-audit-log-ingest-without-broker.md)でブローカーなしのgRPC ingestに変更した。本ADRの適用範囲は、テナント向けPubSub（ADR-0046）と低頻度の内部通知に絞る。監査ログ固有の記述（`AUDIT` Account、監査ストリームの耐久性要件）は取り下げた。
>
> **改訂（2026-09-23）**: Notification Serviceの設計に着手した結果、[ADR-0053](0053-notification-ingest-without-broker.md)により、内部通知（Notification Service）の配送経路もブローカーなしのgRPC ingest（監査ログと同型）に変更した。本ADRの適用範囲は**テナント向けPubSub（ADR-0046）専用**にさらに絞る。以下の本文中「低頻度の内部通知」「Notification Service」への言及は、この改訂前の設計判断の記録として残すが、現在の決定はADR-0053を参照すること。Platformクラスタの構築判断（Decision 5）もNotification Serviceの実装着手を理由に先送りする根拠がなくなったため、**Tenantクラスタ（PubSub Service向け）の構築判断のみが残る**。

> **追記（2026-09-29）**: [ADR-0090](0090-nats-jetstream-for-platform-state-events-and-project-state-authz.md)により、Platformクラスタを、サービス間の状態イベント（最初の用途はProject状態の認可反映）に使い始める。Decision 5の「最初の利用者が着手されるまで構築しない」条件を満たした。着手時の再確認（Jepsenの指摘の修正状況）は同ADRに記録した（nats-server#7564は2026-09-29時点でOpen）。通知・監査ログのingestは引き続きブローカーなし（ADR-0053・ADR-0048）。

## Context

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 142行目と232行目は、サービス間の非同期通知に使うメッセージブローカーを「NATS or Kafka」として未確定のままにしている。

次の力が働いている。

- プロジェクトの技術選定基準は「使用リソースを最小化し、コスパを最大化する」こと（2026-09-09）。監査ログの配送経路はブローカーを使わない（[ADR-0048](0048-audit-log-ingest-without-broker.md)）
- 将来、テナント向けのPubSubプロダクトを提供する予定がある（[ADR-0046](0046-tenant-pubsub-hybrid-exposure.md)）。ブローカーはテナント分離とクォータ制御を必要とする。NATSのAccountはこれに素直に合う
- control-plane-architecture.md 134行目のNotification Service（内部イベントのpub/sub、Webhook配信）も同じブローカーを使う見込み。想定量は低頻度

## Decision

テナント向けPubSubと低頻度の内部通知のメッセージブローカーに**NATS JetStream**を採用する。監査ログの配送経路はブローカーを使わない（[ADR-0048](0048-audit-log-ingest-without-broker.md)）。

1. **配送セマンティクス**: JetStreamのat-least-once（consumerがackするまで再配信）に、受け側の冪等処理を組み合わせる。exactly-onceは目指さない
2. **耐久性設定（耐久性が必要なストリームでは必須）**:
   - `sync_interval: always`（ackを返す前にfsyncする。デフォルトは2分間隔でackが即時に返るため、ack済みのメッセージがクラッシュで失われうる）
   - レプリカ数3（R3）
   - publisherは`PubAck`を待つ
   - `Nats-Msg-Id`にイベントのULIDを設定する（重複排除の窓は2分のみなので、受け側の冪等性の代わりにはならない）
   - consumerは受け側のDBコミット後にackする（double ack）
   - ストリームには保持上限を必ず設定する（上限なしだとディスクを使い切りサーバーごと停止する）
3. **Accountモデル**: テナント向けPubSubは1 Project = 1 NATS Accountとする。プラットフォーム内部用は専用Account（`PLATFORM`）とする。Accountには`max_file`・`max_streams`・`max_consumers`等の上限を必須で設定し、上限なしのAccountを作らない
   - **改訂（2026-12-12）**: テナント向けのAccountには、ディスク容量（`max_file`）の上限を**設定しない**。単一サーバーのNATSはAccountの上限の全量を予約するため、Project数が「サーバーの保存容量 ÷ 上限」（42GBと10GiBで4個）で止まる。ProjectごとのTopicの`max_bytes`の合計は`pubsub-admin`が検査する。NATS側の二重の防御は失われるが、テナントの資格情報はStreamを作成・変更できない。サーバーは各Streamの`max_bytes`を引き続き予約し、`max_streams`・`max_consumers`などの上限は変えない
4. **クラスタ分離**: 次の2クラスタに分ける。
   - **Platformクラスタ**: 低頻度の内部イベント（Notification Service等）。`sync_interval: always`
   - **Tenantクラスタ**: テナント向けPubSub。スループット寄りに調整し、Account上限で保護する
5. **実際の構築は、最初の利用者が着手されるまで行わない**（2026-09-21追加、レビュー指摘による）。本ADRは技術選定のみを確定させる。
   - 監査ログの配送経路は[ADR-0048](0048-audit-log-ingest-without-broker.md)でブローカーを使わないことになり、Notification ServiceとPubSub Serviceはいずれも未着手である。**現時点でNATSの利用者は1つも存在しない**
   - したがってPlatformクラスタの構築はNotification Serviceの実装開始まで、Tenantクラスタの構築はPubSub Serviceの実装開始まで、それぞれ先送りする。ClickHouse（+Keeper）が新規に加わるタイミング（ADR-0044）でもあり、利用者のいないブローカーを並行して立てるのは技術選定基準「省リソース優先」（2026-09-09）に反する
   - 着手時には、下記Risksの未確認事項（Jepsenの指摘の修正状況、`sync_interval`の適用単位、Account数のスケール上限）を**その時点の一次情報で再確認する**。本ADRのproposedはそれまで維持する
6. **内部サービスの認証・認可**: 内部イベントの経路は外部に公開しないため、IAM AuthzのCheckPermissionは使わない。サービスごとに専用のNATS認証情報を発行し、NATSのsubject単位のpermissionsで権限を絞る
7. **抽象化**: NATS固有の型をサービスのビジネスロジックへ漏らさない。それ以上の汎用抽象は、必要になるまで作らない
8. **見直しの条件**: 次のいずれかを満たした場合は、本ADRを見直す。
   - 内部通知やテナント向けPubSubに、監査ログ並みの高スループットが必要になった（この場合はKafka等への統合を検討する。監査ログの配送経路はブローカーを使わない、[ADR-0048](0048-audit-log-ingest-without-broker.md)）
   - 長期リプレイが必須要件になった
   - JetStreamの耐久性に関する未解決の指摘（下記Risks）が、構築時点でも解消されておらず要件を満たせないと判断した（Decision 5の再確認で判明した場合を含む）

## Alternatives Considered

### Alternative 1: Apache Kafka（テナント向けPubSubと内部通知にも使う）
- **Pros**: 耐久性が複製を基本に成り立つため、デフォルトのままで欠落しにくい（Kafka 3.0以降は`acks=all`と冪等producerがデフォルト）。長い本番実績。Debezium等の周辺エコシステムが豊富。監査ログの配送経路と基盤を共有でき、ブローカーが1種類で済む
- **Cons**: JVMとページキャッシュのためブローカーあたり数GB規模のメモリが必要になる（ブログ情報、オーダー感のみ）。テナント分離は、topicのprefix・ACL・クォータによる疑似実装になり、ProjectごとのクォータやAccount単位の課金計測に向かない
- **Why not**: テナント向けPubSubのマルチテナント要件にNATS Accountの方が素直に合う。監査ログの配送経路はブローカーなし（[ADR-0048](0048-audit-log-ingest-without-broker.md)）で、テナント向けPubSubのブローカーをNATSにすべきかは、PubSub Serviceの設計時に再評価する

### Alternative 2: ブローカーを入れず、gRPC同期呼び出し+送信元のtransactional outboxのみ
- **Pros**: 新規コンポーネントが不要。outboxは業務変更と同一トランザクションで記録できる
- **Cons**: 将来のPubSub基盤・Notification Serviceの土台にはならない。ブローカー選定の未確定事項が残ったままになる
- **Why not**: PubSub基盤としてブローカーはいずれ必要になる

### Alternative 3: Core NATS（JetStreamなし）
- **Pros**: 最も軽量
- **Cons**: at-most-onceで、接続していないsubscriberには届かず、再配信もない
- **Why not**: テナント向けPubSubにも内部通知にも永続性が必要

## Consequences

### Positive
- Notification Serviceと、将来のテナント向けPubSubが同じ基盤を共有できる
- NATS Accountにより、テナント分離・クォータ・利用量計測（`/accstatz`）がブローカー側の機能として得られる
- 単一バイナリのGo製で、運用とリソースの両面で軽い

### Negative
- Platform/Tenantの2クラスタ運用が必要になる（NATSは軽量なので、3ノード×2でも負荷は小さい見込み）。ただし構築は利用者が現れるまで行わない（Decision 5）ため、当面の運用コストはゼロ
- サービスごとのNATS認証情報の発行・ローテーション・保管の運用が新たに生まれる（鍵の保管方式は、control-plane-architecture.md 234行目の未確定事項と関連する）
- `sync_interval: always`により、Platformクラスタのスループットは数百msg/s程度に制限される。低頻度の内部通知には十分だが、高頻度のイベントを載せる場合は再評価が必要（Decision 8）

### Risks
- **JetStreamの耐久性**: Jepsenの[NATS 2.12.1分析](https://jepsen.io/analyses/nats-2.12.1)（2025年12月）は、デフォルトのfsync窓によるack済みメッセージの欠落を報告している。ファイル破損とsplit-brainによる欠落も報告され、当該レポートでは未解決とされている。関連issue: [nats-server#7564](https://github.com/nats-io/nats-server/issues/7564)。2026年9月時点の修正状況は未確認であり、**採用前に最新のchangelogとissueを確認すること**。緩和策は上記の耐久性設定と、必要に応じた送信元outbox
- `sync_interval`がサーバー全体設定か、ストリーム単位かは未確認。クラスタ分離の前提（内部イベントのfsyncとテナント負荷の分離）に影響するため、実装前に確認する
- Account数・JWTサイズのスケール上限は未検証。Account JWTのサイズがスケールの制約になりうるとドキュメントは述べている

## Related

- [ADR-0048](0048-audit-log-ingest-without-broker.md): 監査ログの配送経路はブローカーなしのgRPC ingest。本ADRの初版にあった監査ログ向けの採用は取り下げられ、後継のKafka（[ADR-0047](0047-audit-log-ingest-via-kafka.md)、superseded）も取り下げられた
- [ADR-0044](0044-audit-log-storage-strategy.md): 監査ログのストレージ戦略（ClickHouse）。本ADRとは独立
- [ADR-0046](0046-tenant-pubsub-hybrid-exposure.md): テナント向けPubSubの公開方式
- [ADR-0002](0002-traefik-as-edge-gateway.md): Edge Gateway。Tenantクラスタの公開経路はこの前提の例外を伴う（ADR-0046参照）
