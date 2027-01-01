package repo

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/jackc/pgx/v5"
)

// ProjectServiceEnablementRepository backs project_service_enablements, IAM's
// copy of each Project's enabled services (ADR-0100). Authz reads it at
// cache-miss time to drop the permissions of OPT_IN services a Project has not
// enabled.
type ProjectServiceEnablementRepository struct {
	db querier
}

func NewProjectServiceEnablementRepository(db querier) *ProjectServiceEnablementRepository {
	return &ProjectServiceEnablementRepository{db: db}
}

// Apply stores services as projectID's enabled set unless a newer version is
// already held, so redelivered and reordered events are harmless. An equal
// version rewrites the same values. An empty services disables everything.
func (r *ProjectServiceEnablementRepository) Apply(ctx context.Context, projectID string, services []string, version int64) error {
	if services == nil {
		services = []string{}
	}
	_, err := r.db.Exec(ctx,
		`INSERT INTO project_service_enablements (project_id, enabled_services, services_version)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (project_id) DO UPDATE
		   SET enabled_services = EXCLUDED.enabled_services, services_version = EXCLUDED.services_version, updated_at = now()
		 WHERE project_service_enablements.services_version <= EXCLUDED.services_version`,
		projectID, services, version)
	if err != nil {
		return fmt.Errorf("repo: apply project service enablements %s: %w", projectID, err)
	}
	return nil
}

// GetEnabled returns the sorted services enabled on projectID. A Project IAM
// has received nothing for has enabled none, which is not an error.
func (r *ProjectServiceEnablementRepository) GetEnabled(ctx context.Context, projectID string) ([]string, error) {
	var services []string
	err := r.db.QueryRow(ctx,
		`SELECT enabled_services FROM project_service_enablements WHERE project_id = $1`, projectID,
	).Scan(&services)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("repo: get enabled services %s: %w", projectID, err)
	}
	sort.Strings(services)
	return services, nil
}

// GetVersion returns the services_version IAM has applied for projectID; found
// is false for a Project IAM has received nothing for.
func (r *ProjectServiceEnablementRepository) GetVersion(ctx context.Context, projectID string) (version int64, found bool, err error) {
	err = r.db.QueryRow(ctx,
		`SELECT services_version FROM project_service_enablements WHERE project_id = $1`, projectID).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("repo: get applied services version %s: %w", projectID, err)
	}
	return version, true, nil
}
