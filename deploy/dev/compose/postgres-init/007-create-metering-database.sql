-- Runs once, on first container init, via Postgres's docker-entrypoint-initdb.d
-- mechanism (docker-compose.yml's postgres service), like
-- 006-create-pubsub-database.sql. Metering Service's database
-- (usage_hourly, usage_daily, usage_samples, collector_runs -
-- metering-service-design.md 5章): a fully separate database/role on the same
-- local Postgres server.
--
-- Existing dev volumes were initialised before this file existed, so it does
-- not run for them: create the role/database once by hand
-- (docs/guides/RUNBOOK.md).
CREATE ROLE metering WITH LOGIN PASSWORD 'metering';
CREATE DATABASE metering OWNER metering;
