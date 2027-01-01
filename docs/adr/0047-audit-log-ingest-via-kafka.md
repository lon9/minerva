# ADR-0047: 監査ログの配送経路にApache Kafkaを採用する

**Date**: 2026-09-21
**Status**: superseded by [ADR-0048](0048-audit-log-ingest-without-broker.md)
**Deciders**: lon9, Claude

> **取り下げ（2026-09-21）**: 「Kafkaは重いので避けたい」という指示を受けて想定量と要件を検討し直し、[ADR-0048](0048-audit-log-ingest-without-broker.md)でブローカーなしのgRPC ingestに変更した。本ADRの構成・topic設計・耐久性設定の分析は、ADR-0048の見直しの条件（10万イベント/s級、欠落不許容、複数の購読者）を満たしてKafkaを追加する場合の参照として残す。

## Context

[ADR-0045](0045-nats-jetstream-as-platform-message-broker.md)（proposed、2026-09-21）は、監査ログの配送経路にNATS JetStreamを採用していた。根拠は、省リソース優先の技術選定基準（2026-09-09）と、監査ログの想定量が低いことだった。

2026-09-21、**スケーラビリティを最優先とする**旨の指示があり、[ADR-0044](0044-audit-log-storage-strategy.md)のホット層をClickHouseに改訂した。この前提で、ADR-0045自身が記録している次の制約が、監査ログの配送経路としては許容できなくなった。

