-- ADR-0028/ADR-0052: guarantee the three basic roles (scout/tactician/
-- strategos) exist as soon as the schema is migrated - independent of
-- whether any service has run the explicit Operator seed job
-- (services/iam/admin.SeedIAMPermissions/RegisterBasicRole) yet.
--
-- permission_bitmask/id/created_at all take their column defaults; an
-- environment seeing these rows for the first time gets them with an empty
-- permission set until the Operator seed job grants permissions.
INSERT INTO roles (type, project_id, name)
VALUES
    ('basic', NULL, 'strategos'),
    ('basic', NULL, 'tactician'),
    ('basic', NULL, 'scout')
ON CONFLICT (name) WHERE type IN ('basic', 'predefined') DO NOTHING;
