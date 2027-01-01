package projectrepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/lon9/minerva/pkg/etag"
)

// Project mirrors one row of the projects table (project-service-design.md
// 4章).
type Project struct {
	ID        string
	Name      string
	CreatedBy string
	// OrganizationID is the Organization this Project belongs to (required,
	// immutable, no FK - ADR-0058 Decision 3, db/project/migrations 000005).
	OrganizationID string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	// State is the lifecycle state (ADR-0074 Decision 1); DeleteRequestedAt is
	// set from DELETE_REQUESTED onward and cleared again by Undelete.
	State             ProjectState
	DeleteRequestedAt *time.Time
	// StateVersion increases by one on every lifecycle transition (ADR-0090
	// Decision 3); consumers of ProjectStateChanged order and dedupe by it.
	StateVersion int64
	// ClusterID is the workload cluster the Project is placed on (ADR-0097),
	// chosen once at Create and never changed.
	ClusterID string
	// ClusterArch is that cluster's CPU architecture (ADR-0144), read from the
	// cluster registry rather than stored on the Project.
	ClusterArch string
	// Provisioning is true from Create until the creator has run every follow-up step in
	// other services (Owner grant, core services); see MarkProvisioned (REL-016).
	Provisioning bool
}

// ErrNoClusterCapacity is returned by Create when no ACTIVE cluster has room
// for another Project's quota.
var ErrNoClusterCapacity = errors.New("projectrepo: no workload cluster has capacity for a new project")

// ProjectState is a Project's lifecycle state (ADR-0074 Decision 1).
type ProjectState string

const (
	StateActive          ProjectState = "ACTIVE"
	StateDeleteRequested ProjectState = "DELETE_REQUESTED"
	StateDeleting        ProjectState = "DELETING"
	StateDeleted         ProjectState = "DELETED"
)

// ErrInvalidState is returned when a lifecycle transition is not allowed from
// the Project's current state.
var ErrInvalidState = errors.New("projectrepo: invalid project state for this transition")

// projectColumns is the SELECT/RETURNING list scanProject reads.
const projectColumns = `id, name, created_by, organization_id, created_at, updated_at, state, delete_requested_at, state_version, cluster_id, provisioning,
	(SELECT arch FROM clusters WHERE clusters.id = projects.cluster_id)`

func scanProject(row pgx.Row) (Project, error) {
	var p Project
	err := row.Scan(&p.ID, &p.Name, &p.CreatedBy, &p.OrganizationID, &p.CreatedAt, &p.UpdatedAt, &p.State, &p.DeleteRequestedAt, &p.StateVersion, &p.ClusterID, &p.Provisioning, &p.ClusterArch)
	return p, err
}

type ProjectRepository struct {
	db querier
}

func NewProjectRepository(db querier) *ProjectRepository {
	return &ProjectRepository{db: db}
}

