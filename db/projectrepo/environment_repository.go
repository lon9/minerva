package projectrepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/lon9/minerva/pkg/managedlabel"
)

// pgUniqueViolation is the SQLSTATE of a UNIQUE constraint violation.
const pgUniqueViolation = "23505"

// nameTakenError returns ErrNameTaken (wrapped) when err is a name UNIQUE
// violation, and nil for any other error. kind names the resource in the
// message ("environment", "project").
func nameTakenError(err error, kind, name string) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
		return fmt.Errorf("%w: %s name %q", ErrNameTaken, kind, name)
	}
	return nil
}

// Environment mirrors one row of the environments table
// (project-service-design.md 4章). It has no permission scope of its own
// (design doc 1章) - a Project's RoleBindings authorize its Environments
// too.
type Environment struct {
	ID        string
	ProjectID string
	Name      string
	// ClusterID is the workload cluster of the owning Project (ADR-0097),
	// carried so a caller that only holds the Environment can pick the
	// cluster without a second lookup.
	ClusterID string
	// ClusterArch is that cluster's CPU architecture (ADR-0144), carried so a
	// caller can tell which builds the Environment can run.
	ClusterArch string
	// Labels holds the reserved paas.dev/managed-by label (ADR-0130 decision 16);
	// never nil after a read.
	Labels    map[string]string
	CreatedAt time.Time
	// UpdatedAt is the etag source of UpdateEnvironment; a rename or a labels
	// change advances it.
	UpdatedAt time.Time
	// TaskID is the Task that owns the Environment (ADR-0157), empty if none.
	TaskID string
}

type EnvironmentRepository struct {
	db querier
}

func NewEnvironmentRepository(db querier) *EnvironmentRepository {
	return &EnvironmentRepository{db: db}
}

// Create inserts a new environments row scoped to projectID and returns it.
// The (project_id, name) UNIQUE constraint (db/project/migrations 000002)
// makes a duplicate name within the same project fail here with ErrNameTaken.
func (r *EnvironmentRepository) Create(ctx context.Context, projectID, name string, labels map[string]string) (Environment, error) {
	var e Environment
	err := r.db.QueryRow(ctx,
		`WITH e AS (
		   INSERT INTO environments (project_id, name, labels) VALUES ($1, $2, $3)
		   RETURNING id, project_id, name, labels, created_at, updated_at, task_id
		 )
		 SELECT e.id, e.project_id, e.name, p.cluster_id, c.arch, e.labels, e.created_at, e.updated_at, COALESCE(e.task_id::text, '')
		 FROM e JOIN projects p ON p.id = e.project_id JOIN clusters c ON c.id = p.cluster_id`,
		projectID, name, managedlabel.OrEmpty(labels),
	).Scan(&e.ID, &e.ProjectID, &e.Name, &e.ClusterID, &e.ClusterArch, &e.Labels, &e.CreatedAt, &e.UpdatedAt, &e.TaskID)
	if err != nil {
		if taken := nameTakenError(err, "environment", name); taken != nil {
			return Environment{}, taken
		}
		return Environment{}, fmt.Errorf("projectrepo: create environment: %w", err)
	}
	return e, nil
}

// CreateOwned is Create for an Environment owned by the Task taskID (ADR-0157).
// The task must be an open, unexpired one of the same Project, else
// ErrTaskNotOpen. FOR SHARE makes a concurrent close wait for this insert, so
// no Environment can be added to a Task that is already being cleaned up.
func (r *EnvironmentRepository) CreateOwned(ctx context.Context, projectID, taskID, name string, labels map[string]string) (Environment, error) {
	var e Environment
	err := r.db.QueryRow(ctx,
		`WITH t AS (
		   SELECT id FROM tasks
		   WHERE id = $4 AND project_id = $1 AND state = 'ACTIVE' AND expire_time > clock_timestamp()
		   FOR SHARE
		 ), e AS (
		   INSERT INTO environments (project_id, name, labels, task_id) SELECT $1, $2, $3, t.id FROM t
		   RETURNING id, project_id, name, labels, created_at, updated_at, task_id
		 )
		 SELECT e.id, e.project_id, e.name, p.cluster_id, c.arch, e.labels, e.created_at, e.updated_at, COALESCE(e.task_id::text, '')
		 FROM e JOIN projects p ON p.id = e.project_id JOIN clusters c ON c.id = p.cluster_id`,
		projectID, name, managedlabel.OrEmpty(labels), taskID,
	).Scan(&e.ID, &e.ProjectID, &e.Name, &e.ClusterID, &e.ClusterArch, &e.Labels, &e.CreatedAt, &e.UpdatedAt, &e.TaskID)
	if err != nil {
		if taken := nameTakenError(err, "environment", name); taken != nil {
			return Environment{}, taken
		}
		if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
			return Environment{}, ErrTaskNotOpen
		}
		return Environment{}, fmt.Errorf("projectrepo: create task environment: %w", err)
	}
	return e, nil
}

