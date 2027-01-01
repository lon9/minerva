-- ADR-0157: the Task that owns the claim and releases it when it closes; '' if none.
ALTER TABLE custom_domains ADD COLUMN task_id TEXT NOT NULL DEFAULT '';
CREATE INDEX custom_domains_task_idx ON custom_domains (project_id, task_id) WHERE task_id <> '';
