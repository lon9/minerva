-- Runs once, on first container init, like 008-create-ai-database.sql. Secret
-- Service's database (secrets, secret_versions, secret_key_usage -
-- secret-service-design.md): a fully separate database/role on the same local
-- Postgres server.
--
-- Existing dev volumes were initialised before this file existed, so it does
-- not run for them: create the role/database once by hand (docs/guides/RUNBOOK.md).
CREATE ROLE secret WITH LOGIN PASSWORD 'secret';
CREATE DATABASE secret OWNER secret;
