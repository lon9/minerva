-- users are global principals (design doc 5): not scoped to any Project.
CREATE TABLE users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Display-only representative email; never used for auth or account
    -- linking (see design doc 3, "複数プロバイダ間のアカウント統合ポリシー").
    email TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
