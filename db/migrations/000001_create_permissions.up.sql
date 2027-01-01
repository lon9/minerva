-- permissions is IAM's permission catalog (design doc 5, 9).
-- bit_index is assigned sequentially by application logic (RegisterPermission)
-- and is never reused, so no default/sequence is declared here.
CREATE TABLE permissions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    service TEXT NOT NULL,
    permission_key TEXT NOT NULL,
    bit_index INT NOT NULL,
    deprecated BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (service, permission_key),
    UNIQUE (bit_index)
);
