-- Set while a ServiceAccount's Hydra client_credentials client is being
-- provisioned (IAM Admin Create), cleared once its client_id is stored. A row
-- that keeps the flag past a grace period is the leftover of a process that
-- stopped between creating the client and storing its id; IAM Admin removes the
-- client (its client_id is derived from the row id) and the row. NULL for rows
-- created without credentials, which authenticate only through
-- WorkloadIdentityBindings.
ALTER TABLE service_accounts ADD COLUMN provisioning_started_at TIMESTAMPTZ;
CREATE INDEX service_accounts_provisioning_idx ON service_accounts (provisioning_started_at)
    WHERE provisioning_started_at IS NOT NULL;
