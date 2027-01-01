-- Runs once, on first container init, via Postgres's docker-entrypoint-initdb.d
-- mechanism (docker-compose.yml's postgres service), like
-- 003-create-notification-database.sql. Organization Service's database
-- (organizations, organization_members - organization-service-design.md
-- 4章/6章): a fully separate database/role on the same local Postgres server.
--
-- Existing dev volumes were initialised before this file existed, so it does
-- not run for them: create the role/database once by hand
-- (docs/guides/RUNBOOK.md).
CREATE ROLE organization WITH LOGIN PASSWORD 'organization';
CREATE DATABASE organization OWNER organization;
