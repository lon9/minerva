-- organizations is Organization Service's own top-level resource
-- (organization-service-design.md 4章). It lives in its own database,
-- separate from IAM's/Project's schema - Project Service's projects.
-- organization_id (added in a later phase) references this table's id only
-- as an opaque string, with no foreign key across services
-- (control-plane-architecture.md).
CREATE TABLE organizations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL,
    -- created_by is the creating User's id (IAM side) - a plain string
    -- reference, not a foreign key, for the same cross-service reason as
    -- Project Service's projects.created_by.
    created_by TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
