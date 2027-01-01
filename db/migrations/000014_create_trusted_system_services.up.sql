CREATE TABLE trusted_system_services (
    service_account_id UUID PRIMARY KEY REFERENCES service_accounts (id),
    granted_by UUID NOT NULL REFERENCES users (id),
    granted_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
