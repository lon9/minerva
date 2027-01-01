-- ADR-0029: permission_keys are classified into reader/writer/admin tiers
-- so basic-role permission sets can be derived (rather than each service's
-- seed job overwriting the whole set). The column defaults to 'admin' (the
-- superset); each service's RegisterPermission call sets its own keys to the
-- correct tier (bit_index is never touched by tier updates).
ALTER TABLE permissions ADD COLUMN tier TEXT NOT NULL DEFAULT 'admin' CHECK (tier IN ('reader', 'writer', 'admin'));