// Create inserts a new projects row and returns it, including the
// server-generated id/created_at/updated_at. organizationID is required
// (ADR-0058 Decision 3/4) - Service.CreateProject verifies caller membership
// in it via OrganizationPlatformAdminService.CheckMembership before calling
// Create.
//
// The Project is placed on the first ACTIVE cluster (registration order)
// that is below both of its placement lines (units and Functions, ADR-0146) -
// the fill-first assignment of ADR-0097 - in the same statement as the INSERT.
// Nothing is reserved here; services reserve per resource (QuotaRepository),
// up to the higher reservation lines. The lines are soft targets, so
// concurrent Creates can overshoot them; that is not worth a lock.
// ErrNoClusterCapacity when every ACTIVE cluster is at a placement line.
func (r *ProjectRepository) Create(ctx context.Context, name, createdBy, organizationID string) (Project, error) {
	p, err := scanProject(r.db.QueryRow(ctx,
		`WITH target AS (
		   SELECT c.id FROM clusters c
		   CROSS JOIN LATERAL (
		     SELECT COALESCE(SUM(q.reserved), 0) AS units,
		       COALESCE(SUM(q.reserved) FILTER (WHERE q.kind = 'function'), 0) AS functions
		     FROM project_quotas q
		     JOIN projects p ON p.id = q.project_id
		     WHERE p.cluster_id = c.id AND p.state <> 'DELETED') used
		   WHERE c.state = 'ACTIVE'
		     AND used.units < c.placement_units
		     AND used.functions < c.function_placement
		   ORDER BY c.position LIMIT 1)
		 INSERT INTO projects (name, created_by, organization_id, cluster_id, provisioning)
		 SELECT $1, $2, $3, target.id, true FROM target
		 RETURNING `+projectColumns,
		name, createdBy, organizationID,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, ErrNoClusterCapacity
	}
	if taken := nameTakenError(err, "project", name); taken != nil {
		return Project{}, taken
	}
	if err != nil {
		return Project{}, fmt.Errorf("projectrepo: create project: %w", err)
	}
	return p, nil
}

// MarkProvisioned clears the provisioning flag once the creator's follow-up steps have all
// run. It is idempotent and does not bump updated_at or the state version.
func (r *ProjectRepository) MarkProvisioned(ctx context.Context, id string) error {
	if _, err := r.db.Exec(ctx, `UPDATE projects SET provisioning = false WHERE id = $1`, id); err != nil {
		return fmt.Errorf("projectrepo: mark project provisioned: %w", err)
	}
	return nil
}

// ListProvisioning returns ACTIVE Projects still flagged provisioning that were created before
// createdBefore, oldest first. Younger rows may belong to a Create that is still in flight.
func (r *ProjectRepository) ListProvisioning(ctx context.Context, createdBefore time.Time) ([]Project, error) {
	return r.listProjects(ctx, "list provisioning projects",
		`WHERE provisioning AND state = 'ACTIVE' AND created_at < $1 ORDER BY created_at, id`, createdBefore)
}

// UpdateName renames an ACTIVE Project and returns it. A rename is not a
// lifecycle transition, so state_version is left alone. ErrNotFound for an
// unknown id, ErrInvalidState for a Project that is not ACTIVE, ErrNameTaken
// when another live Project of the Organization has the name. The rename happens
// only while the name is still expectedName (etag.ErrMismatch otherwise), so the
// etag check of the caller and this write are one atomic step.
func (r *ProjectRepository) UpdateName(ctx context.Context, id, name, expectedName string) (Project, error) {
	p, err := scanProject(r.db.QueryRow(ctx,
		`UPDATE projects SET name = $2, updated_at = now() WHERE id = $1 AND state = 'ACTIVE' AND name = $3 RETURNING `+projectColumns,
		id, name, expectedName,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		if current, getErr := r.Get(ctx, id); getErr == nil && current.State == StateActive {
			return Project{}, etag.ErrMismatch
		}
		return Project{}, r.transitionFailure(ctx, id, "")
	}
	if taken := nameTakenError(err, "project", name); taken != nil {
		return Project{}, taken
	}
	if err != nil {
		return Project{}, fmt.Errorf("projectrepo: update project name: %w", err)
	}
	return p, nil
}

func (r *ProjectRepository) Get(ctx context.Context, id string) (Project, error) {
	p, err := scanProject(r.db.QueryRow(ctx, `SELECT `+projectColumns+` FROM projects WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	if err != nil {
		return Project{}, fmt.Errorf("projectrepo: get project: %w", err)
	}
	return p, nil
}

// List returns up to pageSize Projects whose organization_id is in
// organizationIDs, ordered by id, starting after pageToken (the previous
// page's last id, or "" for the first page). The returned nextPageToken is
// "" once the last page has been reached. ADR-0058 Decision 5: replaces the
// former unconditional "return every Project" YAGNI placeholder
// (project-service-design.md 5章/8章) - Service.ListProjects resolves the
// caller's organizationIDs via
// OrganizationPlatformAdminService.ListOrganizationIDsForPrincipal and
// passes them straight through. A nil/empty organizationIDs (a caller
// belonging to no Organization) returns no rows - `= ANY($1)` against an
// empty/nil array matches nothing, the same fail-closed default as ADR-0058's
// 2026-09-25 追記, rather than falling back to "every Project". This also
// resolves ADR-0025's 2026-09-22 追記 (the seeded internal Project, whose
// organization_id migration 000005 backfilled to the reserved platform
// organization id, no longer appears in an ordinary tenant's result since no
// ordinary tenant belongs to that Organization).
func (r *ProjectRepository) List(ctx context.Context, organizationIDs []string, pageSize int, pageToken string) (projects []Project, nextPageToken string, err error) {
	rows, err := r.db.Query(ctx,
		`SELECT `+projectColumns+` FROM projects
		 WHERE organization_id = ANY($1) AND ($3 = '' OR id > $3::uuid) ORDER BY id LIMIT $2`,
		organizationIDs, pageSize, pageToken,
	)
	if err != nil {
		return nil, "", fmt.Errorf("projectrepo: list projects: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, "", fmt.Errorf("projectrepo: scan project: %w", err)
		}
		projects = append(projects, p)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("projectrepo: list projects: %w", err)
	}

	if len(projects) == pageSize && pageSize > 0 {
		nextPageToken = projects[len(projects)-1].ID
	}
	return projects, nextPageToken, nil
}

// Delete removes the projects row identified by id. Its environments are
// removed automatically by ON DELETE CASCADE (db/project/migrations
// 000002).
func (r *ProjectRepository) Delete(ctx context.Context, id string) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM projects WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("projectrepo: delete project: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RequestDeletion moves an ACTIVE Project to DELETE_REQUESTED at requestedAt
// (ADR-0074 Decision 1). It is idempotent: a Project already DELETE_REQUESTED
// keeps its original timestamp, so a retry cannot extend the grace period.
// From DELETING/DELETED it returns ErrInvalidState.
func (r *ProjectRepository) RequestDeletion(ctx context.Context, id string, requestedAt time.Time) error {
	tag, err := r.db.Exec(ctx,
		`UPDATE projects SET state = 'DELETE_REQUESTED', delete_requested_at = $2, state_version = state_version + 1, updated_at = now()
		 WHERE id = $1 AND state = 'ACTIVE'`, id, requestedAt)
	if err != nil {
		return fmt.Errorf("projectrepo: request project deletion: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	return r.transitionFailure(ctx, id, StateDeleteRequested)
}

// Undelete restores a DELETE_REQUESTED Project to ACTIVE. Any other state
// returns ErrInvalidState - in particular restoration is impossible once the
// cascade has started (DELETING).
func (r *ProjectRepository) Undelete(ctx context.Context, id string) error {
	return r.transition(ctx, id, StateDeleteRequested, `state = 'ACTIVE', delete_requested_at = NULL`)
}

// MarkDeleting moves a DELETE_REQUESTED Project to DELETING (grace period
// expired, cascade starting).
func (r *ProjectRepository) MarkDeleting(ctx context.Context, id string) error {
	return r.transition(ctx, id, StateDeleteRequested, `state = 'DELETING'`)
}

// MarkDeleted moves a DELETING Project to the DELETED tombstone (every
// cascade task finished). The row is kept so the Project ID is never reused.
func (r *ProjectRepository) MarkDeleted(ctx context.Context, id string) error {
	return r.transition(ctx, id, StateDeleting, `state = 'DELETED'`)
}

// ListDeletionExpired returns the DELETE_REQUESTED Projects whose request is
// at or before cutoff (now minus the grace period), oldest first.
func (r *ProjectRepository) ListDeletionExpired(ctx context.Context, cutoff time.Time) ([]Project, error) {
	return r.listProjects(ctx, "list expired deletion requests",
		`WHERE state = 'DELETE_REQUESTED' AND delete_requested_at <= $1 ORDER BY delete_requested_at, id`, cutoff)
}

// ListDeleting returns every Project whose deletion cascade is running.
func (r *ProjectRepository) ListDeleting(ctx context.Context) ([]Project, error) {
	return r.listProjects(ctx, "list deleting projects", `WHERE state = 'DELETING' ORDER BY id`)
}

// listProjects runs SELECT projectColumns FROM projects <clause> (a trusted,
// constant WHERE/ORDER BY tail) and scans every row.
func (r *ProjectRepository) listProjects(ctx context.Context, what, clause string, args ...any) ([]Project, error) {
	rows, err := r.db.Query(ctx, `SELECT `+projectColumns+` FROM projects `+clause, args...)
	if err != nil {
		return nil, fmt.Errorf("projectrepo: %s: %w", what, err)
	}
	defer rows.Close()

	var projects []Project
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, fmt.Errorf("projectrepo: scan project: %w", err)
		}
		projects = append(projects, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("projectrepo: %s: %w", what, err)
	}
	return projects, nil
}

// transition applies set (a trusted, constant SQL assignment list) when the
// Project is currently in from; otherwise it reports ErrNotFound or
// ErrInvalidState.
func (r *ProjectRepository) transition(ctx context.Context, id string, from ProjectState, set string) error {
	tag, err := r.db.Exec(ctx, `UPDATE projects SET `+set+`, state_version = state_version + 1, updated_at = now() WHERE id = $1 AND state = $2`, id, string(from))
	if err != nil {
		return fmt.Errorf("projectrepo: transition project state: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	return r.transitionFailure(ctx, id, "")
}

// transitionFailure explains a zero-row UPDATE: no such Project, or a Project
// in a state the transition does not allow. okState, when non-empty, is a
// state that counts as already satisfied (idempotent success).
func (r *ProjectRepository) transitionFailure(ctx context.Context, id string, okState ProjectState) error {
	p, err := r.Get(ctx, id)
	if err != nil {
		return err
	}
	if okState != "" && p.State == okState {
		return nil
	}
	return fmt.Errorf("%w: project %s is %s", ErrInvalidState, id, p.State)
}

// ListUnpublished returns up to limit Projects whose latest state has not been
// published yet (state_version > published_version), oldest change first
// (ADR-0090 Decision 3). A Project that never changed state has nothing to
// publish: consumers treat an unknown Project as ACTIVE.
func (r *ProjectRepository) ListUnpublished(ctx context.Context, limit int) ([]Project, error) {
	return r.listProjects(ctx, "list unpublished projects",
		`WHERE state_version > published_version ORDER BY updated_at, id LIMIT $1`, limit)
}

// MarkPublished records that version of the Project's state reached the event
// bus. It never moves backwards, so a late acknowledgement of an older version
// cannot re-queue the Project; a newer state_version stays listed.
func (r *ProjectRepository) MarkPublished(ctx context.Context, id string, version int64) error {
	_, err := r.db.Exec(ctx,
		`UPDATE projects SET published_version = $2 WHERE id = $1 AND published_version < $2`, id, version)
	if err != nil {
		return fmt.Errorf("projectrepo: mark project published: %w", err)
	}
	return nil
}

// ListStateChanged returns every Project outside the ACTIVE state and every
// Project whose state ever changed (state_version > 0), the input of the
// periodic reconciliation republish (ADR-0090 Decision 3). A Project that went
// back to ACTIVE is included: if that ACTIVE message is lost, consumers would
// otherwise keep treating the Project as suspended or deleting. A Project that
// never changed state has nothing to publish (consumers treat it as ACTIVE).
func (r *ProjectRepository) ListStateChanged(ctx context.Context) ([]Project, error) {
	return r.listProjects(ctx, "list projects with a state change", `WHERE state <> 'ACTIVE' OR state_version > 0 ORDER BY id`)
}
