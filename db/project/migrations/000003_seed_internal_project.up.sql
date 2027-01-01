-- Seeds the fixed-ID "internal Project" ADR-0025 Decision 1 introduces as
-- the home of internal system ServiceAccounts (Project Service, Audit Log
-- Service, ...) - no schema change to projects (no is_system column, a
-- deliberate YAGNI judgment: this row appearing in an ordinary project
-- listing is accepted as harmless, ADR-0025 Decision 1/Risks). Its id
-- already matches cmd/iam-admin's own
-- bootstrapProjectServiceAccountPlaceholderProjectID constant, so Project
-- Service's own bootstrapped ServiceAccount was already homed here before
-- this row existed - this migration just makes that placeholder id a real
-- Project row.
--
-- ADR-0058's 2026-09-25 追記 homes it in the reserved fixed "platform
-- organization" id, mirroring the internal Project's own fixed-id
-- convention (ADR-0025 Decision 1).
INSERT INTO projects (id, name, created_by, organization_id)
VALUES ('00000000-0000-0000-0000-000000000000', 'internal', 'system', '00000000-0000-0000-0000-000000000001')
ON CONFLICT (id) DO NOTHING;
