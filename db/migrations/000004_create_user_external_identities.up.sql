-- One row per (provider, user) link. Never auto-merged across providers by
-- email (design doc 3, "複数プロバイダ間のアカウント統合ポリシー").
CREATE TABLE user_external_identities (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users (id),
    provider TEXT NOT NULL,
    provider_subject TEXT NOT NULL,
    email TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (provider, provider_subject)
);

CREATE INDEX idx_user_external_identities_user_id ON user_external_identities (user_id);
