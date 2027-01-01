-- audit-log-design.md 4.2節: one row per archive export run. Used from Phase 7
-- (archive layer); the schema is created ahead of time. watermark is the upper
-- bound of recorded_at that this run exported (now minus a safety margin).
CREATE TABLE audit_archive_runs (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL,
    -- The bucket this run wrote to. A change of bucket starts a new manifest chain.
    bucket TEXT NOT NULL,
    watermark TIMESTAMPTZ NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('running', 'succeeded', 'failed')),
    started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at TIMESTAMPTZ,
    error TEXT,
    -- Hex SHA-256 of this run's manifest: the next run's previous_manifest_sha256.
    manifest_sha256 TEXT,
    -- The signing key of this run's manifest. The next run publishes a new public
    -- key to the bucket when its own key differs.
    key_id TEXT,
    CONSTRAINT audit_archive_runs_succeeded_has_manifest
        CHECK (status <> 'succeeded' OR manifest_sha256 IS NOT NULL),
    CONSTRAINT audit_archive_runs_succeeded_has_key_id
        CHECK (status <> 'succeeded' OR key_id IS NOT NULL)
);

-- Pruning asks for the latest succeeded run per Project (4.3節).
CREATE INDEX audit_archive_runs_project_status_idx
    ON audit_archive_runs (project_id, status, watermark DESC);
