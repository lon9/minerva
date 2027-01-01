-- audit-log-design.md 4.1節. Append-only audit trail (4.4節).
--   ORDER BY (project_id, occurred_at, id): tenant queries' main path, and the
--     ReplacingMergeTree dedup key, so a re-delivered event (same occurred_at
--     and id) collapses to one row on merge.
--   PARTITION BY (retention_class, toYYYYMM(occurred_at)): expiry is a
--     DROP PARTITION (4.3節). occurred_at, not recorded_at, so a retried event
--     always lands in the same partition; the writer bounds occurred_at to a
--     7-day past / 5-minute future window (4.1節).
CREATE TABLE IF NOT EXISTS audit.audit_events ON CLUSTER '{cluster}'
(
    id              FixedString(26),
    project_id      String,
    occurred_at     DateTime64(3, 'UTC'),
    recorded_at     DateTime64(3, 'UTC') DEFAULT now64(3),
    actor_type      LowCardinality(String),
    actor_id        String,
    action          LowCardinality(String),
    resource_type   LowCardinality(String),
    resource_id     String,
    outcome         LowCardinality(String),
    retention_class LowCardinality(String),
    source_service  LowCardinality(String),
    trace_id        String,
    request_id      String,
    metadata        String
)
ENGINE = ReplicatedReplacingMergeTree('/clickhouse/tables/{shard}/audit_events', '{replica}')
PARTITION BY (retention_class, toYYYYMM(occurred_at))
ORDER BY (project_id, occurred_at, id)
