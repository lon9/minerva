-- Runs once, on first container init, via Postgres's docker-entrypoint-initdb.d
-- mechanism (docker-compose.yml's postgres service). POSTGRES_DB/USER/PASSWORD
-- env vars only create ONE database automatically (the "iam" one) - Project
-- Service's own database (project-service-design.md 6章: shares the same
-- Postgres server as IAM in local dev, but as a fully separate
-- database/role) needs this explicit step.
CREATE ROLE project WITH LOGIN PASSWORD 'project';
CREATE DATABASE project OWNER project;
