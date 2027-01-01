-- Runs once, on first container init, via Postgres's docker-entrypoint-initdb.d
-- mechanism (docker-compose.yml's postgres service), like
-- 005-create-routing-database.sql. PubSub Service's database
-- (pubsub_accounts, pubsub_topics, pubsub_subscriptions, ... -
-- pubsub-service-design.md): a fully separate database/role on the same local
-- Postgres server.
--
-- Existing dev volumes were initialised before this file existed, so it does
-- not run for them: create the role/database once by hand
-- (docs/guides/RUNBOOK.md).
CREATE ROLE pubsub WITH LOGIN PASSWORD 'pubsub';
CREATE DATABASE pubsub OWNER pubsub;
