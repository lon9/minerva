# ADR-0135: 通知の外部宛先（Slack / Discord）を、Operator と Project 管理者が登録できるようにする

**Date**: 2026-11-15
**Status**: accepted
**Deciders**: lon9

## Context

通知サービスの配信先は、Web Consoleの通知ベル（開いている間だけ届く）とCLI / SDKの `WatchNotifications` だけである。設計書の「Phase 2」にあるWebhook / Slack / メール配信は未実装で、`docs/todo/notification-service-implementation-todo.md` のPhase 9に残っている。

アーキテクチャレビューの P0 項目 OPS-04（CF-39）は、アラートの配信先が無いことを指摘している。完了条件は「発火させたアラートが担当者に届く」である。ベルだけでは届かない。2026-11-15に、次を確認した（ユーザー判断）。

- 宛先は固定値ではなく、**利用者が設定できる**こと。対象は Operator（プラットフォーム宛て）と、Project 管理者（自分のProjectの通知）。
- チャネルは **Slack と Discord** を先に実装し、メールは後続にする。
- 先にADRで設計を確認する。

既存の事実:

- 受信者は個人（`notification_recipients`）で、PROJECTスコープは `<source>.notifications.receive` で絞って展開する（ADR-0054）。チャンネルのような「個人でない宛先」は無い。
- OPERATORスコープは Operator と、`receives_operator_notifications` の立ったSAに届く（ADR-0126）。
- 外部URLを叩く部品は `services/iam/admin/hydralogin/safe_http.go`（https限定、解決後のアドレスが公開でなければ接続拒否、リダイレクト制限）だけで、再利用できる形ではない。
- 秘密の暗号化には `pkg/secretbox`（AES-256-GCM、世代つき鍵、再暗号化）がある（ADR-0120）。

## Decision

1. **宛先（destination）を新しい資源にする。** テーブル `notification_destinations`:
   `id`、`scope`（`PLATFORM` / `PROJECT`）、`project_id`（PROJECTのとき必須）、`channel`（`SLACK` / `DISCORD`。`EMAIL` は列挙値だけ予約し未実装）、`name`、`webhook_url_sealed`（`pkg/secretbox`で封印）、`webhook_host`（表示用）、`event_type_prefixes TEXT[]`（空なら全て）、`min_severity`、`enabled`、`disabled_reason`、`created_by`、時刻。名前は同一スコープ内で一意。
2. **どのイベントがどの宛先に届くか。** 個人への展開とは別の配送経路にする。
   - `PLATFORM` の宛先は `scope=OPERATOR` のイベントを受ける。
   - `PROJECT` の宛先は、その `project_id` の `scope=PROJECT` のイベントを受ける。
   - `PRINCIPAL` と `GLOBAL` は宛先に送らない。
   - 絞り込みは `event_type_prefixes` と `min_severity` で行う。
   - イベント封筒の `severity`（`INFO` / `WARNING` / `ERROR`、既定 `INFO`）で絞る。`severity` は通知サービスに既にあり（マイグレーション000004、proto `Severity`）、起案時の `CRITICAL` は実装に合わせて `ERROR` とする。宛先の `min_severity` も同じ3値で、新しい列挙は足さない。
3. **権限。**
   - PROJECT宛先の管理は、新しい `notification.destinations.manage` と `notification.destinations.read`（writer tier / reader tier）。作成者は `manage` を持つ主体に限る。
   - PLATFORM宛先は `NotificationPlatformAdminService` の新RPCで、Operator（ADR-0126の規則）だけが扱う。
   - 宛先は人でなく場所なので、個人ごとの `notifications.receive` では絞らない。PROJECT宛先に届くのは、そのProjectのPROJECTスコープ通知全てで、`manage` を持つ主体が自分で受け取る範囲を決める。この点は利用者向け文書に明記する。
4. **Webhook URLは書き込み専用の秘密。** 作成・差し替えでだけ受け取り、API応答・ログ・監査には出さない（`webhook_host` と末尾4文字の指紋だけ）。`pkg/secretbox` で封印し、鍵は既存の世代つき鍵と同じ方式で渡す。
5. **SSRF対策。**
   - 受け付けるURLを、チャネルごとの固定ホストに限る。Slackは `hooks.slack.com` の `/services/...`、Discordは `discord.com` / `discordapp.com` の `/api/webhooks/...`。任意のホストは許さない。
   - 送信は共通のHTTPクライアントで行う。`hydralogin/safe_http.go` を `pkg/safehttp` へ移して両方から使う。https限定、接続時に解決後のアドレスが公開でなければ拒否（DNSリバインディング対策）、リダイレクトは同一ホストのhttpsのみ、プロキシ無し、応答サイズ上限、タイムアウト。
   - 登録時に疎通確認はしない。`SendTestNotification`（別RPC）で明示的に送る。
