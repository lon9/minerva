package routingrepo

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// ListByTask returns the live domains taskID owns in the Project.
func (r *CustomDomainRepository) ListByTask(ctx context.Context, projectID, taskID string) ([]CustomDomain, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+customDomainColumns+` FROM custom_domains
		 WHERE project_id = $1 AND task_id = $2 AND task_id <> '' AND state IN `+liveStatesSQL+` ORDER BY id`, projectID, taskID)
	if err != nil {
		return nil, fmt.Errorf("routingrepo: list task domains: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (CustomDomain, error) { return scanCustomDomain(row) })
}
