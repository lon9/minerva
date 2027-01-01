-- ADR-0157: a Task is a unit of temporary work. It deletes the Environments it
-- owns when it expires or is closed. A closed task's row is removed 90 days
-- later, or with its Project.
CREATE TABLE tasks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id UUID NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    parent_task_id UUID REFERENCES tasks (id) ON DELETE CASCADE,
    description TEXT NOT NULL,
    created_by TEXT NOT NULL,
    client_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    expire_time TIMESTAMPTZ NOT NULL,
    state TEXT NOT NULL DEFAULT 'ACTIVE' CHECK (state IN ('ACTIVE', 'CLOSING', 'CLOSED')),
    close_time TIMESTAMPTZ,
    -- The last failed cleanup of a CLOSING task: what the user can see, whether
    -- only the user can clear it, and when to try again.
    cleanup_message TEXT NOT NULL DEFAULT '',
    cleanup_blocked BOOLEAN NOT NULL DEFAULT false,
    cleanup_attempts INT NOT NULL DEFAULT 0,
    cleanup_next_at TIMESTAMPTZ
);
CREATE INDEX tasks_project_idx ON tasks (project_id, created_at DESC, id DESC);
CREATE INDEX tasks_parent_idx ON tasks (parent_task_id) WHERE parent_task_id IS NOT NULL;
CREATE INDEX tasks_expiry_idx ON tasks (expire_time) WHERE state = 'ACTIVE';
CREATE INDEX tasks_closing_idx ON tasks (id) WHERE state = 'CLOSING';

ALTER TABLE environments ADD COLUMN task_id UUID REFERENCES tasks (id);
CREATE INDEX environments_task_idx ON environments (task_id) WHERE task_id IS NOT NULL;
