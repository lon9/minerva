-- projects is Project Service's own top-level resource (project-service-design.md
-- 4章). It lives in its own database, separate from IAM's schema - IAM's
-- role_bindings.project_id references this table's id only as an opaque
-- string, with no foreign key across services (control-plane-architecture.md).
CREATE TABLE projects (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL,
    -- created_by is the creating User's id (IAM side) - a plain string
    -- reference, not a foreign key, for the same cross-service reason as
    -- IAM's service_accounts.project_id.
    created_by TEXT NOT NULL,
    -- ADR-0058 Decision 3/4: every Project belongs to exactly one
    -- Organization (required, immutable, no FK - same cross-service
    -- string-reference convention as created_by).
    organization_id TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
