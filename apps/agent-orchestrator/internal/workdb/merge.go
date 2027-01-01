package workdb

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// Watched implements work.Store. The order is random for the reason that Unmerged has.
func (s *Store) Watched(ctx context.Context) ([]work.Watched, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, pull_request_url, coalesce(publication->'pull_request'->>'Title', ''), merged_commit,
			extract(epoch FROM now() - merge_time)::float8
		FROM works WHERE watching ORDER BY random() LIMIT $1`, maxFollowed)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (watched work.Watched, err error) {
		var url string
		var age float64
		err = row.Scan(&watched.WorkID, &url, &watched.Title, &watched.Commit, &age)
		watched.PullRequest, watched.Age = work.PullRequestNumber(url), time.Duration(age*float64(time.Second))
		return watched, err
	})
}

// MergingStopped implements work.Store.
func (s *Store) MergingStopped(ctx context.Context) (stopped bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT merging_stopped <> '' FROM control`).Scan(&stopped)
	return stopped, err
}

// SettleWatch implements work.Store.
func (s *Store) SettleWatch(ctx context.Context, id string, verdict work.Verdict) error {
	return s.locked(ctx, func(tx pgx.Tx, _ bool) error {
		if _, err := tx.Exec(ctx, `UPDATE works SET watching = false, revert_url = $2 WHERE id = $1`, id, verdict.RevertURL); err != nil {
			return err
		}
		if verdict.Stop == "" {
			return nil
		}
		_, err := tx.Exec(ctx, `UPDATE control SET merging_stopped = $1`, verdict.Stop)
		return err
	})
}
