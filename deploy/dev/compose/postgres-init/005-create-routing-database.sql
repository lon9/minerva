-- Runs once, on first container init, via Postgres's docker-entrypoint-initdb.d
-- mechanism (docker-compose.yml's postgres service), like
-- 004-create-organization-database.sql. Routing Service's database
-- (custom_domains, blocked_hostnames - routing-service-design.md): a fully
-- separate database/role on the same local Postgres server.
--
-- Existing dev volumes were initialised before this file existed, so it does
-- not run for them: create the role/database once by hand
-- (docs/guides/RUNBOOK.md).
CREATE ROLE routing WITH LOGIN PASSWORD 'routing';
CREATE DATABASE routing OWNER routing;
