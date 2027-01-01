-- platform_operators (design doc 10, ADR-0017): Platform Operators operate
-- the minerva instance itself (IdP config, quotas, node capacity), fully
-- independent of the Tenant-facing RBAC engine (roles/role_bindings/
-- permissions). Membership here grants no implicit Tenant Project access -
-- that still requires an explicit RoleBinding (design doc 10.5), so this
-- table has no relation to roles/role_bindings/permissions.
CREATE TABLE platform_operators (
    user_id UUID PRIMARY KEY REFERENCES users(id),
    -- Phase1 has exactly one role value; the enum exists so future
    -- subdivision (e.g. billing-only, node-management-only, design doc 10.2)
    -- doesn't require a schema change.
    role TEXT NOT NULL DEFAULT 'operator' CHECK (role IN ('operator')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
