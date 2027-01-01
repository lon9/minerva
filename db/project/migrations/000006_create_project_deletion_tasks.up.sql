-- ADR-0074 Decision 2: one row per (Project, service) cleanup during the
-- deletion cascade. The destination services are recomputed on every driver
-- tick while the Project is DELETING and missing rows are added (EnsureTasks); the driver loop calls each service's
-- idempotent OnProjectDeleted until the task is DONE. SKIPPED is an operator
-- skipping a FAILED task (addendum d); skipped_by (the operator's principal ID)
-- and skip_reason are set only then. The FK is safe: the projects row is
-- kept as a DELETED tombstone.
CREATE TABLE project_deletion_tasks (
    project_id   UUID        NOT NULL REFERENCES projects (id),
    service_name TEXT        NOT NULL,
    state        TEXT        NOT NULL DEFAULT 'PENDING'
        CHECK (state IN ('PENDING', 'IN_PROGRESS', 'DONE', 'FAILED', 'SKIPPED')),
    attempts     INTEGER     NOT NULL DEFAULT 0,
    last_error   TEXT        NOT NULL DEFAULT '',
    skipped_by   TEXT        NOT NULL DEFAULT '',
    skip_reason  TEXT        NOT NULL DEFAULT '',
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    -- When the task first answered IN_PROGRESS in its current run (NULL in any
    -- other state); updated_at moves on every poll, so it cannot show how long
    -- a service has been working.
    in_progress_since TIMESTAMPTZ,
    PRIMARY KEY (project_id, service_name)
);
