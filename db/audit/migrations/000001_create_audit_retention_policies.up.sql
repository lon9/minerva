-- audit-log-design.md 4.2節: per-Project retention/archive settings. project_id
-- is an opaque string (no FK into IAM's or Project Service's databases).
-- retention_class only applies to newly written events; existing rows keep the
-- class they were written with (it is part of the ClickHouse partition key).
CREATE TABLE audit_retention_policies (
    project_id TEXT PRIMARY KEY,
    retention_class TEXT NOT NULL DEFAULT '90d'
        CHECK (retention_class IN ('30d', '90d', '365d')),
    archive_enabled BOOLEAN NOT NULL DEFAULT false,
    -- Bucket of the same Project the archive is written to (4.5節). Kept while
    -- the archive is off so re-enabling remembers it; it may only change while
    -- archive_enabled is false.
    archive_bucket TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT audit_retention_policies_archive_bucket_required
        CHECK (NOT archive_enabled OR archive_bucket <> '')
);
