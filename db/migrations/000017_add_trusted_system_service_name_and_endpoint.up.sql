-- ADR-0029/ADR-0030: trusted_system_services doubles as the "service name ->
-- reachable endpoint" registry other services (IAM's InitializeServiceCatalog,
-- Project Service's EnableService) use to find a cataloged/activatable
-- service's ServiceOperatorService surface, without a separate new table.
-- Both columns are optional - a trusted ServiceAccount that never needs to
-- be reached this way (e.g. a pure caller like Project Service acting only
-- as a client) can leave them NULL.
ALTER TABLE trusted_system_services ADD COLUMN service_name TEXT UNIQUE;
ALTER TABLE trusted_system_services ADD COLUMN operator_endpoint TEXT;
-- ADR-0098: the service this ServiceAccount belongs to, for the service group that
-- receives the service's self-granted RoleBindings. Separate from service_name,
-- which is UNIQUE (one registry row per service): several ServiceAccounts, such as
-- one per workload cluster, can share a service_group.
ALTER TABLE trusted_system_services ADD COLUMN service_group TEXT;
