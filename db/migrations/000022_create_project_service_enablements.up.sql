-- ADR-0100: IAM's copy of the services each Project has enabled, as last
-- received from Project Service over the event bus. Authz reads it at
-- cache-miss time to drop the permissions of OPT_IN services a Project has not
-- enabled. A Project with no row has enabled no OPT_IN service.
-- services_version is Project Service's per-project change counter; consumers
-- never move it backwards.
CREATE TABLE project_service_enablements (
    project_id       UUID PRIMARY KEY,
    enabled_services TEXT[] NOT NULL DEFAULT '{}',
    services_version BIGINT NOT NULL,
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- IAM Authz's read-only role (migration 000010) reads this table and, at
-- cache-miss time, which services are OPT_IN. The registry is granted by
-- column: masking needs only service_name and enablement, not the service
-- account ids, grantors or operator endpoints beside them.
-- project_states (ADR-0090, migration 000019) was never granted to the role
-- although Authz reads it on every cache miss; a non-superuser connection
-- would have failed closed on every check, so it is granted here too.
GRANT SELECT ON project_service_enablements, project_states TO iam_authz_readonly;
GRANT SELECT (service_name, enablement) ON trusted_system_services TO iam_authz_readonly;
