-- ADR-0157: the Task that owns the secret and deletes it when it closes; '' if none.
ALTER TABLE secrets ADD COLUMN task_id TEXT NOT NULL DEFAULT '';
CREATE INDEX secrets_task_idx ON secrets (project_id, task_id) WHERE task_id <> '' AND delete_time IS NULL;