// ListByTask returns the Environments the Task owns, ordered by id.
func (r *EnvironmentRepository) ListByTask(ctx context.Context, taskID string) ([]Environment, error) {
	rows, err := r.db.Query(ctx,
		`SELECT e.id, e.project_id, e.name, p.cluster_id, c.arch, e.labels, e.created_at, e.updated_at, COALESCE(e.task_id::text, '')
		 FROM environments e JOIN projects p ON p.id = e.project_id JOIN clusters c ON c.id = p.cluster_id
		 WHERE e.task_id = $1 ORDER BY e.id`,
		taskID,
	)
	if err != nil {
		return nil, fmt.Errorf("projectrepo: list task environments: %w", err)
	}
	defer rows.Close()
	var result []Environment
	for rows.Next() {
		var e Environment
		if err := rows.Scan(&e.ID, &e.ProjectID, &e.Name, &e.ClusterID, &e.ClusterArch, &e.Labels, &e.CreatedAt, &e.UpdatedAt, &e.TaskID); err != nil {
			return nil, fmt.Errorf("projectrepo: scan environment: %w", err)
		}
		result = append(result, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("projectrepo: list task environments: %w", err)
	}
	return result, nil
}

// ListByProject returns every environments row scoped to projectID, ordered
// by id; a non-empty name narrows it to the Environment with that name. Design doc 1章: Environment has no independent scope, so there is
// no pagination concern here - a Project's Environment count is expected to
// stay small (production/staging/etc tags), unlike Project-level lists.
func (r *EnvironmentRepository) ListByProject(ctx context.Context, projectID, name string) ([]Environment, error) {
	rows, err := r.db.Query(ctx,
		`SELECT e.id, e.project_id, e.name, p.cluster_id, c.arch, e.labels, e.created_at, e.updated_at, COALESCE(e.task_id::text, '')
		 FROM environments e JOIN projects p ON p.id = e.project_id JOIN clusters c ON c.id = p.cluster_id
		 WHERE e.project_id = $1 AND ($2 = '' OR e.name = $2) ORDER BY e.id`,
		projectID, name,
	)
	if err != nil {
		return nil, fmt.Errorf("projectrepo: list environments: %w", err)
	}
	defer rows.Close()

	var result []Environment
	for rows.Next() {
		var e Environment
		if err := rows.Scan(&e.ID, &e.ProjectID, &e.Name, &e.ClusterID, &e.ClusterArch, &e.Labels, &e.CreatedAt, &e.UpdatedAt, &e.TaskID); err != nil {
			return nil, fmt.Errorf("projectrepo: scan environment: %w", err)
		}
		result = append(result, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("projectrepo: list environments: %w", err)
	}
	return result, nil
}

// Get returns the environments row for id, with its project_id so callers can
// refuse an environment of a project other than the one a request names.
func (r *EnvironmentRepository) Get(ctx context.Context, id string) (Environment, error) {
	var e Environment
	err := r.db.QueryRow(ctx,
		`SELECT e.id, e.project_id, e.name, p.cluster_id, c.arch, e.labels, e.created_at, e.updated_at, COALESCE(e.task_id::text, '')
		 FROM environments e JOIN projects p ON p.id = e.project_id JOIN clusters c ON c.id = p.cluster_id
		 WHERE e.id = $1`,
		id,
	).Scan(&e.ID, &e.ProjectID, &e.Name, &e.ClusterID, &e.ClusterArch, &e.Labels, &e.CreatedAt, &e.UpdatedAt, &e.TaskID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Environment{}, ErrNotFound
		}
		return Environment{}, fmt.Errorf("projectrepo: get environment: %w", err)
	}
	return e, nil
}

// Update sets an Environment's name and labels and returns it, but only if its updated_at
// is still ifUpdatedAt (the value the caller read), so the etag check and the
// write are one statement. ErrNotFound for an unknown id; ErrStale when the
// Environment changed since it was read; ErrNameTaken when another
// Environment of the same Project has the name (the (project_id, name) UNIQUE
// constraint).
func (r *EnvironmentRepository) Update(ctx context.Context, id, name string, labels map[string]string, ifUpdatedAt time.Time) (Environment, error) {
	var e Environment
	err := r.db.QueryRow(ctx,
		`WITH e AS (
		   UPDATE environments SET name = $2, labels = $3, updated_at = clock_timestamp()
		   WHERE id = $1 AND updated_at = $4
		   RETURNING id, project_id, name, labels, created_at, updated_at, task_id
		 )
		 SELECT e.id, e.project_id, e.name, p.cluster_id, c.arch, e.labels, e.created_at, e.updated_at, COALESCE(e.task_id::text, '')
		 FROM e JOIN projects p ON p.id = e.project_id JOIN clusters c ON c.id = p.cluster_id`,
		id, name, managedlabel.OrEmpty(labels), ifUpdatedAt,
	).Scan(&e.ID, &e.ProjectID, &e.Name, &e.ClusterID, &e.ClusterArch, &e.Labels, &e.CreatedAt, &e.UpdatedAt, &e.TaskID)
	if err == nil {
		return e, nil
	}
	if taken := nameTakenError(err, "environment", name); taken != nil {
		return Environment{}, taken
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Environment{}, fmt.Errorf("projectrepo: update environment: %w", err)
	}
	if _, getErr := r.Get(ctx, id); getErr != nil {
		return Environment{}, getErr
	}
	return Environment{}, ErrStale
}

func (r *EnvironmentRepository) Delete(ctx context.Context, id string) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM environments WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("projectrepo: delete environment: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
