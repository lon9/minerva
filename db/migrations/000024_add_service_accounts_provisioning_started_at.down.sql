DROP INDEX IF EXISTS service_accounts_provisioning_idx;
ALTER TABLE service_accounts DROP COLUMN IF EXISTS provisioning_started_at;
