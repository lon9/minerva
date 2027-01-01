-- Seeds the fixed-ID "platform Organization" ADR-0058's 2026-09-25 追記
-- introduces as the home of the internal Project
-- (services/project.InternalProjectID, ADR-0025 Decision 1) and, going
-- forward, of the bootstrap Platform Operator's own membership
-- (services/organization.PlatformOrganizationID). Mirrors
-- db/project/migrations/000003_seed_internal_project: a migration-seeded
-- row rather than a CreateOrganization RPC call, since CreateOrganization
-- never accepts a caller-chosen id (organization_platform.proto) and this
-- specific id is a cross-service contract, not an arbitrary new
-- Organization.
INSERT INTO organizations (id, name, created_by)
VALUES ('00000000-0000-0000-0000-000000000001', 'platform', 'system')
ON CONFLICT (id) DO NOTHING;
