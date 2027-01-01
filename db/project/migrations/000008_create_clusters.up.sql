-- ADR-0097: the execution platform scales by running several workload
-- clusters; a Project is placed on exactly one of them at creation time
-- (immutable) and every Environment/Application in it lives there.
--
-- clusters is the registry. Rows are registered by configuration (the
-- project-admin startup sync), which owns arch and the endpoints; the state,
-- the lines and the acceptance check are owned by this table and changed
-- through the Operator API (ADR-0146). The seeded "default" row is the
-- single-cluster minimal setup: Platform and workload cluster are the same
-- cluster, and the startup sync fills in its endpoints.
CREATE TABLE clusters (
    id TEXT PRIMARY KEY,
    -- arch is the one CPU architecture of the cluster's nodes (ADR-0144).
    -- Buildpacks has amd64 builders only, so clients and services read it to
    -- decide which builds a Project can run.
    arch TEXT NOT NULL CHECK (arch IN ('amd64', 'arm64')),
    -- api_server_url is where admin-side services reach the cluster's
    -- kube-apiserver (per-cluster K8s client).
    api_server_url TEXT NOT NULL DEFAULT '',
    -- oidc_issuer / jwks_url let IAM verify Workload Identity tokens issued by
    -- this cluster (ADR-0097): the JWKS comes from the cluster's public OIDC
    -- discovery endpoint.
    oidc_issuer TEXT NOT NULL DEFAULT '',
    jwks_url TEXT NOT NULL DEFAULT '',
    -- ACTIVE clusters receive new Projects. A STANDBY one is a spare that has
    -- never received any; a DRAINING one keeps its existing Projects but gets
    -- no new ones. A registered cluster starts as STANDBY.
    state TEXT NOT NULL DEFAULT 'STANDBY' CHECK (state IN ('STANDBY', 'ACTIVE', 'DRAINING')),
    -- The passed acceptance check: when it was recorded and a digest of the
    -- connection fields it checked. It counts only while the digest matches
    -- the current fields. 'bundled' marks the seeded cluster, whose check
    -- holds whatever the startup sync fills in; no API can write it.
    verified_at TIMESTAMPTZ,
    verified_fingerprint TEXT NOT NULL DEFAULT '',
    -- When project-admin last activated the cluster by itself (ADR-0146
    -- section 3); the alert that announces it reads this.
    auto_activated_at TIMESTAMPTZ,
    -- The two lines of ADR-0146, counted in units: the sum of the cluster's
    -- live Projects' project_quotas.reserved (Project Service does not know
    -- actual resource counts). One Application is one unit. At
    -- placement_units no new Project is placed here; existing Projects keep
    -- reserving up to capacity_units.
    placement_units INTEGER NOT NULL CHECK (placement_units >= 0),
    capacity_units INTEGER NOT NULL CHECK (capacity_units >= 0),
    -- The same two lines for the number of Functions alone (kind 'function'),
    -- which also count toward the units above.
    function_placement INTEGER NOT NULL CHECK (function_placement >= 0),
    function_capacity INTEGER NOT NULL CHECK (function_capacity >= 0),
    -- position gives fill-first its order: lowest position first.
    position BIGSERIAL NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT clusters_verification_complete CHECK ((verified_at IS NULL) = (verified_fingerprint = '')),
    -- Whether the check is still current is the application's to decide; the
    -- table only refuses an ACTIVE cluster that was never checked.
    CONSTRAINT clusters_active_was_verified CHECK (state <> 'ACTIVE' OR verified_fingerprint <> ''),
    CONSTRAINT clusters_placement_within_capacity CHECK (placement_units <= capacity_units),
    CONSTRAINT clusters_function_placement_within_capacity CHECK (function_placement <= function_capacity)
);

-- Provisional values until the load measurement (ADR-0146).
INSERT INTO clusters (id, arch, state, verified_at, verified_fingerprint,
    placement_units, capacity_units, function_placement, function_capacity)
VALUES ('default', 'amd64', 'ACTIVE', now(), 'bundled', 40000, 50000, 2400, 3000);

-- The default only backfills existing rows (including the seeded internal
-- Project); it is dropped right after so every new Project must be placed
-- explicitly by the fill-first assignment.
ALTER TABLE projects ADD COLUMN cluster_id TEXT NOT NULL DEFAULT 'default' REFERENCES clusters(id);
ALTER TABLE projects ALTER COLUMN cluster_id DROP DEFAULT;

-- project_quotas is what a Project has reserved on its cluster, per kind of
-- resource (ADR-0097). Nothing is reserved at CreateProject: the owning
-- service reserves one unit per resource it creates (ReserveQuota) and hands
-- it back on failure or delete. A Function weighs one unit, like an
-- Application (docs/design/function-design.md 5章); a further kind is one more value here
-- and in projectrepo's known kinds, with no change to the capacity arithmetic.
CREATE TABLE project_quotas (
    project_id UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('application', 'function', 'database', 'kv', 'volume')),
    reserved INTEGER NOT NULL DEFAULT 0 CHECK (reserved >= 0),
    -- The real resource count the last reconciliation saw when it differed from
    -- reserved (NULL when in sync). reserved is only overwritten once the same
    -- count is seen on two passes in a row, so a reservation made around one
    -- pass is not mistaken for a leak.
    drift_observed INTEGER CHECK (drift_observed >= 0),
    PRIMARY KEY (project_id, kind)
);

CREATE INDEX projects_cluster_id_idx ON projects (cluster_id) WHERE state <> 'DELETED';
