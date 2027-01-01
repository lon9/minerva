REVOKE SELECT ON
    role_bindings,
    roles,
    permissions,
    groups,
    group_members
FROM iam_authz_readonly;

REVOKE USAGE ON SCHEMA public FROM iam_authz_readonly;

DROP ROLE iam_authz_readonly;
