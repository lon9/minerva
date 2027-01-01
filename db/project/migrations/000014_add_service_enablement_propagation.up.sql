-- PXV-14: enabling a service is applied by IAM asynchronously. services_version
-- is the Project's version that created the row; propagated_at is when IAM was
-- seen to have applied that version or a later one.
ALTER TABLE project_service_enablements
    ADD COLUMN services_version BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN propagated_at    TIMESTAMPTZ;

CREATE INDEX idx_project_service_enablements_pending
    ON project_service_enablements (project_id) WHERE propagated_at IS NULL;
