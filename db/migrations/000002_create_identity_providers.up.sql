-- identity_providers (ADR-0120): login IdPs the IAM Admin login flow offers.
-- Rows come from two sources: 'config' (seeded at startup from
-- IAM_ADMIN_LOGIN_PROVIDERS; the secret is held as a scheme-prefixed reference
-- such as env:NAME and resolved at load time) and 'api' (registered through the
-- Operator API; the secret is stored AES-256-GCM encrypted, never in plaintext).
-- user_external_identities.provider holds identity_providers.id.
CREATE TABLE identity_providers (
    id TEXT PRIMARY KEY CHECK (id ~ '^[a-z][a-z0-9-]{0,62}$'),
    type TEXT NOT NULL CHECK (type IN ('oidc', 'github')),
    display_name TEXT NOT NULL CHECK (display_name <> ''),
    -- OIDC issuer URL (discovery base). Required for oidc, unused for github.
    issuer TEXT NOT NULL DEFAULT '',
    -- Optional GitHub (Enterprise Server) base URL override. github only.
    base_url TEXT NOT NULL DEFAULT '',
    client_id TEXT NOT NULL CHECK (client_id <> ''),
    scopes TEXT[] NOT NULL DEFAULT '{}',
    enabled BOOLEAN NOT NULL DEFAULT true,
    source TEXT NOT NULL CHECK (source IN ('config', 'api')),
    -- Exactly one secret representation: a reference (config) or ciphertext (api).
    secret_ref TEXT NOT NULL DEFAULT '',
    secret_ciphertext BYTEA,
    secret_nonce BYTEA,
    secret_key_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT identity_providers_type_fields CHECK (
        (type = 'oidc' AND issuer <> '' AND base_url = '') OR
        (type = 'github' AND issuer = '')
    ),
    CONSTRAINT identity_providers_secret_form CHECK (
        (source = 'config' AND secret_ref <> '' AND secret_ciphertext IS NULL AND secret_nonce IS NULL AND secret_key_id = '') OR
        (source = 'api' AND secret_ref = '' AND secret_ciphertext IS NOT NULL AND secret_nonce IS NOT NULL AND secret_key_id <> '')
    )
);
