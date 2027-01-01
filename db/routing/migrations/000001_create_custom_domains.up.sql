-- routing-service-design.md 3.1。ドメインの請求と検証状態の正。
CREATE TABLE custom_domains (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id         UUID        NOT NULL,
    environment_id     UUID        NOT NULL,
    -- 参照先(ADR-0112)。target_idはApplication/FunctionのID(K8sオブジェクト名)。
    target_kind        TEXT        NOT NULL CHECK (target_kind IN ('Application', 'Function')),
    target_id          TEXT        NOT NULL,
    cluster_id         TEXT        NOT NULL,
    hostname           TEXT        NOT NULL,
    verification_token TEXT        NOT NULL,
    state              TEXT        NOT NULL CHECK (state IN (
        'PENDING_DNS', 'PROVISIONING', 'ACTIVE', 'DNS_MISCONFIGURED',
        'FAILED', 'EXPIRED', 'RELEASED', 'DELETING')),
    last_check         JSONB,
    next_check_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    failure_reason     TEXT        NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    verified_at        TIMESTAMPTZ,
    deleted_at         TIMESTAMPTZ,
    -- 失効が近いと通知済みの証明書のnotAfter。証明書ごとに1回だけ通知するための記録。
    expiry_notified_for TIMESTAMPTZ,
    -- 予約キーpaas.dev/managed-byだけを持つ(ADR-0130決定16)。キーの検証はサービスが行う。
    labels             JSONB       NOT NULL DEFAULT '{}'::jsonb
);

-- ADR-0104 4.: PENDING_DNSは予約にならない。PROVISIONING以降だけがホスト名を保持する。
CREATE UNIQUE INDEX custom_domains_hostname_held_key ON custom_domains (hostname)
    WHERE state IN ('PROVISIONING', 'ACTIVE', 'DNS_MISCONFIGURED', 'FAILED', 'DELETING');

CREATE INDEX custom_domains_project_idx ON custom_domains (project_id, created_at, id);
CREATE INDEX custom_domains_next_check_idx ON custom_domains (next_check_at)
    WHERE state IN ('PENDING_DNS', 'ACTIVE', 'DNS_MISCONFIGURED');

-- 運営が理由つきで請求不可にしたホスト名(完全一致のみ)。請求時の予約検査に合流する。
CREATE TABLE blocked_hostnames (
    hostname   TEXT PRIMARY KEY,
    reason     TEXT        NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
