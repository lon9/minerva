-- ADR-0030: records which services a project has enabled (Google Cloud API
-- enablement equivalent). enabled_by has no FK (cross-service, same reason
-- as the rest of Project Service's schema not FK-ing into IAM's users
-- table). Disabling deletes the row here only - the RoleBinding granted at
-- enable time is never automatically revoked (see ADR-0030 Decision).
CREATE TABLE project_service_enablements (
    project_id UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    service_name TEXT NOT NULL,
    enabled_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    enabled_by UUID NOT NULL,
    PRIMARY KEY (project_id, service_name)
);
