# ADR-0115: PubSubのメッセージ確認用にPublishMessage・PeekMessages RPCを管理APIへ加える

**Date**: 2026-10-17
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0046](0046-tenant-pubsub-hybrid-exposure.md)はデータ系（publish/consume）をNATS直接接続とし、管理APIにはメッセージを扱うRPCを置かなかった。そのためWeb Consoleでは、TopicにメッセージがあるかSubscriptionが受け取れるかを確認できない。確認するには認証情報（NKey鍵ペアが要る）を発行してNATSクライアントを用意する必要があり、疎通確認としては重い。

## Decision

データ系の正はNATS直接接続のまま、疎通確認専用に2つのRPCを管理APIへ加える。

1. `PublishMessage`: ACTIVEなTopicへ1件送り、streamのシーケンスを返す。ペイロードはTopicの`max_msg_bytes`以下、ヘッダは16個まで、`Nats-`始まりの名前は予約済みで拒否する
2. `PeekMessages`: Topicの保持メッセージをシーケンス指定で読む。**消費しない**。一時的なordered consumerで読むため、どのSubscriptionのdelivered/ack状態も動かない。`subscription_id`を渡し`start_sequence`を省くと、そのSubscriptionのack済み位置の次から読み、未処理分が見える
3. 権限は新設の`pubsub.message.publish`と`pubsub.message.peek`。どちらもwriter tier（メッセージ本文はテナントデータで、読む権限もreaderには含めない）。`seed-iam-permissions`の再実行が要る
4. `PublishMessage`は監査ログに記録する（`pubsub.message.publish`、メタデータはシーケンスのみ）。ペイロードは監査ログに入れない。`PeekMessages`は記録しない（他の読み取りRPCと同じ扱い）
5. 1回のpeekは最大100件。大量取得や継続的な購読はこのRPCの目的ではなく、NATS直接接続を使う

## Alternatives Considered

### Alternative 1: Consoleで認証情報を発行してブラウザからNATS（WebSocket）へ直接つなぐ
- **Pros**: データ系の経路が一本のまま
- **Cons**: ブラウザでNKeyを生成して公開鍵登録、NATSのWebSocket公開経路が必要。疎通確認のために得られるものに対して重い
- **Why not**: 経路の公開とNKeyの扱いをConsoleに持ち込むコストが見合わない

### Alternative 2: Subscriptionの実Consumerからfetchして返す（Pull）
- **Pros**: 実際の配信を見られる
- **Cons**: 取得するとdeliveredが進み、ack待ちの間は本物のコンシューマから見えなくなる。ackまで代行すると本番のメッセージを消費してしまう
- **Why not**: 確認が本番の挙動を変えてはならない。ack位置からの読み取り専用peekで「未処理分」は十分に見える

## Consequences

### Positive
- 認証情報なしでTopicの疎通とSubscriptionの未処理分をConsole・CLI・MCPから確認できる
- peekは読み取り専用で、本番のコンシューマに影響しない

### Negative
- ADR-0046の「管理系はメッセージを扱わない」原則に例外ができる。本文が管理APIを通るため、権限と監査（publishのみ）で守る
- peekは終端に達すると`peekMaxWait`（1秒）待つ。大きな読み取りには向かない
