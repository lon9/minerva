-- environments is a Project-owned sub-resource with no independent
-- permission scope of its own (project-service-design.md 1章): a Project's
-- RoleBindings authorize its Environments too, so there is no separate
-- authorization concept here. ON DELETE CASCADE mirrors design doc 4章's
-- "Project削除時、配下のEnvironmentはカスケード削除する".
CREATE TABLE environments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id UUID NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- updated_at backs the etag of UpdateEnvironment (ADR-0130); a rename
    -- or a labels change advances it. clock_timestamp() so two writes in one
    -- transaction still differ.
    updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    -- labels holds the reserved paas.dev/managed-by label only (ADR-0130
    -- decision 16); the service validates the keys.
    labels JSONB NOT NULL DEFAULT '{}'::jsonb,
    UNIQUE (project_id, name)
);
