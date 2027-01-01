-- REL-016: CreateProject inserts the row, then grants the Owner and enables the core services in
-- other services. A stop between those steps used to leave a Project nobody can use. The row is
-- now created with provisioning = true and cleared once every step has run; a reconciler re-runs
-- the (idempotent) steps for rows that stay provisioning past a grace period.
ALTER TABLE projects ADD COLUMN provisioning BOOLEAN NOT NULL DEFAULT false;
CREATE INDEX projects_provisioning_idx ON projects (created_at) WHERE provisioning;
