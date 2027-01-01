-- Runs once, on first container init, like 009-create-secret-database.sql. The
-- manifest service's database (registered templates, manifest-service-design.md):
-- a fully separate database/role on the same local Postgres server.
--
-- Existing dev volumes were initialised before this file existed, so it does
-- not run for them: create the role/database once by hand (docs/guides/RUNBOOK.md).
CREATE ROLE manifest WITH LOGIN PASSWORD 'manifest';
CREATE DATABASE manifest OWNER manifest;
