package projectrepo

import (
	"context"
	"fmt"
)

// OrganizationIDs returns project id -> organization id for the given ids.
// Projects with no row are left out. A DELETED tombstone keeps its
// organization_id, so it still resolves: usage recorded before the deletion
// belongs to that Organization. ids must be canonical UUIDs (the caller
// validates); it is not paginated, so the caller bounds the batch size.
func (r *ProjectRepository) OrganizationIDs(ctx context.Context, ids []string) (map[string]string, error) {
	rows, err := r.db.Query(ctx,
		`SELECT id::text, organization_id FROM projects WHERE id = ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, fmt.Errorf("projectrepo: organization ids: %w", err)
	}
	defer rows.Close()

	out := make(map[string]string, len(ids))
	for rows.Next() {
		var id, org string
		if err := rows.Scan(&id, &org); err != nil {
			return nil, fmt.Errorf("projectrepo: scan organization id: %w", err)
		}
		out[id] = org
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("projectrepo: organization ids: %w", err)
	}
	return out, nil
}

// ListProjectIdsByOrganization returns up to pageSize ids of the Projects owned
// by organizationID, deleted ones included, ordered by id and starting after
// pageToken (the previous page's last id, "" for the first page). The returned
// token is "" on the last page (ADR-0139).
func (r *ProjectRepository) ListProjectIdsByOrganization(ctx context.Context, organizationID string, pageSize int, pageToken string) (ids []string, nextPageToken string, err error) {
	rows, err := r.db.Query(ctx,
		`SELECT id::text FROM projects WHERE organization_id = $1 AND ($3 = '' OR id > $3::uuid) ORDER BY id LIMIT $2`,
		organizationID, pageSize, pageToken)
	if err != nil {
		return nil, "", fmt.Errorf("projectrepo: list project ids by organization: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, "", fmt.Errorf("projectrepo: scan project id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("projectrepo: list project ids by organization: %w", err)
	}
	if len(ids) == pageSize && pageSize > 0 {
		nextPageToken = ids[len(ids)-1]
	}
	return ids, nextPageToken, nil
}
