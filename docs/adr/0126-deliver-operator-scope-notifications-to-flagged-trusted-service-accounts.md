# ADR-0126: OPERATORスコープの通知を、受信を明示した信頼済みServiceAccountにも配信する

**Date**: 2026-10-24
**Status**: accepted
**Amends**: `docs/design/notification-service-design.md` 4.3節（OPERATORスコープの受信者）
**Deciders**: lon9, Claude

## Context

OPERATORスコープの通知は、`IamPlatformAdminService.ListOperators`が返す`user_ids`、つまり`platform_operators`に載った**人間のOperatorだけ**に配信される（設計書4.3節。ServiceAccountをOperatorにする仕組みがなく、自動化用SA対応が必要になった場合はIAM側の別ADRとして切り出す、と書かれていた）。

[ADR-0125](0125-platform-automation-via-trusted-system-service-on-operator-rpcs.md)で、プラットフォーム運用を信頼済みシステムサービス（ServiceAccount）で自動化できるようにした。次に、**イベント駆動**で、その自動化が通知を受けて処理を実行するシナリオを成立させたい。ポーリングでは、遅延が出る。ADR-0125により、信頼済みSAは自分宛ての通知を`ListNotifications`・`WatchNotifications`（リアルタイムのサーバーストリーム）・`MarkAsRead`で読めるが、OPERATORスコープの通知は宛先に入らないため、そもそも届かない。

信頼済みシステムサービスには、`notification-worker`や`audit-writer`などの内部サービス自身も含まれる。これらは通知箱を開く主体ではないので、全員に配信すると読まれない行だけが溜まる。

## Decision

1. 信頼済みレジストリ（`trusted_system_services`）に`receives_operator_notifications BOOLEAN NOT NULL DEFAULT false`を追加する。trueのSAには、OPERATORスコープの通知が、人間のOperatorと同じ規則で配信される。既定は配信しない。
2. 人間のOperatorだけが`IamPlatformAdminService.SetOperatorNotificationRecipient(service_account_id, receives)`でこのフラグを切り替える。自動化用SAが自分自身を受信者にできないようにするため、ADR-0125の緩和の対象にしない（`RegisterTrustedSystemService`等と同じく、人間のOperator専用）。登録されていないSAはNOT_FOUND。冪等。監査ログに記録する。
3. フラグは`Register`の引数にはしない。再登録（upsert）でフラグが消えず、`Register`の呼び出し元（約30箇所）にも波及しない。
4. `RecipientResolver.ResolveOperator`は、`ListOperators`の結果に、`ListTrustedSystemServices`でフラグがtrueのSAを加えて返す。新しい一覧RPCは作らない。`notification-worker`は信頼済みなので、ADR-0125で開いた`ListTrustedSystemServices`をそのまま呼べる。
5. SDK（`platformadmin.SetOperatorNotificationRecipient`）と、`minerva-operator trusted-system-services notification-recipient --service-account <id> [--disable]`、およびlistの`OPERATOR_NOTIFICATIONS`列を追加する。

## Alternatives Considered

### Alternative 1: 信頼済みSAすべてに配信する
- **Pros**: 設定が要らない
- **Cons**: `notification-worker`や`audit-writer`などの内部サービスの数だけ、読まれない通知行が増える
- **Why not**: 受信を明示した主体にだけ配信する方が、無駄がなく意図も明確

### Alternative 2: `RegisterTrustedSystemService`のリクエストにフラグを足す
- **Pros**: 登録と同時に設定できる
- **Cons**: リポジトリ・サービス・フェイクの`Register`の引数が増え、約30箇所に波及する。後からフラグだけを変えるにも、他の属性を渡し直す再登録が要る
- **Why not**: フラグだけを切り替える専用RPCの方が小さく、独立して監査できる

### Alternative 3: ServiceAccountを`platform_operators`に載せる
- **Pros**: `ListOperators`の結果にそのまま入る
- **Cons**: `platform_operators`は`users`を参照する人間の台帳で、ServiceAccountを混ぜるとOperatorの意味とOperator Consoleの一覧が崩れる（ADR-0125 Alternative 1と同じ）
- **Why not**: 影響範囲が広い

## Consequences

### Positive
- 自動化用SAが、`WatchNotifications`で、人間のOperatorと同じOPERATORスコープのイベントをリアルタイムに受けて処理を実行できる。
- 内部サービスには通知行が増えない。受信者の切り替えは人間のOperatorだけが行い、監査ログに残る。

### Negative
- OPERATORスコープのイベントごとに、`notification-worker`からIAMへ、`ListTrustedSystemServices`のページ走査が1回増える（`ListOperators`に加えて）。OPERATORスコープのイベントは低頻度の前提だが、負荷計測はしていない。
- 通知の`event_type`は「表示用の自由文字列」で、workerは値を検証しない（設計書3.3節）。自動化が通知で処理を分岐させるときの契約（どの`source_service`と`event_type`を処理するか）は、送信元と受信側の取り決めに留まる。機械可読なイベントキーは、この変更の範囲外。`SendNotification`で人間が書いた自由文では分岐しないこと。
- 信頼済みSAは、自分宛てのOPERATORスコープ通知を読めるため、そこに含まれる`payload`が見える。受信者の追加は人間のOperatorの判断になる。

## References
- 実装: `services/notification/fanout.go`、`services/iam/admin/connect_platform_trusted_system_service.go`、`db/repo/trusted_system_service_repository.go`、`db/migrations/000018_*`
- テスト: `services/notification/fanout_test.go`、`services/iam/admin/connect_platform_notification_recipient_test.go`、`db/repo/trusted_system_service_repository_test.go`
