package workdb

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/workplace"
)

// today is the key of days.
const today = `(now() AT TIME ZONE 'utc')::date`

// placeLife is longer than the platform keeps a workplace.
const placeLife = 2 * time.Hour

// unasked is true of a row of works that nobody asked for: a look for defects, or a change that one
// proposed and no person asked to have corrected. The parts of such work have its requester.
const unasked = `((works.requested_by = 'planner' OR works.kind = 'plan')
	AND NOT EXISTS (SELECT FROM revisions WHERE revisions.work_id = works.id))`

// Expire implements work.Store.
func (s *Store) Expire(ctx context.Context) (expired bool, err error) {
	err = s.locked(ctx, func(tx pgx.Tx, _ bool) error {
		rows, err := tx.Query(ctx, `UPDATE runs SET state = 'lost', end_time = now() FROM works
			WHERE runs.work_id = works.id AND runs.state = 'running' AND runs.lease_until <= now()
			RETURNING works.id, works.cancel_requested, works.attempts`)
		if err != nil {
			return err
		}
		type lost struct {
			WorkID   string
			Canceled bool
			Attempts int
		}
		all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[lost])
		if err != nil {
			return err
		}
		expired = len(all) > 0
		for _, run := range all {
			switch {
			case run.Canceled:
				err = end(ctx, tx, run.WorkID, work.Ending{State: work.StateCanceled})
			case run.Attempts >= maxAttempts:
				err = end(ctx, tx, run.WorkID, work.Ending{State: work.StateFailed, FailureCode: work.FailureStopped,
					Error: fmt.Sprintf("the application stopped during each of %d runs", run.Attempts)})
			default:
				_, err = tx.Exec(ctx, `UPDATE works SET state = 'queued', queued_time = now() WHERE id = $1`, run.WorkID)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	return expired && err == nil, err
}

// Leftovers implements work.Store.
func (s *Store) Leftovers(ctx context.Context) ([]work.Leftover, error) {
	rows, err := s.pool.Query(ctx, `SELECT places.run_id, places.task_id, places.workspace_id
		FROM places JOIN runs ON runs.id = places.run_id
		WHERE runs.state <> 'running' AND places.create_time > now() - $1::interval
		ORDER BY places.create_time`, placeLife)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (work.Leftover, error) {
		var l work.Leftover
		err := row.Scan(&l.RunID, &l.Place.TaskID, &l.Place.WorkspaceID)
		return l, err
	})
}

// nextDay is the midnight, in UTC, after the run $1 began.
const nextDay = `(SELECT date_trunc('day', start_time AT TIME ZONE 'utc') + interval '1 day' FROM runs WHERE id = $1) AT TIME ZONE 'utc'`

// Claim implements work.Store. While new work is stopped, or the day has no room for more, only work that
// was begun goes on. Whether that needs the model, its run finds out.
func (s *Store) Claim(ctx context.Context, runID string, lease time.Duration) (claim work.Claim, found bool, err error) {
	err = s.locked(ctx, func(tx pgx.Tx, paused bool) error {
		// One statement, so that what was used and what may still be used are of one moment: a run stores
		// its use without the lock.
		var started, tokens, running, runningUnasked, reserved int
		if err := tx.QueryRow(ctx, `SELECT
				(SELECT coalesce(sum(started), 0)::bigint FROM days WHERE day = `+today+`),
				(SELECT coalesce(sum(tokens), 0)::bigint FROM days WHERE day = `+today+`),
				count(*), count(*) FILTER (WHERE `+unasked+`),
				coalesce(sum(greatest($1::bigint - (works.tokens - works.tokens_before), 0)), 0)::bigint
			FROM runs JOIN works ON works.id = runs.work_id WHERE runs.state = 'running'`, s.daily.WorkTokens).
			Scan(&started, &tokens, &running, &runningUnasked, &reserved); err != nil {
			return err
		}
		if running >= s.concurrency.Works {
			return nil
		}
		claim.TokensLeftToday, claim.TokensReserved = s.daily.Tokens-tokens-reserved, reserved
		var workID string
		err := tx.QueryRow(ctx, `SELECT id FROM works
			WHERE (state = 'queued' OR waiting_for IN ('external', 'ci')) AND coalesce(not_before <= now(), true)
				AND (start_time IS NOT NULL OR NOT $1)
				AND NOT ($3 AND `+unasked+`)
			ORDER BY `+nextFirst+` LIMIT 1`, paused || s.noRoomToday(started, tokens+reserved), agingStep,
			runningUnasked >= s.concurrency.Unasked).Scan(&workID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO days (day, started) SELECT `+today+`, 1 FROM works WHERE id = $1 AND start_time IS NULL
			ON CONFLICT (day) DO UPDATE SET started = days.started + 1`, workID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO runs (id, work_id, state, lease_until) VALUES ($1, $2, 'running', now() + $3::interval)`,
			runID, workID, lease); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT merging_stopped <> '' FROM control`).Scan(&claim.MergingStopped); err != nil {
			return err
		}
		claim.RunID = runID
		var published *float64
		claim.Work, err = scanWork(tx.QueryRow(ctx, `UPDATE works SET state = 'running', attempts = attempts + 1,
				error = '', failure_code = '', not_before = NULL, waiting_for = '', start_time = coalesce(start_time, now())
			WHERE id = $1 RETURNING `+workColumns+`, base_branch, base_commit, publication, kept_commit, progress,
				extract(epoch FROM now() - published_time)::float8, steps_before, tokens_before`, workID),
			&claim.Base.Branch, &claim.Base.Commit, &claim.Publication, &claim.Kept, &claim.Progress, &published, &claim.StepsBefore, &claim.TokensBefore)
		if published != nil {
			claim.Published = time.Duration(*published * float64(time.Second))
		}
		if err != nil {
			return err
		}
		if claim.Work.Kind == work.KindPlan {
			if claim.Plan, err = planState(ctx, tx); err != nil {
				return err
			}
		}
		var triage bool
		if err := tx.QueryRow(ctx, `SELECT `+needsTriage+` AND (SELECT triage FROM control) FROM works WHERE id = $1`, workID).
			Scan(&triage); err != nil {
			return err
		}
		if triage {
			if claim.Triage, err = triageState(ctx, tx, workID); err != nil {
				return err
			}
		}
		if claim.Split, err = splitState(ctx, tx, workID); err != nil {
			return err
		}
		found = true
		return nil
	})
	if err != nil {
		return work.Claim{}, false, err
	}
	return claim, found, nil
}

// Renew implements work.Store.
func (s *Store) Renew(ctx context.Context, runID string, lease time.Duration) error {
	var canceled bool
	err := s.pool.QueryRow(ctx, `UPDATE runs SET lease_until = now() + $2::interval FROM works
		WHERE runs.id = $1 AND works.id = runs.work_id AND runs.state = 'running' AND runs.lease_until > now()
		RETURNING works.cancel_requested`, runID, lease).Scan(&canceled)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return work.ErrLeaseLost
	case err == nil && canceled:
		return work.ErrCanceled
	}
	return err
}

// change updates the run's work while the run is in charge.
func (s *Store) change(ctx context.Context, set, runID string, arguments ...any) error {
	tag, err := s.pool.Exec(ctx, `UPDATE works SET `+set+` FROM runs
		WHERE runs.id = $1 AND works.id = runs.work_id AND runs.state = 'running' AND runs.lease_until > now()`,
		append([]any{runID}, arguments...)...)
	if err == nil && tag.RowsAffected() == 0 {
		return work.ErrLeaseLost
	}
	return err
}

// SaveBase implements work.Store.
func (s *Store) SaveBase(ctx context.Context, runID string, base gitrepo.Base) error {
	return s.change(ctx, `base_branch = $2, base_commit = $3`, runID, base.Branch, base.Commit)
}

// SavePublication implements work.Store.
func (s *Store) SavePublication(ctx context.Context, runID string, publication work.Publication) error {
	return s.change(ctx, `publication = $2, published_time = now(), kept_commit = $3, progress = ''`, runID, publication, publication.Commit)
}

// AddUsage implements work.Store. It also counts what a run used that is not in charge any more.
func (s *Store) AddUsage(ctx context.Context, runID string, steps, tokens int) error {
	return s.transaction(ctx, func(tx pgx.Tx) error {
		var workID string
		if err := tx.QueryRow(ctx, `UPDATE runs SET steps = steps + $2, tokens = tokens + $3 WHERE id = $1 RETURNING work_id`,
			runID, int64(steps), int64(tokens)).Scan(&workID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE works SET steps = steps + $2, tokens = tokens + $3 WHERE id = $1`,
			workID, int64(steps), int64(tokens)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO days (day, steps, tokens) VALUES (`+today+`, $1, $2)
			ON CONFLICT (day) DO UPDATE SET steps = days.steps + excluded.steps, tokens = days.tokens + excluded.tokens`,
			int64(steps), int64(tokens))
		return err
	})
}

// AddPlace implements work.Store.
func (s *Store) AddPlace(ctx context.Context, runID string, place workplace.Workplace) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO places (run_id, task_id, workspace_id) VALUES ($1, $2, $3)
		ON CONFLICT (run_id, task_id) DO UPDATE SET workspace_id = excluded.workspace_id`, runID, place.TaskID, place.WorkspaceID)
	return err
}

// RemovePlace implements work.Store.
func (s *Store) RemovePlace(ctx context.Context, runID string, place workplace.Workplace) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM places WHERE run_id = $1 AND task_id = $2`, runID, place.TaskID)
	return err
}

// Finish implements work.Store. A run whose lease has run out may still finish, as long as nobody has
// given it up.
func (s *Store) Finish(ctx context.Context, runID string, ending work.Ending) error {
	return s.locked(ctx, func(tx pgx.Tx, _ bool) error {
		var workID string
		var canceled bool
		var outages int
		err := tx.QueryRow(ctx, `UPDATE runs SET state = 'ended', end_time = now(), error = $2 FROM works
			WHERE runs.id = $1 AND works.id = runs.work_id AND runs.state = 'running'
			RETURNING works.id, works.cancel_requested, works.outages`, runID, ending.Error).Scan(&workID, &canceled, &outages)
		if errors.Is(err, pgx.ErrNoRows) {
			return work.ErrLeaseLost
		}
		if err != nil {
			return err
		}
		if canceled && ending.State != work.StateSucceeded {
			ending.State, ending.FailureCode = work.StateCanceled, ""
		}
		if ending.Triage != nil {
			if err := unbegin(ctx, tx, workID); err != nil {
				return err
			}
			switch {
			case ending.State == work.StateQueued && ending.Triage.Done:
				return recordTriage(ctx, tx, workID, *ending.Triage)
			// One that keeps failing for an outage is given up like other work.
			case ending.State == work.StateWaiting && outages+1 >= maxOutages:
				ending.State = work.StateFailed
			}
		}
		if ending.State == work.StateWaiting && ending.WaitFor == work.WaitingForChildren {
			var rounds int
			if err := tx.QueryRow(ctx, `SELECT rounds FROM works WHERE id = $1`, workID).Scan(&rounds); err != nil {
				return err
			}
			may := false
			if ending.Split != nil {
				if may, err = maySplit(ctx, tx, len(ending.Split.Parts)); err != nil {
					return err
				}
			}
			if rounds < work.MaxReplans && may {
				if _, err := tx.Exec(ctx, `UPDATE works SET attempts = attempts - 1, outages = 0 WHERE id = $1`, workID); err != nil {
					return err
				}
				return addParts(ctx, tx, workID, rounds+1, ending.Split.Parts)
			}
			ending = work.Ending{State: work.StateFailed, FailureCode: work.FailurePartsLeft,
				Error: "something is left, and no more parts may be made"}
		}
		if ending.State == work.StateWaiting {
			switch ending.WaitFor {
			case work.WaitingForHuman:
				return wait(ctx, tx, workID, *ending.Question, ending.Delay)
			case work.WaitingForCI:
				return waitForCI(ctx, tx, workID, ending)
			}
		}
		if ending.State == work.StateWaiting && outages+1 >= maxOutages {
			ending.State = work.StateFailed
		}
		switch ending.State {
		case work.StateQueued:
			_, err := tx.Exec(ctx, `UPDATE works SET state = 'queued', queued_time = now(), attempts = attempts - 1, error = $3, failure_code = $4,
					not_before = CASE WHEN $5 THEN `+nextDay+` WHEN $6::interval > '0' THEN now() + $6::interval END
				WHERE id = $2`, runID, workID, ending.Error, ending.FailureCode, ending.NextDay, ending.Delay)
			return err
		case work.StateWaiting:
			_, err := tx.Exec(ctx, `UPDATE works SET state = 'waiting', waiting_for = 'external', attempts = attempts - 1, outages = outages + 1,
					error = $2, failure_code = $3, not_before = now() + $4::interval * power(2, least(greatest(outages - $5::integer, 0), $6::integer))
				WHERE id = $1`, workID, ending.Error, ending.FailureCode, ending.Delay, steadyOutages, maxOutageDoublings)
			return err
		}
		if ending.NotBegun {
			if err := uncount(ctx, tx, workID); err != nil {
				return err
			}
		}
		if (ending.State == work.StateSucceeded || ending.State == work.StateFailed) && ending.Plan != nil {
			if err := recordPlan(ctx, tx, *ending.Plan); err != nil {
				return err
			}
		}
		return end(ctx, tx, workID, ending)
	})
}

// waitForCI has the work wait until it is time to look at CI. The first time, the clock starts: the push
// may have come long after the publication was stored. GitHub has answered, so an outage is over.
func waitForCI(ctx context.Context, tx pgx.Tx, workID string, ending work.Ending) error {
	_, err := tx.Exec(ctx, `UPDATE works SET state = 'waiting', waiting_for = 'ci', attempts = attempts - 1,
			not_before = now() + $2::interval, pull_request_url = $3, outages = 0,
			published_time = CASE WHEN (publication->>'told')::boolean THEN published_time ELSE now() END,
			publication = jsonb_set(publication, '{told}', 'true')
		WHERE id = $1`, workID, ending.Delay, ending.PullRequestURL)
	return err
}

// end puts the work in its last state, and stops new work if too much has failed.
func end(ctx context.Context, tx pgx.Tx, workID string, ending work.Ending) error {
	if _, err := tx.Exec(ctx, `UPDATE works SET state = $2, error = $3, failure_code = $4,
			pull_request_url = coalesce(nullif($5, ''), pull_request_url), ci = $6, end_time = now(), not_before = NULL, waiting_for = '',
			merge_note = $10, merged_commit = $11, watching = $11 <> '', edited = $12,
			review_until = CASE WHEN $2::text <> 'canceled' AND NOT $7 AND $6::text <> $8 AND publication IS NOT NULL
				AND coalesce(nullif($5, ''), pull_request_url) <> '' THEN now() + $9::interval END
		WHERE id = $1`, workID, string(ending.State), ending.Error, ending.FailureCode, ending.PullRequestURL, string(ending.CI),
		ending.Merged, string(work.CISuperseded), reviewPeriod, string(ending.MergeNote), ending.MergedCommit, ending.Edited); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM timers WHERE work_id = $1`, workID); err != nil {
		return err
	}
	if err := dropQuestions(ctx, tx, workID); err != nil {
		return err
	}
	if err := settleProposal(ctx, tx, workID); err != nil {
		return err
	}
	if ending.Merged {
		if err := recordMerge(ctx, tx, workID); err != nil {
			return err
		}
	}
	var parent string
	var parts bool
	if err := tx.QueryRow(ctx, `SELECT parent, EXISTS (SELECT FROM works c WHERE c.parent = works.id) FROM works WHERE id = $1`, workID).
		Scan(&parent, &parts); err != nil {
		return err
	}
	if ending.MergedCommit != "" || (parts || !ending.Merged) && ending.State != work.StateCanceled {
		// What a person did, by canceling or merging, needs not be told.
		if err := plan(ctx, tx, workID, work.DeliveryResult); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO days (day, succeeded, failed, canceled)
			VALUES (`+today+`, ($1::text = 'succeeded')::integer, ($1::text = 'failed')::integer, ($1::text = 'canceled')::integer)
		ON CONFLICT (day) DO UPDATE SET succeeded = days.succeeded + excluded.succeeded,
			failed = days.failed + excluded.failed, canceled = days.canceled + excluded.canceled`, string(ending.State)); err != nil {
		return err
	}
	notice := work.NoticeCredential
	var kind work.Kind
	if err := tx.QueryRow(ctx, `SELECT kind FROM works WHERE id = $1`, workID).Scan(&kind); err != nil {
		return err
	}
	switch ending.State {
	case work.StateSucceeded:
		// What nobody asked for says nothing about the work that people ask for.
		if kind == work.KindPlan {
			if _, err := tx.Exec(ctx, `UPDATE control SET plan_failures = 0`); err != nil {
				return err
			}
		}
		if kind != "" {
			break
		}
		if _, err := tx.Exec(ctx, `UPDATE control SET failures = 0`); err != nil {
			return err
		}
	case work.StateFailed:
		if ending.FailureCode == work.FailureNoAnswer {
			// It says nothing about the application.
			break
		}
		// A defect that a model made up, or a part that it cannot get through, must not stop the work that
		// people ask for. A refused key stops all work, whoever asked.
		if kind == work.KindPlan {
			if err := countPlanFailure(ctx, tx); err != nil {
				return err
			}
		}
		// The parts of a task that fails have been counted.
		if kind != "" || parts {
			break
		}
		var failures int
		// A pull request that people go on having changed would stop all other work.
		if err := tx.QueryRow(ctx, `UPDATE control SET failures = failures
			+ CASE WHEN EXISTS (SELECT FROM revisions WHERE work_id = $1) THEN 0 ELSE 1 END RETURNING failures`, workID).Scan(&failures); err != nil {
			return err
		}
		if ending.Stop == "" && failures >= failuresToStop {
			ending.Stop = fmt.Sprintf("%d pieces of work failed in a row", failures)
			notice = work.NoticeFailures
		}
	}
	if ending.Stop != "" {
		if err := pause(ctx, tx, ending.Stop, notice); err != nil {
			return err
		}
	}
	if parts && ending.State != work.StateSucceeded {
		return stopParts(ctx, tx, workID)
	}
	if parent != "" {
		return settleParent(ctx, tx, workID)
	}
	return nil
}
