# ADR-0056: Operatorが手動で通知を送信できる`SendNotification`を追加し、Notification Serviceは自分自身のsource serviceとして`notification.notifications.receive`を新規登録する

**Date**: 2026-09-24
**Status**: accepted
**Deciders**: lon9, Claude

## Context

Notification Service（全フェーズ完了済み）は、これまで「サービス」がイベントを発行する経路（`NotificationIngestService.PublishEvents`、信頼済みシステムサービス認証のみ）と、Operator/テナントが自分宛ての通知を「照会」する経路（`NotificationPlatformAdminService`/`NotificationService`）しか持っておらず、人間のOperatorが通知を作成して送信する経路が存在しなかった。ユーザーからOperator Consoleにこの機能が欲しいと依頼があった。

この機能追加は2つの既存の設計原則と接触する:

1. [ADR-0053](0053-notification-ingest-without-broker.md)は「notification-workerだけがnotification_eventsに書き込む」という前提を置いている。当初案は`cmd/notification-admin`プロセス内でstore/fan-outロジックを直接再利用する案だったが、これはこの前提を崩し、IAM Admin/IAM Platform Admin/authzへのdial一式を`notification-worker`と重複して持たせることになる。
2. [ADR-0054](0054-notification-scope-and-permission-gated-fanout.md)のPROJECTスコープfan-outは、送信元サービスごとの`<sourceService>.notifications.receive`という専用permission_keyでフィルタする設計になっている。Notification Serviceは今まで一度もこのpermission_keyを自分自身のために登録したことがなかった（`ServiceOperatorServer.DescribeCatalog`は意図的に`Unimplemented`のまま——「各"送信元"サービスが自分のキーを登録する」という設計だった）。Operator発のPROJECTスコープ通知を実現するには、Notification Service自身が"送信元"になる必要がある。

## Decision

1. `NotificationPlatformAdminService`に`SendNotification`RPCを追加する。ガードは既存の3つの読み取り系RPCと同じ`requireOperator`（[ADR-0049](0049-platform-status-via-access-token-claims.md)）とし、追加のIAM権限ゲートは設けない。
2. ワイヤーフォーマットは特別扱いしない: Operatorが入力したメッセージはそのまま`event_type`になる（他の送信元サービスのイベントと同じ扱い。`notification.proto`の`event_type`は元々「表示用の自由文字列」であり、`payload`は使わず空のままにする）。ベル側の表示ロジックは一切変更しない。
3. 書き込み経路は`notification-worker`のingestを経由する: `cmd/notification-admin`が`pkg/platformevents`（他の送信元サービスと全く同じ機構）で`notification-worker`のingest gRPCに直接publishする。`services/notification.PlatformServer`は`platformevents.Client`が満たす`Record`＋`Flush`だけの小さな`EventSender`インターフェースに依存し、`Flush`でnotification-workerの応答を待ってからOperatorに同期的な成否を返す。これにより、PROJECT/OPERATORスコープのfan-out（IAM Admin/IAM Platform Admin/authzの呼び出し）は完全に`notification-worker`側の既存配線に任せられ、`notification-admin`側に重複配線が不要になる。
4. 新規の信頼済みServiceAccountは作らない: `notification-worker`がfan-out呼び出し用にすでに持っている信頼済みServiceAccount（Hydraクライアント認証情報）を、`notification-admin`のpublish用にも共用する。同じクライアントで別のaudience（`platformevents.IngestAudience`）のトークンを要求するだけで済む。admin/workerは元々「スケーリングのために分割された1つの論理サービス」であり、2つの別々に信頼されたサービスではない。
5. Notification Serviceは自分自身の新規permission_key`notification.notifications.receive`（tier=reader）を登録する（`services/notification/permissions.go`、`ServiceOperatorServer.DescribeCatalog`実装）。tier=readerにすることで、プロジェクトのRoleBindingを持つメンバーは全員自動的に受信対象になり、プロジェクトごとの個別付与は不要になる。

## Alternatives Considered

### Alternative 1: `cmd/notification-admin`内でIngestServerのstore/fan-outロジックを直接再利用する
- **Pros**: `notification-worker`への追加のネットワークホップが不要
- **Cons**: 「notification-workerだけがnotification_eventsに書き込む」というADR-0053の前提を崩す。IAM Admin/IAM Platform Admin/authzへのdial一式を`notification-admin`と`notification-worker`の両方に重複して持たせることになり、設定・障害点が倍増する
- **Why not**: ユーザーからの指摘の通り、既存の`pkg/platformevents`パブリッシャー機構をそのまま再利用する方が実装量が少なく、設計原則とも整合する

### Alternative 2: 送信権限をIAM permission_keyで細分化する（is_operator claimだけでなく）
- **Pros**: 運用者の中でも送信可能な人をより絞れる
- **Cons**: 新しいpermission_key・IAM側のシード作業が増え、設計が複雑になる。既存の読み取り系Platform Admin APIと異なる認可モデルを持ち込むことになる
- **Why not**: ユーザーが「is_operator claimのみで十分」と明示的に選択した

### Alternative 3: Operatorのメッセージを`payload`にJSONで載せ、ベル側で特別な表示ロジックを追加する
- **Pros**: `event_type`の128バイト上限を回避できる
- **Cons**: 他の送信元サービスのイベントには存在しない特別な表示パスをベルに追加することになり、「特別扱いしない」というユーザーの要望に反する
- **Why not**: ユーザーが明示的に「他サービスからの通知と同様に扱いたい」と述べたため、`event_type`にそのまま載せる既存の表示モデルを踏襲する

## Consequences

### Positive
- Operator Consoleから直接、特定ユーザー・プロジェクト全体・全ユーザー・全Operatorへ通知を送れるようになる
- 書き込みは引き続き`notification-worker`のみが行い、`notification-admin`は他の送信元サービスと同じ立ち位置になる
- ベル側の表示ロジック・SDK・CLIへの変更が不要（ワイヤーフォーマットを特別扱いしないため）

### Negative
- `cmd/notification-admin`が新たにHydraクライアント認証情報（`notification-worker`と同じ値）を必要とする——設定の共有先が1つ増える
- メッセージは128バイトの`event_type`上限に収まる必要があり、長文の告知には不向き

### Risks
- `notification-worker`用のHydra OAuth2クライアントが`platformevents.IngestAudience`向けのトークン発行を事前許可されていないと、`notification-admin`からのpublishが認証エラーになる——デプロイ時の確認手順として明記する
