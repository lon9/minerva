-- ADR-0157: when to warn a task's creator that it is about to expire. NULL
-- means no warning is due: it was sent, or the task had no more than the lead
-- time left when its expiry was set.
ALTER TABLE tasks ADD COLUMN warn_time TIMESTAMPTZ;
CREATE INDEX tasks_warn_idx ON tasks (warn_time) WHERE state = 'ACTIVE' AND warn_time IS NOT NULL;
