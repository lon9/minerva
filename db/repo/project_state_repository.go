package repo

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// ProjectState is IAM's copy of one Project's lifecycle state (ADR-0090),
// as last received from Project Service over the event bus.
type ProjectState struct {
	ProjectID string
	State     string
	Version   int64
}

// ProjectStateRepository backs project_states. Authz reads it at cache-miss
// time to mask permissions of Projects being deleted.
type ProjectStateRepository struct {
	db querier
}

func NewProjectStateRepository(db querier) *ProjectStateRepository {
	return &ProjectStateRepository{db: db}
}

// Apply stores state for projectID unless a newer version is already held, so
// redelivered and reordered events are harmless. An equal version rewrites the
// same values.
func (r *ProjectStateRepository) Apply(ctx context.Context, projectID, state string, version int64) error {
	_, err := r.db.Exec(ctx,
		`INSERT INTO project_states (project_id, state, state_version)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (project_id) DO UPDATE
		   SET state = EXCLUDED.state, state_version = EXCLUDED.state_version, updated_at = now()
		 WHERE project_states.state_version <= EXCLUDED.state_version`,
		projectID, state, version)
	if err != nil {
		return fmt.Errorf("repo: apply project state %s: %w", projectID, err)
	}
	return nil
}

// Get returns the stored state, or ErrNotFound when none has been received
// (the Project is then treated as ACTIVE).
func (r *ProjectStateRepository) Get(ctx context.Context, projectID string) (ProjectState, error) {
	s := ProjectState{ProjectID: projectID}
	err := r.db.QueryRow(ctx,
		`SELECT state, state_version FROM project_states WHERE project_id = $1`, projectID,
	).Scan(&s.State, &s.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return ProjectState{}, ErrNotFound
	}
	if err != nil {
		return ProjectState{}, fmt.Errorf("repo: get project state %s: %w", projectID, err)
	}
	return s, nil
}
