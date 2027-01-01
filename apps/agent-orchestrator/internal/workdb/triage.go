package workdb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// needsTriage says of a work whether it is to be triaged: only what a person asked for, once, before
// anything was done on it.
const needsTriage = `(NOT triaged AND base_commit = '' AND kind = '' AND schedule = '' AND parent = '')`

// waitersOn are all works that wait for the work $1, directly or not: those that depend on it, and the
// parents it is a part of.
const waitersOn = `WITH RECURSIVE edges AS (
		SELECT depends_on AS node, work_id AS waiter FROM dependencies
		UNION ALL SELECT id, parent FROM works WHERE parent <> ''
	), behind AS (
		SELECT waiter FROM edges WHERE node = $1
		UNION
		SELECT edges.waiter FROM edges JOIN behind ON edges.node = behind.waiter
	)`

// waitIfBlocked has queued work wait, if something that it depends on is not merged.
const waitIfBlocked = `UPDATE works SET state = 'waiting', waiting_for = 'dependency'
	WHERE id = $1 AND EXISTS (SELECT FROM dependencies JOIN works d ON d.id = dependencies.depends_on
		WHERE dependencies.work_id = $1 AND d.merge_time IS NULL)`

// SetTriage implements work.Store.
func (s *Store) SetTriage(ctx context.Context, on bool) error {
	_, err := s.pool.Exec(ctx, `UPDATE control SET triage = $1 WHERE triage <> $1`, on)
	return err
}

// triageState reads what the triage of the work is told.
func triageState(ctx context.Context, tx pgx.Tx, id string) (*work.TriageState, error) {
	// Work that ended may still have an open pull request while it is looked at for reviews.
	rows, err := tx.Query(ctx, waitersOn+` SELECT id, left(split_part(issue, E'\n', 1), 200) FROM works
		WHERE id <> $1 AND merge_time IS NULL AND (end_time IS NULL OR review_until > now()) AND kind <> $2
			AND id NOT IN (SELECT waiter FROM behind)
		ORDER BY create_time DESC, id LIMIT $3`, id, string(work.KindPlan), work.MaxTriageCandidates)
	if err != nil {
		return nil, err
	}
	open, err := pgx.CollectRows(rows, pgx.RowToStructByPos[work.Candidate])
	return &work.TriageState{Open: open}, err
}

// uncount takes the work back from the number of works of the day it was begun.
func uncount(ctx context.Context, tx pgx.Tx, workID string) error {
	_, err := tx.Exec(ctx, `UPDATE days SET started = started - 1
		WHERE day = (SELECT (start_time AT TIME ZONE 'utc')::date FROM works WHERE id = $1) AND started > 0`, workID)
	return err
}

// unbegin has a run that only triaged not count as the beginning of its work, against the day's number of
// works.
func unbegin(ctx context.Context, tx pgx.Tx, workID string) error {
	if err := uncount(ctx, tx, workID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE works SET start_time = NULL WHERE id = $1`, workID)
	return err
}

// recordTriage stores what a triage came to, and has the work wait for its turn, for other work, or for
// the parts it was split into. What has changed since the triage read it is left out.
func recordTriage(ctx context.Context, tx pgx.Tx, workID string, result work.TriageResult) error {
	// The time it was queued stays: it has waited since then. What triages used does not count against the
	// work from now on.
	if _, err := tx.Exec(ctx, `UPDATE works SET state = 'queued', waiting_for = '', attempts = attempts - 1, outages = 0, error = '',
			failure_code = '', triaged = true, model_priority = $2, model_reason = $3, steps_before = steps, tokens_before = tokens
		WHERE id = $1`,
		workID, string(result.Priority), result.Reason); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, waitersOn+` INSERT INTO dependencies (work_id, depends_on, guessed)
		SELECT $1, id, true FROM works WHERE id = ANY($2) AND id <> $1 AND merge_time IS NULL AND id NOT IN (SELECT waiter FROM behind)
		ON CONFLICT DO NOTHING`, workID, result.DependsOn); err != nil {
		return err
	}
	if len(result.Parts) > 1 {
		may, err := maySplit(ctx, tx, len(result.Parts))
		if err != nil {
			return err
		}
		if may {
			return addParts(ctx, tx, workID, 0, result.Parts)
		}
	}
	_, err := tx.Exec(ctx, waitIfBlocked, workID)
	return err
}

// maySplit says whether so many parts may be made now: they are merged by the application, and there must
// not be too many of them.
func maySplit(ctx context.Context, tx pgx.Tx, count int) (bool, error) {
	var may bool
	err := tx.QueryRow(ctx, `SELECT merging_stopped = '' AND (SELECT count(*) FROM works WHERE parent <> '' AND end_time IS NULL) + $1 <= $2
		FROM control`, count, MaxQueued).Scan(&may)
	return may, err
}

// addParts makes work of the parts, and has the parent wait for it. A part waits for what the parent
// waits for, for the earlier parts that it names, and for the one before it: parts made side by side from
// the same commit would conflict. The ids are the same each time.
func addParts(ctx context.Context, tx pgx.Tx, parent string, round int, parts []work.NewPart) error {
	ids := make([]string, len(parts))
	for i, part := range parts {
		sum := sha256.Sum256(fmt.Appendf(nil, "part %s %d %d", parent, round, i))
		ids[i] = hex.EncodeToString(sum[:8])
		// The times differ so that the parts keep their order.
		if _, err := tx.Exec(ctx, `INSERT INTO works (id, state, issue, requested_by, priority, model_priority, parent, create_time)
			SELECT $1, 'queued', $2, requested_by, priority, model_priority, id, now() + $4::interval FROM works WHERE id = $3
			ON CONFLICT (id) DO NOTHING`, ids[i], part.Issue, parent, time.Duration(i)*time.Microsecond); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO dependencies (work_id, depends_on, guessed)
			SELECT $1, d.depends_on, d.guessed FROM dependencies d JOIN works w ON w.id = d.depends_on
				WHERE d.work_id = $2 AND w.merge_time IS NULL
			ON CONFLICT DO NOTHING`, ids[i], parent); err != nil {
			return err
		}
		for _, number := range part.DependsOn {
			if number < 1 || number > i {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO dependencies (work_id, depends_on) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
				ids[i], ids[number-1]); err != nil {
				return err
			}
		}
		// The order alone is given up like a guess: without the one before, a part can still be made.
		if i > 0 {
			if _, err := tx.Exec(ctx, `INSERT INTO dependencies (work_id, depends_on, guessed) VALUES ($1, $2, true) ON CONFLICT DO NOTHING`,
				ids[i], ids[i-1]); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, waitIfBlocked, ids[i]); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, &ids[i], "submitted", "", "split"); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `UPDATE works SET state = 'waiting', waiting_for = 'children', not_before = NULL, rounds = $2 WHERE id = $1`,
		parent, round)
	return err
}

