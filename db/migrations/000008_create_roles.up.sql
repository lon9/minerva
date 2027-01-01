-- roles holds all three role kinds (design doc 4): basic/predefined are
-- global (project_id NULL); custom is Project-scoped (project_id required).
-- project_id has no FK for the same cross-service reason as groups.project_id.
CREATE TABLE roles (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    type TEXT NOT NULL CHECK (type IN ('basic', 'predefined', 'custom')),
    project_id UUID,
    name TEXT NOT NULL,
    -- IAM-internal only; never exposed outside pkg/rbac (design doc 9).
    permission_bitmask BYTEA NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((type = 'custom') = (project_id IS NOT NULL))
);

-- basic/predefined roles are globally unique by name.
CREATE UNIQUE INDEX idx_roles_global_name ON roles (name) WHERE type IN ('basic', 'predefined');

-- custom roles are unique by name within their owning Project.
CREATE UNIQUE INDEX idx_roles_custom_project_name ON roles (project_id, name) WHERE type = 'custom';
