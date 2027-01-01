-- organization_members implements Organization Service's self-contained
-- membership model (ADR-0058, organization-service-design.md 3.1章/4章):
-- authorization for CreateOrganization/AddMember/RemoveMember/ListMembers/
-- GetOrganization/ListOrganizations is decided entirely by reading this
-- table, never by calling IAM Authz's CheckPermission.
CREATE TABLE organization_members (
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    -- principal_id is the member's User id (IAM side) - a plain string
    -- reference, not a foreign key, for the same cross-service reason as
    -- organizations.created_by.
    principal_id TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('owner', 'member')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, principal_id)
);
