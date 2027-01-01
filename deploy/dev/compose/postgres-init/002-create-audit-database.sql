-- Runs once, on first container init, via Postgres's docker-entrypoint-initdb.d
-- mechanism (docker-compose.yml's postgres service), like
-- 001-create-project-database.sql. Audit Log Service's metadata database
-- (retention policies, archive runs, ClickHouse migration state -
-- audit-log-design.md 4章/7章): a fully separate database/role on the same
-- local Postgres server. The audit *events* live in ClickHouse, not here.
--
-- Existing dev volumes were initialised before this file existed, so it does
-- not run for them: create the role/database once by hand
-- (docs/guides/RUNBOOK.md, "Audit Log Service").
CREATE ROLE audit WITH LOGIN PASSWORD 'audit';
CREATE DATABASE audit OWNER audit;
