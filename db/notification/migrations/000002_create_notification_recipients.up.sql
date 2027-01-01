-- notification-service-design.md 5章. PROJECT/OPERATORスコープのfan-out結果
-- のみ書き込む(PRINCIPAL/GLOBALは不要、design doc 4章)。
CREATE TABLE notification_recipients (
    notification_event_id TEXT NOT NULL REFERENCES notification_events(id),
    recipient_id           TEXT NOT NULL,
    PRIMARY KEY (notification_event_id, recipient_id)
);

-- 主キーは(notification_event_id, recipient_id)の順で、design doc 5章の未読
-- 一覧クエリが必要とするrecipient_id起点の検索には使えないため、別途用意する。
CREATE INDEX notification_recipients_recipient_id_event_id_idx
    ON notification_recipients (recipient_id, notification_event_id);
