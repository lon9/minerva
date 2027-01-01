package workdb

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// longWait is how long work waits for its turn until a person is told.
const longWait = 6 * time.Hour

// DueNotices implements work.Store. It looks at how things are and not at what happened: so what still
// holds on the next day is told again, and nothing is lost when the application stops.
func (s *Store) DueNotices(ctx context.Context) (due []work.Notice, err error) {
	err = s.locked(ctx, func(tx pgx.Tx, paused bool) error {
		due = nil
		holding, err := s.holding(ctx, tx, paused)
		if err != nil {
			return err
		}
		for _, notice := range holding {
			message := &notice.Message
			err := tx.QueryRow(ctx, `INSERT INTO notices (kind, day) VALUES ($1, `+today+`)
				ON CONFLICT (kind, day) DO UPDATE SET again = true WHERE notices.sent_time IS NULL
				RETURNING id::text, again, create_time, (SELECT notice_thread FROM control), (SELECT notice_thread_id::text FROM control)`,
				string(notice.Kind)).Scan(&message.ID, &message.Again, &message.Time, &message.Thread, &message.ThreadID)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			due = append(due, notice)
		}
		return nil
	})
	return due, err
}

// holding returns what a person has to know, whether it was told or not.
func (s *Store) holding(ctx context.Context, tx pgx.Tx, paused bool) (notices []work.Notice, err error) {
	started, tokens, err := usedToday(ctx, tx)
	if err != nil {
		return nil, err
	}
	held := paused || s.noRoomToday(started, tokens)
	if held {
		if _, err := tx.Exec(ctx, `UPDATE control SET held_time = now()`); err != nil {
			return nil, err
		}
	}

	stop := work.Notice{}
	if err := tx.QueryRow(ctx, `SELECT pause_notice, pause_reason FROM control`).Scan(&stop.Kind, &stop.Reason); err != nil {
		return nil, err
	}
	if stop.Kind != "" {
		notices = append(notices, stop)
	}

	merging := work.Notice{Kind: work.NoticeMergingStopped}
	if err := tx.QueryRow(ctx, `SELECT merging_stopped FROM control`).Scan(&merging.Reason); err != nil {
		return nil, err
	}
	if merging.Reason != "" {
		notices = append(notices, merging)
	}

	planning := work.Notice{Kind: work.NoticePlanningStopped}
	if err := tx.QueryRow(ctx, `SELECT planning_stopped FROM control`).Scan(&planning.Reason); err != nil {
		return nil, err
	}
	if planning.Reason != "" {
		notices = append(notices, planning)
	}

	split := work.Notice{Kind: work.NoticeSplitFailed}
	err = tx.QueryRow(ctx, `SELECT id FROM works WHERE state = 'failed' AND (end_time AT TIME ZONE 'utc')::date = `+today+`
			AND EXISTS (SELECT FROM works c WHERE c.parent = works.id)
		ORDER BY end_time DESC, id LIMIT 1`).Scan(&split.WorkID)
	switch {
	case err == nil:
		notices = append(notices, split)
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}

	// Nothing of it is being worked on or about to be, and it goes on only when a person decides about the pull requests.
	waiting := work.Notice{Kind: work.NoticeSplitWaiting}
	err = tx.QueryRow(ctx, `SELECT id FROM works p WHERE waiting_for = 'children'
			AND NOT EXISTS (SELECT FROM works c WHERE c.parent = p.id AND c.end_time IS NULL AND c.waiting_for <> 'dependency')
			AND (SELECT max(c.end_time) FROM works c WHERE c.parent = p.id) < now() - $1::interval
		ORDER BY create_time, id LIMIT 1`, longWait).Scan(&waiting.WorkID)
	switch {
	case err == nil:
		notices = append(notices, waiting)
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}

	// While the work is stopped, it is not the limit that new work waits for.
	limit := work.Notice{Kind: work.NoticeDailyLimit}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM works WHERE state = 'queued'
			AND ($1 AND start_time IS NULL OR failure_code = 'daily_limit' AND not_before > now())`, held && !paused).Scan(&limit.Waiting); err != nil {
		return nil, err
	}
	if limit.Waiting > 0 {
		notices = append(notices, limit)
	}

	// The wait counts from when nothing but other work was in the way.
	long := work.Notice{Kind: work.NoticeLongWait}
	err = tx.QueryRow(ctx, `SELECT id FROM works WHERE state = 'queued'
			AND greatest(queued_time, not_before, (SELECT held_time FROM control)) < now() - $1::interval
		ORDER BY queued_time, id LIMIT 1`, longWait).Scan(&long.WorkID)
	switch {
	case err == nil:
		notices = append(notices, long)
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}
	return notices, nil
}

// NoticeTried implements work.Store. The notice may be gone, if a person has resumed meanwhile.
func (s *Store) NoticeTried(ctx context.Context, id string, thread int, sent bool) error {
	return s.transaction(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE control SET notice_thread = $1 WHERE $1 <> 0`, thread); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE notices SET sent_time = now() WHERE id = $1 AND $2`, id, sent)
		return err
	})
}
