ALTER TABLE service_accounts ADD COLUMN hydra_client_id TEXT UNIQUE;

UPDATE service_accounts
SET hydra_client_id = b.hydra_client_id
FROM hydra_client_credentials_bindings b
WHERE b.service_account_id = service_accounts.id;

DROP TABLE IF EXISTS hydra_client_credentials_bindings;
