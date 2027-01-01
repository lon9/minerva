package workdb

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

const (
	// agingStep is how long work waits for its turn until it counts as urgent.
	agingStep = 24 * time.Hour
	// maxFollowed bounds how many pull requests are looked at in one go.
	maxFollowed = 20
)

// nextFirst orders the work that may run; $2 is agingStep. First what was begun, then what is still to be
// triaged, as that says where it belongs. Then by the priority a person gave, with none as medium. Below
// that by the priority of the triage, which rises one step each time the work has waited for agingStep,
// and then what more open work waits for, directly or not. What a person called low is not raised above
// the rest.
const nextFirst = `start_time IS NULL,
	NOT (` + needsTriage + ` AND (SELECT triage FROM control)),
	CASE priority WHEN 'high' THEN 0 WHEN 'low' THEN 2 ELSE 1 END,
	greatest(CASE model_priority WHEN 'high' THEN 0 WHEN 'low' THEN 2 ELSE 1 END
		- floor(extract(epoch FROM now() - queued_time) / extract(epoch FROM $2::interval)), 0),
	(WITH RECURSIVE behind AS (
			SELECT work_id FROM dependencies WHERE depends_on = works.id
			UNION
			SELECT d.work_id FROM dependencies d JOIN behind ON d.depends_on = behind.work_id
		) SELECT count(*) FROM behind JOIN works w ON w.id = behind.work_id WHERE w.end_time IS NULL) DESC,
	create_time, id`

// anyUnmerged says whether one of the works is not merged yet.
func anyUnmerged(ctx context.Context, tx pgx.Tx, ids []string) (bool, error) {
	if len(ids) == 0 {
		return false, nil
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	var known, merged int
	if err := tx.QueryRow(ctx, `SELECT count(*), count(merge_time) FROM works WHERE id = ANY($1)`, ids).Scan(&known, &merged); err != nil {
		return false, err
	}
	if known < len(ids) {
		return false, work.ErrNoDependency
	}
	return merged < known, nil
}

// Unmerged implements work.Store. The order is random so that a pull request that stays open, or cannot
// be read, does not keep the others from being looked at.
func (s *Store) Unmerged(ctx context.Context) ([]work.Work, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+workColumns+` FROM works
		WHERE (end_time IS NOT NULL OR waiting_for = 'human' AND pull_request_url <> '') AND merge_time IS NULL
			AND (EXISTS (SELECT FROM dependencies JOIN works w ON w.id = dependencies.work_id
					WHERE dependencies.depends_on = works.id AND w.waiting_for = 'dependency')
				OR NOT dropped AND EXISTS (SELECT FROM works p WHERE p.id = works.parent AND p.waiting_for = 'children'))
		ORDER BY random() LIMIT $1`, maxFollowed)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (work.Work, error) { return scanWork(row) })
}

// SettleMerge implements work.Store. Work that waits for an answer ends with its pull request, as it would
// after the answer. Other work that is open, such as after an answer that came just now, looks itself.
func (s *Store) SettleMerge(ctx context.Context, id string, merged bool, head string) error {
	return s.locked(ctx, func(tx pgx.Tx, _ bool) error {
		settled, err := getWork(ctx, tx, id)
		if err != nil {
			return err
		}
		if merged && head != "" {
			if _, err := tx.Exec(ctx, `UPDATE works SET edited = publication->>'commit' <> $2
				WHERE id = $1 AND publication IS NOT NULL`, id, head); err != nil {
				return err
			}
		}
		asks := settled.WaitingFor == work.WaitingForHuman
		switch {
		case merged && asks:
			return end(ctx, tx, id, work.Ending{State: work.StateSucceeded, Merged: true})
		case merged:
			return recordMerge(ctx, tx, id)
		case asks:
			if err := end(ctx, tx, id, work.Ending{State: work.StateCanceled, Error: work.ErrPullRequestClosed.Error()}); err != nil {
				return err
			}
		case settled.EndTime.IsZero():
			return nil
		}
		// A person's decision, if there is a pull request: a part of a task that was closed is not made again.
		if _, err := tx.Exec(ctx, `UPDATE works SET review_until = NULL, dropped = dropped OR pull_request_url <> '' WHERE id = $1`, id); err != nil {
			return err
		}
		if err := giveUpBehind(ctx, tx, id); err != nil {
			return err
		}
		return settleParent(ctx, tx, id)
	})
}

// recordMerge records that the work is merged, and queues what waited for nothing else.
func recordMerge(ctx context.Context, tx pgx.Tx, id string) error {
	if _, err := tx.Exec(ctx, `UPDATE works SET merge_time = coalesce(merge_time, now()) WHERE id = $1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE proposals SET outcome = $2, settle_time = now() WHERE work_id = $1 AND outcome = ''`,
		id, string(work.OutcomeMerged)); err != nil {
		return err
	}
	if err := unblock(ctx, tx, `SELECT work_id FROM dependencies WHERE depends_on = $1`, id); err != nil {
		return err
	}
	return settleParent(ctx, tx, id)
}

// unblock queues those of the works that wait for nothing else.
func unblock(ctx context.Context, tx pgx.Tx, ids string, argument any) error {
	_, err := tx.Exec(ctx, `UPDATE works SET state = 'queued', waiting_for = '', queued_time = now()
		WHERE waiting_for = 'dependency' AND id IN (`+ids+`)
			AND NOT EXISTS (SELECT FROM dependencies JOIN works d ON d.id = dependencies.depends_on
				WHERE dependencies.work_id = works.id AND d.merge_time IS NULL)`, argument)
	return err
}

// giveUpBehind cancels all open work that waits for work that will never be merged, directly or not. None
// of it has begun. It is canceled and not failed: it says nothing about the application. Where only a triage
// said that the work has to come first, the wait is given up instead: a guess takes nothing away.
func giveUpBehind(ctx context.Context, tx pgx.Tx, id string) error {
	freed, err := tx.Query(ctx, `DELETE FROM dependencies WHERE depends_on = $1 AND guessed RETURNING work_id`, id)
	if err != nil {
		return err
	}
	waiters, err := pgx.CollectRows(freed, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if err := unblock(ctx, tx, `SELECT unnest($1::text[])`, waiters); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `WITH RECURSIVE behind AS (
			SELECT work_id FROM dependencies WHERE depends_on = $1 AND NOT guessed
			UNION
			SELECT d.work_id FROM dependencies d JOIN behind ON d.depends_on = behind.work_id AND NOT d.guessed
		) SELECT id FROM works JOIN behind ON behind.work_id = works.id WHERE waiting_for = 'dependency' ORDER BY id`, id)
	if err != nil {
		return err
	}
	behind, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, waiting := range behind {
		if err := end(ctx, tx, waiting, work.Ending{State: work.StateCanceled,
			Error: "work " + id + ", which has to be merged first, ended without being merged"}); err != nil {
			return err
		}
	}
	return nil
}
