-- 保持期限を過ぎた通知を、保存時刻の古い順に消すための索引。
CREATE INDEX notification_events_stored_at_idx
    ON notification_events (stored_at);
