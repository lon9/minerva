-- ADR-0100 Decision 2: every enable/disable of a service bumps services_version
-- in the same statement that writes project_service_enablements, and the relay
-- publishes ProjectServicesChanged for projects where services_version >
-- services_published_version. Like state_version/published_version (migration
-- 000007), the pair is an outbox that needs no extra table; consumers
-- order/dedupe by services_version.
ALTER TABLE projects ADD COLUMN services_version BIGINT NOT NULL DEFAULT 0;
ALTER TABLE projects ADD COLUMN services_published_version BIGINT NOT NULL DEFAULT 0;
