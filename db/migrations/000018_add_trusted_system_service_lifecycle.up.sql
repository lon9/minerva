-- ADR-0075 Decision 2/5: a service's self-declared lifecycle (from
-- ServiceOperatorService.DescribeCatalog) lives on its trusted_system_services
-- row, no new table. depends_on is a JSON array of {service_name, kind} with
-- kind HARD or SOFT. enablement is NULL until the service's catalog has been
-- initialized.
ALTER TABLE trusted_system_services ADD COLUMN enablement TEXT
    CHECK (enablement IN ('ALWAYS_ON', 'OPT_IN'));
ALTER TABLE trusted_system_services ADD COLUMN depends_on JSONB NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE trusted_system_services ADD COLUMN handles_project_deletion BOOLEAN NOT NULL DEFAULT false;
-- ADR-0098: the predefined roles the service declared it may grant to its own
-- service group (GrantRoleToServiceGroup checks against this). A JSON array of
-- role names; replaced wholesale on every catalog pull.
ALTER TABLE trusted_system_services ADD COLUMN grantable_roles JSONB NOT NULL DEFAULT '[]'::jsonb;
-- A one-line human-readable summary of what the service does, declared once in
-- the catalog and shown as-is by the tenant Services page and the Operator
-- Console.
ALTER TABLE trusted_system_services ADD COLUMN description TEXT NOT NULL DEFAULT '';
-- ADR-0126: whether OPERATOR-scope notifications are also delivered to this
-- service account (event-driven platform automation). Off by default: most
-- trusted services are internal workers that never read a notification inbox.
ALTER TABLE trusted_system_services ADD COLUMN receives_operator_notifications BOOLEAN NOT NULL DEFAULT false;
