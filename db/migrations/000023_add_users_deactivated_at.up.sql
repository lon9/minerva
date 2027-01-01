-- A deactivated user can no longer log in, refresh, or pass IAM Authz
-- (ADR-0139). NULL means active; the timestamp is when it was deactivated.
ALTER TABLE users ADD COLUMN deactivated_at TIMESTAMPTZ;

-- IAM Authz's read-only role denies deactivated users at every check, so it
-- reads these two columns of users and nothing else (no email).
GRANT SELECT (id, deactivated_at) ON users TO iam_authz_readonly;
