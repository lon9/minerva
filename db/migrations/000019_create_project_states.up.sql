-- ADR-0090: the last Project lifecycle state IAM received over the event bus.
-- A Project with no row is ACTIVE. state_version is Project Service's
-- per-project transition counter; consumers never move it backwards.
CREATE TABLE project_states (
    project_id    UUID PRIMARY KEY,
    state         TEXT   NOT NULL CHECK (state IN ('ACTIVE', 'DELETE_REQUESTED', 'DELETING', 'DELETED')),
    state_version BIGINT NOT NULL,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
