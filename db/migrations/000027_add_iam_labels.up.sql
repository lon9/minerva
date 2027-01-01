-- The reserved label paas.dev/managed-by of the IAM resources a manifest declares (ADR-0180).
ALTER TABLE service_accounts ADD COLUMN labels JSONB NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE roles ADD COLUMN labels JSONB NOT NULL DEFAULT '{}'::jsonb;