- ADR-0045のNegativeは、監査用の耐久性設定（`sync_interval: always`）でPlatformクラスタのスループットが**数百msg/s程度に制限される**と述べている。ClickHouseを主ストアにする前提と噛み合わない
- ADR-0045のRisksは、Jepsenの[NATS 2.12.1分析](https://jepsen.io/analyses/nats-2.12.1)（2025年12月）が報告したack済みメッセージの欠落、ファイル破損、split-brainが未解決であること、および`sync_interval`がサーバー全体設定かストリーム単位かが未確認であることを挙げている。スケールを優先する監査ログの土台としては不確実性が大きい
- 1ストリームのスループット上限に達した場合の水平拡張の手段が、NATSではストリームの分割（subject設計の変更）になり、Kafkaのパーティション追加に比べて受け側の並列化が難しい

NATSを選ぶ理由だったテナント向けPubSubのマルチテナント要件（Account）は、監査ログの配送経路とは独立した問題であり、[ADR-0046](0046-tenant-pubsub-hybrid-exposure.md)が扱う。

## Decision

監査ログの配送経路に**Apache Kafka**を採用する。NATS JetStreamは監査ログには使わない（ADR-0045は、NATSの適用範囲をテナント向けPubSubと低頻度の内部通知に絞る形で改訂する）。

1. **Kafka構成**: KRaftモード（ZooKeeperなし）、ブローカー3台以上、レプリケーション係数3、`min.insync.replicas=2`
2. **topic設計**: `audit.events.<source_service>`（送信元サービスごとに1 topic）。各サービスのKafkaクライアント認証情報（SASL/SCRAMまたはmTLS）には、自分のtopicへの`WRITE`のみを許可するACLを付与する。writerには`audit.events.`のprefixに対する`READ`とconsumer groupのACLを付与する。送信元の詐称は、Kafkaにはメッセージ単位の認証主体がないため、**topicとACLで構造的に防ぐ**（NATSのsubject権限と同じ役割）
3. **メッセージキー**: イベントのULIDを使う。`project_id`は使わない（巨大テナントによるパーティションの偏りを避ける。[ADR-0044](0044-audit-log-storage-strategy.md)の制約6）。パーティション間の順序は保証しない（監査ログに厳密な順序保証は不要で、クエリ時に`occurred_at`とULIDで並べる）
4. **producer**: 冪等producer（`enable.idempotence=true`）、`acks=all`。書き込みはバッチ化する。各サービスはKafkaを直接叩かず、共有クライアントライブラリ`pkg/auditlog`経由で送る。`pkg/auditlog`はバウンデッドキュー+バックグラウンドpublishで、ビジネスロジックのクリティカルパスをブロックしない（[audit-log-design.md](../design/audit-log-design.md) 6章）。Kafka固有の型は`pkg/auditlog`の内側に閉じる
5. **consumer（writer）**: consumer group（`audit-writer`）で並列化する。writerのレプリカ数はパーティション数を上限にスケールする。オフセットは**ClickHouseへのバッチ書き込みが成功した後に**手動でコミットする。バッチのdedup tokenは`(topic, partition, 先頭offset, 末尾offset)`から導出する（ADR-0044の冪等性(a)）
6. **at-least-once + 3層の冪等性**: exactly-onceは目指さない。リバランスや再試行による重複は、ADR-0044の3層（挿入ブロックの重複排除、`ReplacingMergeTree`、読み取り時の`LIMIT 1 BY id`）で無害化する
7. **topicの保持期間**: 時間ベース（暫定7日）のリプレイ用バッファとし、監査ログの正本にはしない（正本はClickHouseとアーカイブ）。writerが保持期間を超えて停止すると欠落するため、consumer lagをアラートにする
8. **検証失敗の扱い**: Kafkaには`Term`相当がないため、検証失敗（topicと`source_service`の不一致、許可外の`action`プレフィックス、必須フィールド欠落）は、専用のdead-letter topic（`audit.events.dead-letter`）へ移し、メトリクスに記録する。黙って捨てない
9. **Goクライアント**: 候補は`franz-go`（記憶ではBSD-3-Clause）。採用前にライセンスと保守状況を一次情報で確認する。`pkg/auditlog`が窓口になるため、後から差し替えられる

## Alternatives Considered

### Alternative 1: NATS JetStreamを監査ログにも使う（ADR-0045の初版）
- **Pros**: 単一バイナリで軽量。テナント向けPubSubと基盤を共有でき、ブローカーが1種類で済む
- **Cons**: 上記Contextの3点（耐久性設定で数百msg/sに制限、Jepsenの未解決の指摘、水平拡張の手段が弱い）
- **Why not**: スケーラビリティを最優先とする前提では、監査ログの配送経路として上限が先に来る。ブローカーが2種類になる運用コストは、明示的に受け入れる（Consequences参照）

### Alternative 2: Redpanda
- **Pros**: Kafka互換で、ZooKeeperもJVMも要らない単一バイナリ。運用が軽い
- **Cons**: ライセンスがBSL（ソース公開型でOSSではない）のはずで、本プロジェクトの「非コピーレフトのOSSライセンスで公開する」方針（2026-09-21確認）と合わない可能性が高い（記憶に基づく。採用を再検討する場合は一次情報で確認する）
- **Why not**: ライセンスの懸念。Kafka互換なので、`pkg/auditlog`の背後で差し替えられる余地は残る

### Alternative 3: Apache Pulsar
- **Pros**: Apache 2.0。テナント・namespaceがネイティブなマルチテナンシーを持つ。ストレージと計算が分離している
- **Cons**: BookKeeperとメタデータストアの運用が要り、Kafka（KRaft）より構成要素が多い。Go・Kafka互換エコシステムの厚みはKafkaに劣る
- **Why not**: 監査ログの配送だけを見ると運用が重い。ネイティブなマルチテナンシーはテナント向けPubSubの観点では魅力だが、本ADRの対象外。ADR-0046の見直し時に別途評価する

### Alternative 4: 各サービスからClickHouseへ直接書き込む（ブローカーなし）
- **Pros**: 構成要素が減る。ClickHouseの`async_insert`でバッチ化できる
- **Cons**: 全サービスがClickHouseの接続情報を持ち、書き込み経路が業務のクリティカルパスに乗る。送信元の詐称を構造的に防げない（ClickHouseの認証主体は接続ユーザーで、サービス単位の`project_id`検証を強制できない）。ClickHouseの一時障害が業務サービスに波及する。バックプレッシャーの吸収層がない
- **Why not**: 書き込みの緩衝・検証・再試行を担うwriterサービスとブローカーが、スケールと可用性の両面で必要

### Alternative 5: 送信元サービスのtransactional outboxのみ
- **Pros**: 業務変更と同一トランザクションで記録でき、欠落防止として最も強い
- **Cons**: outboxからの取り出し先（ブローカーまたはDB）が別に要る。単独では配送経路にならない
- **Why not**: 配送経路としては不足。配送保証を強化する必要が生じた時点で、Kafkaと組み合わせる補強手段として残す（[audit-log-design.md](../design/audit-log-design.md) 6章・7章）

## Consequences

### Positive
- 配送の並列度が、topicごとのパーティション数とwriterレプリカ数で水平に伸びる。パーティションは後から増やせる
- 耐久性が複製（RF=3、`min.insync.replicas=2`、`acks=all`）を基本に成り立つ。NATSの`sync_interval`のような、fsyncの窓に依存する設定の落とし穴がない
- Kafka互換のエコシステムと、長い本番実績を使える
- topicの保持期間内であれば、writerの障害後に再処理（リプレイ）できる

### Negative
- **ブローカーが2種類になる**: 監査ログはKafka、テナント向けPubSub・内部通知はNATS（ADR-0045/0046）。運用対象・監視・認証情報の払い出しが2系統になる。省リソース優先の基準とは、スケーラビリティを優先することで明示的にトレードオフする
- Kafkaはブローカーあたりのメモリ・ディスクの負荷がNATSより重い（ADR-0045が引用していたブログ情報ではブローカーあたり数GB規模。オーダー感のみで未検証）
- サービスごとにtopicとACLを管理する必要がある。サービスが増えるたびにtopicとACLを追加する運用が生じる
- サービスごとのKafka認証情報の発行・ローテーション・保管の運用が新たに生まれる（鍵の保管方式はcontrol-plane-architecture.md 234行目の未確定事項と関連する）

### Risks
- **topic数の増加**: 送信元サービスごとに1 topicなので、サービス数に比例して増える。数十規模なら問題にならない見込みだが、上限は未検証
- **リバランス時の重複**: at-least-onceの再配信は、ADR-0044の3層で吸収する前提。ベンチマークで重複率と読み取りコストを確認する
- **writer停止がtopicの保持期間を超えた場合の欠落**: consumer lagのアラートと、保持期間の設定で緩和する。保持期間の妥当な値は未検証
- 送信元プロセスのクラッシュ時にキュー内にあった未送信イベント、キュー溢れによるドロップ（audit-log-design.md 6章の「残る欠落経路」(a)(b)）は、ブローカーをKafkaに変えても残る

### 実装着手前の検証項目（一次情報で確認する。以下は記憶に基づく）
- Kafka（KRaftモード）の現行バージョンでの本番利用の成熟度、Apache 2.0ライセンス
- `franz-go`のライセンスと保守状況、および`(topic, partition, offset)`からのバッチ境界の決定的な再現方法
- prefix ACLによる`audit.events.*`のREAD権限の付与方法
- topic数の実用上の上限と、パーティション追加が既存consumerのオフセット管理に与える影響

## Related

- [ADR-0044](0044-audit-log-storage-strategy.md): 監査ログのストレージ戦略。writerのバッチ境界と冪等トークンは本ADRと連動する
- [ADR-0045](0045-nats-jetstream-as-platform-message-broker.md): NATS JetStreamの採用。本ADRにより、監査ログの配送経路としての採用は取り下げられ、適用範囲がテナント向けPubSubと内部通知に絞られる
- [ADR-0046](0046-tenant-pubsub-hybrid-exposure.md): テナント向けPubSubの公開方式。NATSを前提にしており、本ADRの影響を受けない
