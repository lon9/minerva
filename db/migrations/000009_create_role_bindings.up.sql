-- role_bindings grants role_id to a principal within project_id (design doc
-- 5). principal_id has no FK for the same polymorphic-association reason as
-- group_members.member_id. project_id has no FK for the same cross-service
-- reason as groups.project_id.
--
-- Enforcing that a custom role's roles.project_id matches this binding's
-- project_id (design doc 4, "カスタムロールの適用範囲") is left to the
-- application layer (Phase 5 RoleBinding CRUD), not a DB constraint here.
CREATE TABLE role_bindings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id UUID NOT NULL,
    principal_type TEXT NOT NULL CHECK (principal_type IN ('user', 'service_account', 'group', 'project_agent')),
    principal_id UUID NOT NULL,
    role_id UUID NOT NULL REFERENCES roles (id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (project_id, principal_type, principal_id, role_id)
);

CREATE INDEX idx_role_bindings_principal ON role_bindings (project_id, principal_type, principal_id);
