-- MCP clients their User removed (ADR-0169). A token already issued to one is
-- refused from here on. No foreign keys: the row outlives the mcp_clients one.
CREATE TABLE revoked_mcp_clients (
    client_id  TEXT PRIMARY KEY,
    user_id    UUID NOT NULL,
    revoked_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
