-- service_accounts are Project-owned resources (design doc 5).
-- project_id intentionally has NO foreign key: projects are owned by the
-- separate Project Service's schema (control-plane-architecture.md), and
-- IAM's schema does not cross-reference other services' tables.
CREATE TABLE service_accounts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id UUID NOT NULL,
    name TEXT NOT NULL,
    -- Hydra OAuth2 client id for this ServiceAccount's Client Credentials
    -- grant (design doc 7). NULL until Hydra provisioning lands in Phase 6.
    hydra_client_id TEXT UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (project_id, name)
);
