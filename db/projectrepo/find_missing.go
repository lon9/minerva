package projectrepo

import (
	"context"
	"fmt"
)

// FindMissingProjectIDs returns the ids (in input order) that have no projects
// row or whose row is already DELETED - the tombstone state, which for ADR-0082's
// orphan report counts as gone. ids must be canonical UUIDs (the caller
// validates); it is not paginated, so the caller bounds the batch size.
func (r *ProjectRepository) FindMissingProjectIDs(ctx context.Context, ids []string) ([]string, error) {
	return findMissing(ctx, r.db, "projects", "AND t.state <> 'DELETED'", ids)
}

// FindMissingEnvironmentIDs returns the ids (in input order) that have no
// environments row.
func (r *EnvironmentRepository) FindMissingEnvironmentIDs(ctx context.Context, ids []string) ([]string, error) {
	return findMissing(ctx, r.db, "environments", "", ids)
}

// findMissing runs the anti-join shared by both lookups. table and extraCond
// are package-internal constants, never caller input.
func findMissing(ctx context.Context, db querier, table, extraCond string, ids []string) ([]string, error) {
	rows, err := db.Query(ctx,
		`SELECT i.id::text FROM unnest($1::uuid[]) WITH ORDINALITY AS i(id, ord)
		 WHERE NOT EXISTS (SELECT 1 FROM `+table+` t WHERE t.id = i.id `+extraCond+`)
		 ORDER BY i.ord`,
		ids,
	)
	if err != nil {
		return nil, fmt.Errorf("projectrepo: find missing in %s: %w", table, err)
	}
	defer rows.Close()

	var missing []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("projectrepo: scan missing %s id: %w", table, err)
		}
		missing = append(missing, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("projectrepo: find missing in %s: %w", table, err)
	}
	return missing, nil
}
