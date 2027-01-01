-- project_access_requests (design doc 10.5, ADR-0017): lets a Platform
-- Operator (or, in the general case, any principal without an existing
-- RoleBinding) request a role on a Tenant Project without bypassing the
-- Project's own RoleBinding approval. Approval creates a normal
-- role_bindings row via the application layer (Phase 5 CreateRoleBinding);
-- this table never grants access by itself. project_id has no FK for the
-- same cross-service reason as role_bindings.project_id.
CREATE TABLE project_access_requests (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id UUID NOT NULL,
    -- Phase1 only ever populates 'user' (design doc 10.5: Operators are
    -- always Users, design doc 10.2), but the column mirrors
    -- role_bindings.principal_type for forward compatibility.
    requester_principal_type TEXT NOT NULL CHECK (requester_principal_type IN ('user', 'service_account', 'group')),
    requester_principal_id UUID NOT NULL,
    requested_role_id UUID NOT NULL REFERENCES roles (id),
    status TEXT NOT NULL CHECK (status IN ('pending', 'approved', 'rejected')) DEFAULT 'pending',
    reason TEXT,
    decided_by UUID REFERENCES users (id),
    decided_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_project_access_requests_project ON project_access_requests (project_id);
