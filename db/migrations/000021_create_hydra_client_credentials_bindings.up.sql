-- ADR-0063 Decision 4: split the Hydra client_credentials client out of
-- service_accounts into its own authentication binding, next to
-- workload_identity_bindings (000020). A ServiceAccount (the principal that
-- role_bindings and audit logs refer to) can then authenticate through a
-- static client, a workload identity, or both at once, and a ServiceAccount
-- that uses only Workload Identity simply has no row here.
--
-- One row per ServiceAccount: rotating the secret does not change the client
-- id, and the client id is globally unique because Hydra's `sub` for the
-- client_credentials grant resolves back to a ServiceAccount through it.
CREATE TABLE hydra_client_credentials_bindings (
    service_account_id UUID PRIMARY KEY REFERENCES service_accounts (id) ON DELETE CASCADE,
    hydra_client_id TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO hydra_client_credentials_bindings (service_account_id, hydra_client_id)
SELECT id, hydra_client_id
FROM service_accounts
WHERE hydra_client_id IS NOT NULL;

ALTER TABLE service_accounts DROP COLUMN hydra_client_id;
