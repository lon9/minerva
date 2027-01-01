-- Runs once, on first container init, via Postgres's docker-entrypoint-initdb.d
-- mechanism (docker-compose.yml's postgres service), like
-- 007-create-metering-database.sql. AI Service's database (ai_credentials,
-- ai_usage_daily, ai_runs - ai-service-design.md): a fully separate
-- database/role on the same local Postgres server.
--
-- Existing dev volumes were initialised before this file existed, so it does
-- not run for them: create the role/database once by hand (docs/guides/RUNBOOK.md).
CREATE ROLE ai WITH LOGIN PASSWORD 'ai';
CREATE DATABASE ai OWNER ai;
