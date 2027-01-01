-- IAM Authz connects to Postgres with a dedicated, read-only role, distinct
-- from IAM Admin's (design doc 6.3, "IAM AuthzのDB接続とGRANT設計"): defense
-- in depth so that an application bug or vulnerability in IAM Authz cannot
-- reach management operations like deleting a user or changing a role.
--
-- NOLOGIN: this role is granted to an actual login role provisioned via the
-- secret manager per environment (design doc 6.3, "認証情報はIAM Adminのもの
-- とは別のsecret managerエントリで管理する"), not created with credentials
-- here.
--
-- A role belongs to the whole Postgres server, not to one database, so the statement is
-- guarded: several databases on one server (the tests that share a server, see
-- db/internal/dbtestutil) each run this migration. The GRANTs below are per database.
DO $$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'iam_authz_readonly') THEN
        CREATE ROLE iam_authz_readonly NOLOGIN;
    END IF;
END
$$;

GRANT USAGE ON SCHEMA public TO iam_authz_readonly;

-- Only the tables IAM Authz's authorization resolution actually reads
-- (design doc 6.3): RoleBinding + Group hierarchy walk to recompute
-- effective permissions. Deliberately excludes users, user_external_identities,
-- service_accounts, and identity_providers, which are IAM Admin's management
-- tables.
GRANT SELECT ON
    role_bindings,
    roles,
    permissions,
    groups,
    group_members
TO iam_authz_readonly;
