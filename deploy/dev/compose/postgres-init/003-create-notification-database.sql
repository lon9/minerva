-- Runs once, on first container init, via Postgres's docker-entrypoint-initdb.d
-- mechanism (docker-compose.yml's postgres service), like
-- 002-create-audit-database.sql. Notification Service's database
-- (notification_events, notification_recipients, notification_reads -
-- notification-service-design.md 5章): a fully separate database/role on the
-- same local Postgres server.
--
-- Existing dev volumes were initialised before this file existed, so it does
-- not run for them: create the role/database once by hand
-- (docs/guides/RUNBOOK.md).
CREATE ROLE notification WITH LOGIN PASSWORD 'notification';
CREATE DATABASE notification OWNER notification;
