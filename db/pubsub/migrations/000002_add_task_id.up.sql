-- ADR-0157: the Task that owns the row and deletes it when it closes; '' if none.
ALTER TABLE pubsub_topics ADD COLUMN task_id TEXT NOT NULL DEFAULT '';
ALTER TABLE pubsub_subscriptions ADD COLUMN task_id TEXT NOT NULL DEFAULT '';
CREATE INDEX pubsub_topics_task_idx ON pubsub_topics (project_id, task_id) WHERE task_id <> '' AND state <> 'DELETED';
CREATE INDEX pubsub_subscriptions_task_idx ON pubsub_subscriptions (project_id, task_id) WHERE task_id <> '' AND state <> 'DELETED';