// splitState reads what the check of a parent is told, or nil if the work was not split.
func splitState(ctx context.Context, tx pgx.Tx, id string) (*work.SplitState, error) {
	rows, err := tx.Query(ctx, `SELECT left(split_part(issue, E'\n', 1), 200),
			CASE WHEN merge_time IS NOT NULL THEN $2::text ELSE $3::text END, pull_request_url
		FROM works WHERE parent = $1 ORDER BY create_time, id`, id, string(work.PartMerged), string(work.PartFailed))
	if err != nil {
		return nil, err
	}
	parts, err := pgx.CollectRows(rows, pgx.RowToStructByPos[work.PartState])
	if err != nil || len(parts) == 0 {
		return nil, err
	}
	return &work.SplitState{Parts: parts}, nil
}

// settleParent has the parent go on when none of its parts is being worked on or may still be merged. If a
// person closed the pull request of one or canceled one, the task is given up at once: it is not made again,
// and the rest is not made and merged for nothing.
func settleParent(ctx context.Context, tx pgx.Tx, partID string) error {
	var parent string
	var closed bool
	err := tx.QueryRow(ctx, `SELECT p.id, EXISTS (SELECT FROM works c WHERE c.parent = p.id AND c.dropped)
		FROM works p JOIN works part ON part.parent = p.id
		WHERE part.id = $1 AND p.waiting_for = 'children' AND (EXISTS (SELECT FROM works c WHERE c.parent = p.id AND c.dropped)
			OR NOT EXISTS (SELECT FROM works c WHERE c.parent = p.id
				AND (c.end_time IS NULL OR c.merge_time IS NULL AND c.pull_request_url <> '')))`, partID).
		Scan(&parent, &closed)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return err
	case closed:
		return end(ctx, tx, parent, work.Ending{State: work.StateFailed, FailureCode: work.FailurePartClosed,
			Error: "a person closed the pull request of a part"})
	}
	_, err = tx.Exec(ctx, `UPDATE works SET state = 'queued', waiting_for = '', queued_time = now() WHERE id = $1`, parent)
	return err
}

// stopParts ends what is left of the parts of a task that ended without being done.
func stopParts(ctx context.Context, tx pgx.Tx, parent string) error {
	rows, err := tx.Query(ctx, `SELECT id, state = 'running' FROM works WHERE parent = $1 AND end_time IS NULL ORDER BY id`, parent)
	if err != nil {
		return err
	}
	type part struct {
		ID      string
		Running bool
	}
	parts, err := pgx.CollectRows(rows, pgx.RowToStructByPos[part])
	if err != nil {
		return err
	}
	for _, p := range parts {
		if p.Running {
			// Its run is told by Renew.
			_, err = tx.Exec(ctx, `UPDATE works SET cancel_requested = true WHERE id = $1`, p.ID)
		} else {
			err = end(ctx, tx, p.ID, work.Ending{State: work.StateCanceled, Error: "the task it is a part of was given up"})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// guessPatience is how long work waits for what only a triage said has to come first. A pull request that
// nobody decides about must not keep a person's task for ever.
const guessPatience = 7 * 24 * time.Hour

// dropOldGuesses has work that has waited so long for a guess wait for it no longer.
func dropOldGuesses(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `DELETE FROM dependencies USING works w WHERE dependencies.work_id = w.id AND dependencies.guessed
		AND w.waiting_for = 'dependency' AND w.queued_time < now() - $1::interval RETURNING dependencies.work_id`, guessPatience)
	if err != nil {
		return err
	}
	waiters, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	return unblock(ctx, tx, `SELECT unnest($1::text[])`, waiters)
}
