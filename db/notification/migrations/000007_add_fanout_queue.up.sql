-- FanOutの非同期化。PublishEventsはイベントの保存と、このフラグを立てるところ
-- までで返し、受信者の解決(IAMへのRPC)と notification_recipients への書き込みは
-- ワーカー側のループが行う。数千人規模のProjectでは1呼び出しが秒単位になるため。
--
-- fanout_pending: 受信者の解決が済んでいないPROJECT/OPERATORスコープのイベント。
-- fanout_lease_until: ワーカーが処理中として確保した期限。ワーカーが落ちても、期限が
-- 切れれば別のワーカーが同じイベントを取り直す(AddRecipientsは冪等)。
-- stored_at: 保存した時刻。宛先を解決できないイベントの打ち切りに使う。occurred_at
-- は送信元の時刻なので、待った時間は分からない。
ALTER TABLE notification_events
    ADD COLUMN fanout_pending     BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN fanout_lease_until TIMESTAMPTZ,
    ADD COLUMN stored_at          TIMESTAMPTZ NOT NULL DEFAULT now();

-- 待ちのイベントだけを索引にする。大半の行は処理済み(false)なので部分索引。
CREATE INDEX notification_events_fanout_pending_idx
    ON notification_events (occurred_at)
    WHERE fanout_pending;
