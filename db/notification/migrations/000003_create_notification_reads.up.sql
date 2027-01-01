-- notification-service-design.md 5章. 全scope共通。既読になった時だけ行を作る
-- (未読を先回りして行を作らない)。主キーが(recipient_id, notification_event_id)
-- の順そのままなので、design doc 5章が求める補助インデックスは不要
-- (既にPKの索引がカバーする)。
CREATE TABLE notification_reads (
    recipient_id           TEXT NOT NULL,
    notification_event_id TEXT NOT NULL REFERENCES notification_events(id),
    read_at                TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (recipient_id, notification_event_id)
);
