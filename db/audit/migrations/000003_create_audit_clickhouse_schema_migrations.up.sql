-- audit-log-design.md 7章: applied-version state for db/auditch's own
-- ClickHouse migration applier. The state lives here (not in ClickHouse) so
-- it is not pinned to one node and can be guarded by a Postgres advisory lock.
-- One row per applied version. There is deliberately no "dirty" column: the
-- applier records a version only AFTER the ClickHouse DDL succeeded, and every
-- DDL is idempotent, so a crash in between is recovered by simply re-running.
CREATE TABLE audit_clickhouse_schema_migrations (
    version BIGINT PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
