REVOKE SELECT (id, deactivated_at) ON users FROM iam_authz_readonly;
ALTER TABLE users DROP COLUMN deactivated_at;
