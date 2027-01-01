-- ADR-0074 Decision 1: a Project is deleted in two steps. DeleteProject moves
-- it to DELETE_REQUESTED (recording delete_requested_at, restorable during the
-- grace period); after the grace period the cascade runs in DELETING, and the
-- row stays as a DELETED tombstone so the Project ID is never reused.
-- Existing rows (including the seeded internal Project) are ACTIVE.
ALTER TABLE projects ADD COLUMN state TEXT NOT NULL DEFAULT 'ACTIVE'
    CHECK (state IN ('ACTIVE', 'DELETE_REQUESTED', 'DELETING', 'DELETED'));
ALTER TABLE projects ADD COLUMN delete_requested_at TIMESTAMPTZ;

-- ADR-0130: a Project's name identifies it within its Organization, so a
-- declarative manifest can refer to it by name. The name is held until the
-- Project is DELETED; the tombstone then releases it for reuse.
CREATE UNIQUE INDEX projects_organization_name_key ON projects (organization_id, name)
    WHERE state <> 'DELETED';
