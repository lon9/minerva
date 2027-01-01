-- Hourly usage (metering-service-design.md 5.). Partitioned monthly by
-- period_start; metering-admin creates the partitions ahead of time
-- (meteringrepo.HourlyRepository.EnsurePartitions) and there is deliberately no
-- DEFAULT partition, so a write for an hour nobody prepared fails loudly.
CREATE TABLE usage_hourly (
    project_id      text        NOT NULL,
    cluster_id      text        NOT NULL,
    service         text        NOT NULL,
    meter           text        NOT NULL,
    period_start    timestamptz NOT NULL,
    organization_id text        NOT NULL,
    quantity        numeric,
    unit            text        NOT NULL,
    complete        boolean     NOT NULL,
    closed_at       timestamptz,
    collected_at    timestamptz NOT NULL,
    PRIMARY KEY (project_id, service, meter, cluster_id, period_start),
    -- A missing hour is NULL and incomplete; it is never filled with 0.
    CONSTRAINT usage_hourly_quantity_matches_complete
        CHECK ((complete AND quantity IS NOT NULL) OR (NOT complete AND quantity IS NULL)),
    CONSTRAINT usage_hourly_quantity_non_negative CHECK (quantity IS NULL OR quantity >= 0)
) PARTITION BY RANGE (period_start);

CREATE INDEX usage_hourly_organization_idx ON usage_hourly (organization_id, period_start);

CREATE TABLE usage_daily (
    project_id        text     NOT NULL,
    cluster_id        text     NOT NULL,
    service           text     NOT NULL,
    meter             text     NOT NULL,
    period_day        date     NOT NULL,
    organization_id   text     NOT NULL,
    quantity          numeric,
    unit              text     NOT NULL,
    complete          boolean  NOT NULL,
    incomplete_hours  smallint NOT NULL,
    PRIMARY KEY (project_id, service, meter, cluster_id, period_day),
    CONSTRAINT usage_daily_incomplete_hours_range CHECK (incomplete_hours BETWEEN 0 AND 24),
    CONSTRAINT usage_daily_quantity_non_negative CHECK (quantity IS NULL OR quantity >= 0)
);

CREATE INDEX usage_daily_organization_idx ON usage_daily (organization_id, period_day);

-- Samples of snapshot-type meters; kept for a few days only.
CREATE TABLE usage_samples (
    project_id      text        NOT NULL,
    meter           text        NOT NULL,
    sampled_at      timestamptz NOT NULL,
    organization_id text        NOT NULL,
    value           numeric     NOT NULL,
    PRIMARY KEY (project_id, meter, sampled_at),
    CONSTRAINT usage_samples_value_non_negative CHECK (value >= 0)
);

CREATE INDEX usage_samples_meter_sampled_idx ON usage_samples (meter, sampled_at);

CREATE TABLE collector_runs (
    source       text        NOT NULL,
    period_start timestamptz NOT NULL,
    status       text        NOT NULL,
    attempts     int         NOT NULL,
    last_error   text        NOT NULL DEFAULT '',
    updated_at   timestamptz NOT NULL,
    PRIMARY KEY (source, period_start),
    CONSTRAINT collector_runs_status CHECK (status IN ('ok', 'failed', 'gap'))
);
