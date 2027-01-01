package workdb

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/repoconfig"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// DueSchedules implements work.Store.
func (s *Store) DueSchedules(ctx context.Context, schedules []repoconfig.Schedule) (due []work.Due, err error) {
	err = s.locked(ctx, func(tx pgx.Tx, _ bool) error {
		names := make([]string, len(schedules))
		for i, schedule := range schedules {
			names[i] = schedule.Name
		}
		var now time.Time
		if err := tx.QueryRow(ctx, `SELECT now()`).Scan(&now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM schedules WHERE name <> ALL($1)`, names); err != nil {
			return err
		}
		for _, schedule := range schedules {
			at := schedule.Last(now)
			// What is new, or has another time now, does not make up for the past.
			if _, err := tx.Exec(ctx, `INSERT INTO schedules AS known (name, at, last_time) VALUES ($1, $2, $3)
				ON CONFLICT (name) DO UPDATE SET at = excluded.at, last_time = excluded.last_time WHERE known.at <> excluded.at`,
				schedule.Name, schedule.When(), at); err != nil {
				return err
			}
			var isDue bool
			if err := tx.QueryRow(ctx, `SELECT last_time < $2 FROM schedules WHERE name = $1`, schedule.Name, at).Scan(&isDue); err != nil {
				return err
			}
			if !isDue {
				continue
			}
			last, err := scanWork(tx.QueryRow(ctx, `SELECT `+workColumns+` FROM works WHERE schedule = $1
				ORDER BY create_time DESC LIMIT 1`, schedule.Name))
			if err != nil && !errors.Is(err, work.ErrNotFound) {
				return err
			}
			due = append(due, work.Due{Schedule: schedule, Time: at, Last: last})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return due, nil
}

// SkipSchedule implements work.Store.
func (s *Store) SkipSchedule(ctx context.Context, name string, at time.Time) error {
	return s.transaction(ctx, func(tx pgx.Tx) error { return takeTime(ctx, tx, name, at) })
}

// takeTime uses up the schedule's times until at. If the work is not added after all, they are not used up.
func takeTime(ctx context.Context, tx pgx.Tx, name string, at time.Time) error {
	if name == "" {
		return nil
	}
	tag, err := tx.Exec(ctx, `UPDATE schedules SET last_time = $2 WHERE name = $1 AND last_time < $2`, name, at)
	if err == nil && tag.RowsAffected() == 0 {
		return work.ErrTaken
	}
	return err
}
