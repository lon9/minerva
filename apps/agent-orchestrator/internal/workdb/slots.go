package workdb

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// TakeSlot implements work.Store. Only the slots of runs in progress count: those of a run that was given
// up are free, and there are never fewer slots than runs that hold one for their agent.
func (s *Store) TakeSlot(ctx context.Context, runID, slot string) (taken bool, err error) {
	err = s.locked(ctx, func(tx pgx.Tx, _ bool) error {
		var running, has bool
		if err := tx.QueryRow(ctx, `SELECT state = 'running', EXISTS (SELECT FROM slots WHERE id = $2 AND run_id = runs.id)
			FROM runs WHERE id = $1`, runID, slot).Scan(&running, &has); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if !running {
			return work.ErrLeaseLost
		}
		if has {
			taken = true
			return nil
		}
		var used int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM slots JOIN runs ON runs.id = slots.run_id WHERE runs.state = 'running'`).
			Scan(&used); err != nil {
			return err
		}
		if s.concurrency.Workspaces > 0 && used >= s.concurrency.Workspaces {
			return nil
		}
		taken = true
		_, err := tx.Exec(ctx, `INSERT INTO slots (id, run_id) VALUES ($1, $2)`, slot, runID)
		return err
	})
	return taken && err == nil, err
}

// FreeSlot implements work.Store.
func (s *Store) FreeSlot(ctx context.Context, slot string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM slots WHERE id = $1`, slot)
	return err
}
