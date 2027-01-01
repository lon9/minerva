-- ADR-0090 Decision 3: every lifecycle transition bumps state_version in the
-- same UPDATE that changes state, and the relay publishes ProjectStateChanged
-- for projects where state_version > published_version. The pair is an outbox
-- that needs no extra table: the state change and its "to publish" marker are
-- one atomic statement, and consumers order/dedupe by state_version.
ALTER TABLE projects ADD COLUMN state_version BIGINT NOT NULL DEFAULT 0;
ALTER TABLE projects ADD COLUMN published_version BIGINT NOT NULL DEFAULT 0;
