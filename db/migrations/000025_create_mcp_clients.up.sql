-- One row per OAuth client an MCP host registered through POST /iam/register
-- (ADR-0165). user_id is NULL until a User consents; from then on the client is
-- that User's. client_id is Hydra's.
CREATE TABLE mcp_clients (
    client_id    TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    user_id      UUID REFERENCES users (id) ON DELETE CASCADE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    consented_at TIMESTAMPTZ,
    last_used_at TIMESTAMPTZ
);
CREATE INDEX mcp_clients_user_idx ON mcp_clients (user_id) WHERE user_id IS NOT NULL;
