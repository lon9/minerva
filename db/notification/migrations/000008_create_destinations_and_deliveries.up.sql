-- ADR-0135: 通知の外部宛先(Slack / Discord)。
--
-- notification_destinations: 個人でない配送先。PLATFORMはOPERATORスコープの
-- イベントを、PROJECTはそのProjectのPROJECTスコープのイベントを受ける。
-- Webhook URLは書き込み専用の秘密で、pkg/secretbox の Sealed (暗号文・nonce・
-- 鍵世代) を3列に分けて持つ。平文は保存しない。
CREATE TABLE notification_destinations (
    id                  TEXT PRIMARY KEY,
    scope               TEXT NOT NULL CHECK (scope IN ('PLATFORM', 'PROJECT')),
    project_id          TEXT,
    channel             TEXT NOT NULL CHECK (channel IN ('SLACK', 'DISCORD')),
    name                TEXT NOT NULL,
    webhook_ciphertext  BYTEA NOT NULL,
    webhook_nonce       BYTEA NOT NULL,
    webhook_key_id      TEXT NOT NULL CHECK (webhook_key_id <> ''),
    webhook_host        TEXT NOT NULL,
    webhook_fingerprint TEXT NOT NULL,
    -- 空配列は「全てのevent_type」。前方一致で照合する。
    event_type_prefixes TEXT[] NOT NULL DEFAULT '{}',
    min_severity        TEXT NOT NULL DEFAULT 'INFO'
        CHECK (min_severity IN ('INFO', 'WARNING', 'ERROR')),
    enabled             BOOLEAN NOT NULL DEFAULT true,
    disabled_reason     TEXT NOT NULL DEFAULT '',
    -- 連続失敗数(自動無効化の判定)と最後の送信時刻(宛先ごとの送信間隔)。
    consecutive_failures INTEGER NOT NULL DEFAULT 0,
    last_sent_at        TIMESTAMPTZ,
    created_by          TEXT NOT NULL,
    create_time         TIMESTAMPTZ NOT NULL DEFAULT now(),
    update_time         TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((scope = 'PROJECT') = (project_id IS NOT NULL))
);

-- 名前は同一スコープ内で一意。PLATFORMはproject_idがNULLで、素のUNIQUEでは
-- NULLが互いに異なるとみなされ重複を許すため、部分索引を2つに分ける。
CREATE UNIQUE INDEX notification_destinations_project_name_idx
    ON notification_destinations (project_id, name) WHERE scope = 'PROJECT';
CREATE UNIQUE INDEX notification_destinations_platform_name_idx
    ON notification_destinations (name) WHERE scope = 'PLATFORM';

-- Project削除カスケードと一覧が project_id 起点で引く。
CREATE INDEX notification_destinations_project_id_idx
    ON notification_destinations (project_id) WHERE project_id IS NOT NULL;

-- notification_deliveries: イベント×宛先ごとの配信状態。fan-outと同じ
-- トランザクションで作られ、配信ループが SKIP LOCKED で取り出して送る。
-- last_error にはURLを含めない。
CREATE TABLE notification_deliveries (
    notification_event_id TEXT NOT NULL REFERENCES notification_events(id) ON DELETE CASCADE,
    destination_id        TEXT NOT NULL REFERENCES notification_destinations(id) ON DELETE CASCADE,
    state                 TEXT NOT NULL DEFAULT 'PENDING'
        CHECK (state IN ('PENDING', 'DELIVERED', 'FAILED')),
    attempts              INTEGER NOT NULL DEFAULT 0,
    next_attempt_at       TIMESTAMPTZ NOT NULL,
    last_status           INTEGER,
    last_error            TEXT NOT NULL DEFAULT '',
    create_time           TIMESTAMPTZ NOT NULL DEFAULT now(),
    update_time           TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (notification_event_id, destination_id)
);

-- 配信ループが次に送るものを取り出す。待ちだけを索引にする。
CREATE INDEX notification_deliveries_due_idx
    ON notification_deliveries (next_attempt_at) WHERE state = 'PENDING';

-- 30日経った配信行の削除と、宛先削除の外部キー確認。
CREATE INDEX notification_deliveries_create_time_idx
    ON notification_deliveries (create_time);
CREATE INDEX notification_deliveries_destination_id_idx
    ON notification_deliveries (destination_id);
