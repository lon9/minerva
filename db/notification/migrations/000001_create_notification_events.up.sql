-- notification-service-design.md 5章. イベント本体。event_typeのカタログ照合は
-- 行わない(3.3節): 送信元サービスの責任。
CREATE TABLE notification_events (
    id             TEXT PRIMARY KEY,
    event_type     TEXT NOT NULL,
    source_service TEXT NOT NULL,
    scope          TEXT NOT NULL
        CHECK (scope IN ('PRINCIPAL', 'PROJECT', 'GLOBAL', 'OPERATOR')),
    project_id     TEXT,
    principal_id   TEXT,
    occurred_at    TIMESTAMPTZ NOT NULL,
    payload        JSONB NOT NULL
);

-- design doc 5章の未読一覧クエリ: PRINCIPALスコープはscope+principal_idで絞る。
CREATE INDEX notification_events_scope_principal_id_idx
    ON notification_events (scope, principal_id);

-- design doc 5章の未読一覧クエリ: occurred_at DESCで並べる。
CREATE INDEX notification_events_occurred_at_idx
    ON notification_events (occurred_at);
