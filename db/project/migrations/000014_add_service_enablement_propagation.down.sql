DROP INDEX idx_project_service_enablements_pending;
ALTER TABLE project_service_enablements
    DROP COLUMN propagated_at,
    DROP COLUMN services_version;
