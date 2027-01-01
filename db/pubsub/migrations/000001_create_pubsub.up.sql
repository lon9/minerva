-- pubsub-service-design.md 3。Topic/Subscription/Accountの正はここで、NATSの状態は派生物。
-- state: PENDING -> ACTIVE (収束ループ)、DELETING -> DELETED (収束ループ)。

-- Projectごとに1行。最初のTopic作成時に作る。
CREATE TABLE pubsub_accounts (
    project_id         UUID PRIMARY KEY,
    account_public_key TEXT        NOT NULL UNIQUE,
    signing_key_ref    TEXT        NOT NULL,
    -- 収束ループがAccount JWTをpushする必要があるかの判定に使う(Account JWTの内容が変わるたびに増やす)。
    jwt_version        BIGINT      NOT NULL DEFAULT 1,
    -- 最後にpushしたAccount JWTの署名鍵(オペレーター署名鍵)の公開鍵。署名鍵ローテーションの完了判定に使う(ADR-0107)。
    signed_by          TEXT        NOT NULL DEFAULT '',
    state              TEXT        NOT NULL DEFAULT 'PENDING' CHECK (state IN (
        'PENDING', 'ACTIVE', 'DELETING', 'DELETED')),
    failure_reason     TEXT        NOT NULL DEFAULT '',
    failure_count      INTEGER     NOT NULL DEFAULT 0,
    -- 運営による強制遮断。NULLでなければAccount JWTの接続上限を0にして全接続を落とし、認証情報の発行も拒否する。
    suspended_at       TIMESTAMPTZ,
    suspend_reason     TEXT        NOT NULL DEFAULT '',
    -- 収束ループの次回実行時刻。ACTIVEでも一定間隔で入れ直し、NATS側の欠落・書き換え(ドリフト)を直す。
    next_attempt_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX pubsub_accounts_due_idx ON pubsub_accounts (next_attempt_at)
    WHERE state <> 'DELETED';

CREATE TABLE pubsub_topics (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id        UUID        NOT NULL,
    name              TEXT        NOT NULL,
    retention_seconds BIGINT      NOT NULL CHECK (retention_seconds > 0),
    max_bytes         BIGINT      NOT NULL CHECK (max_bytes > 0),
    max_msg_bytes     BIGINT      NOT NULL CHECK (max_msg_bytes > 0),
    state             TEXT        NOT NULL DEFAULT 'PENDING' CHECK (state IN (
        'PENDING', 'ACTIVE', 'DELETING', 'DELETED')),
    failure_reason    TEXT        NOT NULL DEFAULT '',
    failure_count     INTEGER     NOT NULL DEFAULT 0,
    next_attempt_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- etag(ADR-0130)の元。利用者のUpdateだけが進める。収束ループの状態遷移や失敗記録では変えない。
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 予約キーpaas.dev/managed-byだけを持つ(ADR-0130決定16)。キーの検証はサービスが行う。
    labels            JSONB       NOT NULL DEFAULT '{}'::jsonb,
    deleted_at        TIMESTAMPTZ
);

-- 削除済み(DELETED)の名前は再利用できる。DELETINGの間はNATS上にStreamが残るので予約を保つ。
CREATE UNIQUE INDEX pubsub_topics_name_key ON pubsub_topics (project_id, name)
    WHERE state <> 'DELETED';
CREATE INDEX pubsub_topics_project_idx ON pubsub_topics (project_id, id)
    WHERE state <> 'DELETED';
CREATE INDEX pubsub_topics_due_idx ON pubsub_topics (next_attempt_at)
    WHERE state <> 'DELETED';

CREATE TABLE pubsub_subscriptions (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 設計書3章の列に加えて持つ。Project単位の一覧・クォータ・認可の突き合わせにtopicのJOINを要さないため。
    project_id       UUID        NOT NULL,
    topic_id         UUID        NOT NULL REFERENCES pubsub_topics (id),
    name             TEXT        NOT NULL,
    ack_wait_seconds BIGINT      NOT NULL CHECK (ack_wait_seconds > 0),
    max_deliver      INTEGER     NOT NULL CHECK (max_deliver > 0),
    start_from       TEXT        NOT NULL CHECK (start_from IN ('ALL', 'NEW')),
    state            TEXT        NOT NULL DEFAULT 'PENDING' CHECK (state IN (
        'PENDING', 'ACTIVE', 'DELETING', 'DELETED')),
    failure_reason   TEXT        NOT NULL DEFAULT '',
    failure_count    INTEGER     NOT NULL DEFAULT 0,
    next_attempt_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- etag(ADR-0130)の元。利用者のUpdateだけが進める。
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 予約キーpaas.dev/managed-byだけを持つ(ADR-0130決定16)。
    labels           JSONB       NOT NULL DEFAULT '{}'::jsonb,
    deleted_at       TIMESTAMPTZ
);

CREATE UNIQUE INDEX pubsub_subscriptions_name_key ON pubsub_subscriptions (topic_id, name)
    WHERE state <> 'DELETED';
CREATE INDEX pubsub_subscriptions_project_idx ON pubsub_subscriptions (project_id, id)
    WHERE state <> 'DELETED';
CREATE INDEX pubsub_subscriptions_due_idx ON pubsub_subscriptions (next_attempt_at)
    WHERE state <> 'DELETED';

-- Account JWTのrevocationsの元データ。期限切れ分(user JWTの最大寿命を過ぎたもの)は掃除する。
CREATE TABLE pubsub_credential_revocations (
    project_id      UUID        NOT NULL,
    user_public_key TEXT        NOT NULL,
    revoked_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, user_public_key)
);
CREATE INDEX pubsub_credential_revocations_revoked_at_idx ON pubsub_credential_revocations (revoked_at);
