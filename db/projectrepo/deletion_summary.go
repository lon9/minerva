package projectrepo

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"
)

// ErrInvalidPageToken is returned by ListDeletions for a page_token that is
// not one it issued.
var ErrInvalidPageToken = errors.New("projectrepo: invalid page_token")

// TaskCounts is the number of a Project's deletion tasks in each state.
type TaskCounts struct {
	Pending, InProgress, Done, Failed, Skipped int
}

// DeletionSummary is one Project's row in the operator's deletion list
// (ADR-0077 Decision 1): where it stands and how far its cascade got.
type DeletionSummary struct {
	ID                string
	Name              string
	State             ProjectState
	DeleteRequestedAt *time.Time
	Counts            TaskCounts
}

// ListDeletions returns the Projects in one of states, ordered by id, each
// with its deletion tasks counted per state (all zero before the cascade has
// snapshotted its destinations). pageToken is the previous page's
// nextPageToken; the next one is empty on the last page.
func (r *ProjectRepository) ListDeletions(ctx context.Context, states []ProjectState, pageSize int, pageToken string) (summaries []DeletionSummary, nextPageToken string, err error) {
	if pageToken != "" {
		if _, err := uuid.Parse(pageToken); err != nil {
			return nil, "", ErrInvalidPageToken
		}
	}
	names := make([]string, len(states))
	for i, s := range states {
		names[i] = string(s)
	}
	rows, err := r.db.Query(ctx,
		`SELECT p.id, p.name, p.state, p.delete_requested_at,
		        count(*) FILTER (WHERE t.state = 'PENDING'),
		        count(*) FILTER (WHERE t.state = 'IN_PROGRESS'),
		        count(*) FILTER (WHERE t.state = 'DONE'),
		        count(*) FILTER (WHERE t.state = 'FAILED'),
		        count(*) FILTER (WHERE t.state = 'SKIPPED')
		 FROM projects p LEFT JOIN project_deletion_tasks t ON t.project_id = p.id
		 WHERE p.state = ANY($1) AND ($3 = '' OR p.id > $3::uuid)
		 GROUP BY p.id ORDER BY p.id LIMIT $2`,
		names, pageSize+1, pageToken)
	if err != nil {
		return nil, "", fmt.Errorf("projectrepo: list deletions: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var s DeletionSummary
		c := &s.Counts
		if err := rows.Scan(&s.ID, &s.Name, &s.State, &s.DeleteRequestedAt, &c.Pending, &c.InProgress, &c.Done, &c.Failed, &c.Skipped); err != nil {
			return nil, "", fmt.Errorf("projectrepo: scan deletion summary: %w", err)
		}
		summaries = append(summaries, s)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("projectrepo: list deletions: %w", err)
	}
	// One row past the page tells a full last page from a page with more after it.
	if pageSize > 0 && len(summaries) > pageSize {
		summaries = summaries[:pageSize]
		nextPageToken = summaries[pageSize-1].ID
	}
	return summaries, nextPageToken, nil
}