6. **配信は永続化して再試行する。** テーブル `notification_deliveries`: `event_id`、`destination_id`（組で一意）、`state`（`PENDING` / `DELIVERED` / `FAILED`）、`attempts`、`next_attempt_at`、`last_status`、`last_error`（URLを含めない）。
   - 配信行は、受信者のfan-outと同じトランザクションで作る（イベントの取りこぼしを避ける）。
   - `notification-worker` の配信ループが `FOR UPDATE SKIP LOCKED` で取り出して送る（複数レプリカでよい）。
   - 失敗は指数バックオフで再試行し、既定8回（約1時間）で `FAILED`。429は `Retry-After` に従う。
   - 宛先ごとに送信間隔を制限する（Slackは約1件/秒）。
   - 連続失敗が閾値を超えたら宛先を `enabled=false`、`disabled_reason` に理由を入れ、作成者または Operator に通知ベルで知らせる。
   - （実装での補足、2026-11-20）404・401・403など再試行で直らない4xx（408・429を除く）は即 `FAILED` にする。閾値は「連続して `FAILED` になった配信が5件」。配信行の作成は、同一トランザクションの代わりに、fan-outワーカーが宛先への配信を先に積んでから受信者のfan-outを行い、どちらかが失敗すればイベントを `pending` のまま再試行する（両方とも冪等）。
   - 配信行は30日で削除する。
7. **本文。** 本文はイベントの `event_type` と、payloadの `title` / `message`（無ければ `event_type` のみ）から作る。Slackは `{"text": ...}`、Discordは `{"content": ...}`（2000文字で切る）。メンションの暴発を避けるため、`@everyone` などは無害化する。
8. **監査。** 宛先の作成・更新・削除・無効化・テスト送信は、通知サービスの監査記録に残す（`notification.destination.*`）。
9. **メールは対象外（後続）。** `EMAIL` チャネルは、プラットフォーム共通のSMTP設定と宛先の本人確認が要るため、別のADRで扱う。
10. **Alertmanagerとの関係（OPS-04）。** AlertmanagerのwebhookをOperator宛て（`scope=OPERATOR`、`severity`つき）のイベントとして通知サービスに入れる橋渡しは、OPS-04側で作る。通知サービス、Postgres、Prometheus / Alertmanager自身が止まったときのために、Alertmanagerから外部へ直接送る最小の受け口を別に残す（通知サービスを単一障害点にしない）。

## Alternatives Considered

### Alternative 1: 宛先をOperatorがvalues / Secretで固定する
- **Pros**: SSRF面が無い。実装が小さい。
- **Cons**: 利用者が自分で設定できない。Projectの通知に使えない。
- **Why not**: 利用者が設定できることが要件。

### Alternative 2: 任意のWebhook URLを受け付ける汎用Webhook
- **Pros**: Slack / Discord以外にも使える。
- **Cons**: 宛先がテナント入力の任意URLになり、SSRF、資格情報の漏えい、内部サービスへの到達を防ぎきる設計が必要。署名・検証も要る。
- **Why not**: 要件はSlackとDiscord。固定ホストに限れば攻撃面が大きく減る。汎用Webhookは別のADRで扱う（Phase 9の別項目）。

### Alternative 3: 宛先を個人（`notification_recipients`）の延長にする
- **Pros**: 既存のfan-outと権限判定をそのまま使える。
- **Cons**: チャンネルは主体でなく、`notifications.receive` で絞れない。個人ごとに同じURLを登録することになる。
- **Why not**: モデルが合わない。配信経路を分ける。

### Alternative 4: 配信を同期で行い、失敗したら捨てる
- **Pros**: テーブルが要らない。
- **Cons**: 一時的な障害（429、5xx）で通知を失う。アラートは取りこぼせない。
- **Why not**: 永続化と再試行が要る。

## Consequences

### Positive
- アラートと、Projectの通知を、Slack / Discordに届けられる。OPS-04の「担当者に届く」を、通知サービスの上で満たせる。
- 宛先がSlack / Discordの固定ホストに限られ、安全なHTTPクライアントが共通部品になる。
- 再試行と配信状態が永続化され、障害時にも追える。

### Negative
- 新しいテーブル2つ、新しいpermission_key 2つ、新しいRPC、worker内の配信ループ、Console画面が増える。
- Webhook URL自体が秘密で、漏えい時は第三者がそのチャンネルに投稿できる。差し替えで対処する。
- PROJECT宛先は、そのProjectのPROJECTスコープ通知を全て受ける（個人ごとの絞り込みはできない）。
- 外部サービス（Slack / Discord）の仕様変更や429に依存する。

### Risks
- イベントのpayloadに秘密や個人情報を含むサービスがあると、外部に出る。`title` / `message` だけを本文に使い、payload全体は送らない。送信元サービスの文言を棚卸しする。
- Discordのレート制限が厳しい。宛先ごとの送信間隔と`Retry-After`で吸収し、実測で調整する。
- 通知サービスが落ちている間のアラートは届かない（Decision 10の直接の受け口で補う）。

## Implementation phases

1. `pkg/safehttp` の切り出し（`hydralogin` の移行）、`severity` の追加、マイグレーション、repo層。
2. 宛先のCRUDと権限（PROJECT: `NotificationService`、PLATFORM: `NotificationPlatformAdminService`）、封印、監査、`SendTestNotification`。
3. 配信行の作成（fan-outと同一トランザクション）、配信ループ、再試行、自動無効化。
4. CLI / SDK / Web Console / Operator Consoleの画面、利用者向け文書。
5. Kindでの実送信確認（Slack / Discordのテスト用Webhook）と、OPS-04のAlertmanager連携。
