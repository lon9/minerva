-- ADR-0076 Decision 5: every service a Project has ever enabled. DisableService keeps the
-- row, so the cleanup of a deleted Project, Environment or Task still reaches a service that
-- was turned off while it held data.
CREATE TABLE project_service_history (
    project_id UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    service_name TEXT NOT NULL,
    PRIMARY KEY (project_id, service_name)
);
