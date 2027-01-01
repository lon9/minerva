package workdb

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// reviewPeriod is how long after the work has ended its pull request is looked at.
const reviewPeriod = 14 * 24 * time.Hour

// Reviewed implements work.Store. The order is random for the reason that Unmerged has.
func (s *Store) Reviewed(ctx context.Context) ([]work.Reviewed, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+workColumns+`,
			coalesce((SELECT array_agg(review) FROM revisions, unnest(reviews) AS review WHERE work_id = works.id), '{}') FROM works
		WHERE review_until > now() AND merge_time IS NULL ORDER BY random() LIMIT $1`, maxFollowed)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (reviewed work.Reviewed, err error) {
		reviewed.Work, err = scanWork(row, &reviewed.Seen)
		return reviewed, err
	})
}

// Revise implements work.Store. What the runs before have used is set aside: a person asked for more.
func (s *Store) Revise(ctx context.Context, id string, reviews []int64, revision work.Revision) error {
	tooMany := false
	err := s.locked(ctx, func(tx pgx.Tx, paused bool) error {
		if paused {
			return work.ErrTaken
		}
		var count int
		err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM revisions WHERE work_id = works.id) FROM works
			WHERE id = $1 AND review_until > now() AND merge_time IS NULL
				AND NOT EXISTS (SELECT FROM revisions WHERE work_id = works.id AND reviews && $2)`, id, reviews).Scan(&count)
		if errors.Is(err, pgx.ErrNoRows) {
			return work.ErrTaken
		}
		if err != nil {
			return err
		}
		if tooMany = count >= work.MaxRevisions; tooMany {
			if _, err := tx.Exec(ctx, `UPDATE works SET review_until = NULL WHERE id = $1`, id); err != nil {
				return err
			}
			return plan(ctx, tx, id, work.DeliveryLimit)
		}
		// That of the revision before would be told as that of this one.
		if _, err := tx.Exec(ctx, `UPDATE deliveries SET sent_time = now() WHERE work_id = $1 AND kind = $2 AND number > 0 AND sent_time IS NULL`,
			id, string(work.DeliveryResult)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO revisions (work_id, number, request, requested_by, pull_request, reviews) VALUES ($1, $2, $3, $4, $5, $6)`,
			id, count+1, revision.Text, revision.RequestedBy, revision.PullRequest, reviews); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE works SET state = 'queued', queued_time = now(), end_time = NULL, review_until = NULL,
				error = '', failure_code = '', ci = '', attempts = 0, outages = 0, cancel_requested = false, kept_commit = '', progress = '',
				steps_before = steps, tokens_before = tokens
			WHERE id = $1`, id); err != nil {
			return err
		}
		return addEvent(ctx, tx, &id, "revised", "", revision.RequestedBy)
	})
	if err == nil && tooMany {
		return work.ErrTooManyRevisions
	}
	return err
}
