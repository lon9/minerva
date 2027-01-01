-- secret-service-design.md 3。テナントのSecretのメタデータと暗号文(ADR-0153)。
-- 平文は保存しない。

CREATE TABLE secrets (
    -- 不変。版のAADに使う。
    secret_id    TEXT        PRIMARY KEY,
    -- UUID型なのは、表記の揺れで別の名前空間ができてProject削除が取りこぼすのを防ぐため。
    project_id   UUID        NOT NULL,
    name         TEXT        NOT NULL,
    description  TEXT        NOT NULL DEFAULT '',
    labels       JSONB       NOT NULL DEFAULT '{}',
    -- 版の採番用。減らない(破棄した版の番号は再利用しない)。
    last_version INTEGER     NOT NULL DEFAULT 0 CHECK (last_version >= 0),
    create_time  TIMESTAMPTZ NOT NULL DEFAULT now(),
    update_time  TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- ソフトデリート。NULLなら有効。
    delete_time  TIMESTAMPTZ,
    -- 削除済みもパージまで名前を占有する。
    CONSTRAINT secrets_project_name_key UNIQUE (project_id, name)
);

-- ListSecretsのkeyset(project内をsecret_id順)。
CREATE INDEX secrets_project_idx ON secrets (project_id, secret_id);
-- 猶予を過ぎた削除済みSecretのパージ。
CREATE INDEX secrets_delete_time_idx ON secrets (delete_time) WHERE delete_time IS NOT NULL;

CREATE TABLE secret_versions (
    secret_id    TEXT        NOT NULL REFERENCES secrets (secret_id) ON DELETE CASCADE,
    version      INTEGER     NOT NULL CHECK (version > 0),
    state        TEXT        NOT NULL CHECK (state IN ('ENABLED', 'DISABLED', 'DESTROYED')),
    -- secretboxのSealed。AADは secretrepo.VersionAAD。
    ciphertext   BYTEA,
    nonce        BYTEA,
    key_id       TEXT,
    create_time  TIMESTAMPTZ NOT NULL DEFAULT now(),
    destroy_time TIMESTAMPTZ,
    PRIMARY KEY (secret_id, version),
    -- 破棄した版は暗号文を持たず、それ以外は必ず持つ。
    CONSTRAINT secret_versions_destroyed_has_no_value_chk CHECK (
        (state = 'DESTROYED') = (ciphertext IS NULL)
        AND (ciphertext IS NULL) = (nonce IS NULL)
        AND (ciphertext IS NULL) = (key_id IS NULL)
        AND (state = 'DESTROYED') = (destroy_time IS NOT NULL)
    )
);

-- マスター鍵の世代ごとの暗号化回数。ランダムnonceの上限の監視に使う(ADR-0153 Risks)。
CREATE TABLE secret_key_usage (
    key_id      TEXT   PRIMARY KEY,
    encryptions BIGINT NOT NULL CHECK (encryptions >= 0)
);

-- 削除されたProject。削除フックの後、IAMが権限を外すまでの間に作成されて残るのを防ぐ。
CREATE TABLE deleted_projects (
    project_id  UUID        PRIMARY KEY,
    delete_time TIMESTAMPTZ NOT NULL DEFAULT now()
);
