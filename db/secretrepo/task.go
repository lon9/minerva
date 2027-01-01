package secretrepo

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// ListByTask returns the secrets taskID owns in the Project that are not
// deleted yet.
func (r *Repository) ListByTask(ctx context.Context, projectID, taskID string) ([]Secret, error) {
	rows, err := r.db.Query(ctx,
		`SELECT `+secretColumns+` FROM secrets
		 WHERE project_id = $1 AND task_id = $2 AND task_id <> '' AND delete_time IS NULL ORDER BY secret_id`, projectID, taskID)
	if err != nil {
		return nil, fmt.Errorf("secretrepo: list task secrets: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Secret, error) { return scanSecret(row) })
}
