-- ADR-0063 Decision 3/4: a WorkloadIdentityBinding maps a workload's OIDC
-- identity (issuer, subject, audience) to a ServiceAccount. It is a second
-- authentication binding on the same principal, next to the Hydra client
-- credentials on service_accounts.hydra_client_id, and carries no roles:
-- permissions come from ordinary role_bindings on the ServiceAccount.
CREATE TABLE workload_identity_bindings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    service_account_id UUID NOT NULL REFERENCES service_accounts (id) ON DELETE CASCADE,
    issuer TEXT NOT NULL,
    subject TEXT NOT NULL,
    audience TEXT NOT NULL,
    -- Id of the Hydra JWT Bearer grant trust relationship registered for
    -- (issuer, subject) (ADR-0067). NULL until registration succeeds.
    hydra_grant_id TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- The exchange looks a binding up by (issuer, subject), so one workload
    -- identity can act as at most one ServiceAccount.
    CONSTRAINT workload_identity_bindings_issuer_subject_key UNIQUE (issuer, subject)
);

CREATE INDEX workload_identity_bindings_service_account_id_idx
    ON workload_identity_bindings (service_account_id);
