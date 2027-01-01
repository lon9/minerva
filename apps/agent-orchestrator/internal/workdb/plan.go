package workdb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/plantask"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// maxPlanFailures is how many plans in a row may fail until no more are made.
const maxPlanFailures = 3

// decisionsRead are enough to find the latest decisions of people among the failures.
const decisionsRead = 50

func countPlanFailure(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `UPDATE control SET plan_failures = plan_failures + 1,
		planning_stopped = CASE WHEN plan_failures + 1 >= $1 THEN $2 ELSE planning_stopped END`,
		maxPlanFailures, fmt.Sprintf("%d looks for defects failed in a row", maxPlanFailures))
	return err
}

// proposalsPerArea is how many of an area's earlier proposals a plan is told.
const proposalsPerArea = 30

// planState reads what a plan is told of the plans before it.
func planState(ctx context.Context, tx pgx.Tx) (*work.PlanState, error) {
	state := &work.PlanState{Looked: map[string]plantask.Looked{}}
	if err := tx.QueryRow(ctx, `SELECT planning_stopped <> '' FROM control`).Scan(&state.Stopped); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT path, digest, look_order FROM plan_areas`)
	if err != nil {
		return nil, err
	}
	var path string
	var looked plantask.Looked
	if _, err := pgx.ForEachRow(rows, []any{&path, &looked.Digest, &looked.Order}, func() error {
		state.Looked[path] = looked
		return nil
	}); err != nil {
		return nil, err
	}

	rows, err = tx.Query(ctx, `SELECT id, area, file, title, work_id, outcome FROM (
			SELECT *, row_number() OVER (PARTITION BY area ORDER BY create_time DESC, id) AS age FROM proposals
		) recent WHERE outcome = '' OR age <= $1 ORDER BY create_time, id`, proposalsPerArea)
	if err != nil {
		return nil, err
	}
	state.Proposals, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (p work.Proposal, err error) {
		err = row.Scan(&p.ID, &p.Area, &p.File, &p.Title, &p.Work.ID, &p.Outcome)
		return p, err
	})
	if err != nil {
		return nil, err
	}
	// The open ones need their work, to look at its pull request.
	for i, proposal := range state.Proposals {
		if proposal.Outcome != "" {
			continue
		}
		stored, err := getWork(ctx, tx, proposal.Work.ID)
		switch {
		case errors.Is(err, work.ErrNotFound):
			state.Proposals[i].Work = work.Work{}
		case err != nil:
			return nil, err
		default:
			state.Proposals[i].Work = stored
		}
	}

	rows, err = tx.Query(ctx, `SELECT outcome FROM proposals, control
		WHERE outcome <> '' AND settle_time > planning_resumed ORDER BY settle_time DESC, id LIMIT $1`, decisionsRead)
	if err != nil {
		return nil, err
	}
	state.Decided, err = pgx.CollectRows(rows, pgx.RowTo[work.Outcome])
	return state, err
}

// recordPlan stores what a plan came to, and queues the work that corrects what it found. It is part of
// ending the plan's work, so a run that is cut off leaves nothing of it.
func recordPlan(ctx context.Context, tx pgx.Tx, result work.PlanResult) error {
	for id, outcome := range result.Settled {
		if _, err := tx.Exec(ctx, `UPDATE proposals SET outcome = $2, settle_time = now() WHERE id = $1 AND outcome = ''`,
			id, string(outcome)); err != nil {
			return err
		}
	}
	if result.Stop != "" {
		if _, err := tx.Exec(ctx, `UPDATE control SET planning_stopped = $1`, result.Stop); err != nil {
			return err
		}
	}
	if result.Area == "" {
		return nil
	}
	// A new number puts the area last in the order of looking.
	if _, err := tx.Exec(ctx, `INSERT INTO plan_areas (path, digest) VALUES ($1, $2)
		ON CONFLICT (path) DO UPDATE SET digest = excluded.digest, look_order = nextval(pg_get_serial_sequence('plan_areas', 'look_order'))`,
		result.Area, result.Digest); err != nil {
		return err
	}
	for _, proposed := range result.Proposals {
		kind := proposed.Kind
		if kind == "" {
			kind = work.KindDefect
		}
		sum := sha256.Sum256([]byte(string(kind) + " " + proposed.File + "\x00" + proposed.Title))
		id := hex.EncodeToString(sum[:8])
		// The work has the id of the proposal, so that the same proposal has the same branch.
		tag, err := tx.Exec(ctx, `INSERT INTO proposals (id, area, file, title, work_id) VALUES ($1, $2, $3, $4, $1)
			ON CONFLICT (id) DO NOTHING`, id, result.Area, proposed.File, proposed.Title)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO works (id, state, issue, requested_by, kind, priority)
			VALUES ($1, 'queued', $2, 'planner', $3, $4)`, id, proposed.Issue, string(kind), string(work.PriorityLow)); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, &id, "submitted", "", "planner"); err != nil {
			return err
		}
	}
	return nil
}

// settleProposal records what became of a proposal whose work ended without a pull request. One with a
// pull request stays open until a person decides.
func settleProposal(ctx context.Context, tx pgx.Tx, workID string) error {
	_, err := tx.Exec(ctx, `UPDATE proposals SET settle_time = now(),
			outcome = CASE WHEN works.state = 'succeeded' THEN $2::text ELSE $3::text END
		FROM works WHERE works.id = proposals.work_id AND works.id = $1 AND proposals.outcome = '' AND works.pull_request_url = ''`,
		workID, string(work.OutcomeNotFound), string(work.OutcomeFailed))
	return err
}
