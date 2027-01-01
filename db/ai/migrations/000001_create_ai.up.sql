-- ai-service-design.md 3。LLM資格情報(BYOK)・日次使用量・実行記録。
-- プロンプトとモデルの出力は保存しない(ログのシークレットや個人情報が残るため)。

-- 1スコープに1行。operatorはscope_idがNULL(運営者向け機能専用、テナントの解決には使わない)。
CREATE TABLE ai_credentials (
    id                UUID PRIMARY KEY,
    scope             TEXT        NOT NULL CHECK (scope IN ('operator', 'organization', 'project')),
    scope_id          UUID,
    provider          TEXT        NOT NULL CHECK (provider IN ('anthropic', 'openai_compatible')),
    -- openai_compatibleは必須、anthropicは空。
    base_url          TEXT        NOT NULL DEFAULT '',
    -- secretboxのSealed。AADは scope/scope_id/id/"ai-credential" (airepo.CredentialSecretAAD)。
    secret_ciphertext BYTEA       NOT NULL,
    secret_nonce      BYTEA       NOT NULL,
    secret_key_id     TEXT        NOT NULL,
    fast_model        TEXT        NOT NULL,
    smart_model       TEXT        NOT NULL,
    enabled           BOOLEAN     NOT NULL DEFAULT true,
    last_verified_at  TIMESTAMPTZ,
    -- 直近の疎通検証の失敗理由。キー値を含めない。成功したら空。
    last_error        TEXT        NOT NULL DEFAULT '',
    created_by        TEXT        NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT ai_credentials_scope_id_chk CHECK ((scope = 'operator') = (scope_id IS NULL)),
    CONSTRAINT ai_credentials_base_url_chk CHECK (provider <> 'openai_compatible' OR base_url <> '')
);

CREATE UNIQUE INDEX ai_credentials_scope_key
    ON ai_credentials (scope, COALESCE(scope_id, '00000000-0000-0000-0000-000000000000'::uuid));

-- 日次上限の判定とai.usage.readの応答に使う。請求用ではなく、可視化と安全弁のため。
CREATE TABLE ai_usage_daily (
    credential_id UUID   NOT NULL REFERENCES ai_credentials (id) ON DELETE CASCADE,
    project_id    UUID   NOT NULL,
    usage_date    DATE   NOT NULL,
    feature       TEXT   NOT NULL,
    input_tokens  BIGINT NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
    output_tokens BIGINT NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
    requests      BIGINT NOT NULL DEFAULT 0 CHECK (requests >= 0),
    PRIMARY KEY (credential_id, project_id, usage_date, feature)
);
CREATE INDEX ai_usage_daily_project_idx ON ai_usage_daily (project_id, usage_date);

CREATE TABLE ai_runs (
    id            UUID PRIMARY KEY,
    project_id    UUID        NOT NULL,
    feature       TEXT        NOT NULL,
    -- 実行を依頼した利用者(トークンのsub)。
    on_behalf_of  TEXT        NOT NULL,
    -- 資格情報を削除しても実行記録は残す。
    credential_id UUID REFERENCES ai_credentials (id) ON DELETE SET NULL,
    status        TEXT        NOT NULL DEFAULT 'running' CHECK (status IN (
        'running', 'succeeded', 'failed', 'limit_exceeded')),
    steps         INTEGER     NOT NULL DEFAULT 0 CHECK (steps >= 0),
    input_tokens  BIGINT      NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
    output_tokens BIGINT      NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
    started_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at   TIMESTAMPTZ,
    error_code    TEXT        NOT NULL DEFAULT ''
);
CREATE INDEX ai_runs_project_idx ON ai_runs (project_id, started_at DESC);
