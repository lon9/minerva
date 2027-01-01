package workdb

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// answerDeadline is the kind of the timer that gives a question up. Its event has the same name.
const answerDeadline = "answer_deadline"

// wait has the work wait for the answer to a question. The run is not counted as an attempt.
func wait(ctx context.Context, tx pgx.Tx, workID string, question work.Question, limit time.Duration) error {
	if _, err := tx.Exec(ctx, `UPDATE works SET state = 'waiting', waiting_for = 'human', attempts = attempts - 1,
			kept_commit = $2, progress = $3 WHERE id = $1`, workID, question.Commit, question.Progress); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO questions (work_id, number, question)
			SELECT $1::text, count(*) + 1, $2::text FROM questions WHERE work_id = $1`, workID, question.Text); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO timers (work_id, kind, due_time) VALUES ($1, $2, now() + $3::interval)`,
		workID, answerDeadline, limit); err != nil {
		return err
	}
	return plan(ctx, tx, workID, work.DeliveryQuestion)
}

// Answer implements work.Store.
func (s *Store) Answer(ctx context.Context, id string, number int, answer, by string) (answered work.Work, err error) {
	err = s.locked(ctx, func(tx pgx.Tx, _ bool) error {
		current, err := getWork(ctx, tx, id)
		if err != nil {
			return err
		}
		// The question it waits for is the last one.
		if current.WaitingFor != work.WaitingForHuman || number != len(current.Questions) {
			return work.ErrNoQuestion
		}
		if _, err := tx.Exec(ctx, `UPDATE questions SET answer = $3, answered_by = $4, answer_time = now()
				WHERE work_id = $1 AND number = $2`, id, number, answer, by); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM timers WHERE work_id = $1 AND kind = $2`, id, answerDeadline); err != nil {
			return err
		}
		if err := dropQuestions(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE works SET state = 'queued', waiting_for = '', queued_time = now() WHERE id = $1`, id); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, &id, "answered", "", by); err != nil {
			return err
		}
		answered, err = getWork(ctx, tx, id)
		return err
	})
	if err != nil {
		return work.Work{}, err
	}
	return answered, nil
}

// Fire implements work.Store. A timer is deleted in the transaction that does what it stands for, so
// it neither fires twice nor gets lost.
func (s *Store) Fire(ctx context.Context) error {
	return s.locked(ctx, func(tx pgx.Tx, _ bool) error {
		if err := dropOldGuesses(ctx, tx); err != nil {
			return err
		}
		// A question on an issue may have a reply that was not read yet.
		rows, err := tx.Query(ctx, `DELETE FROM timers WHERE due_time <= now() AND NOT (kind = $1 AND due_time > now() - $2::interval
				AND EXISTS (SELECT FROM deliveries d WHERE d.work_id = timers.work_id AND d.kind = $3 AND d.comment_id <> 0
					AND d.number = (SELECT max(number) FROM questions WHERE questions.work_id = timers.work_id)
					AND coalesce(d.heard_time < timers.due_time, true)))
			RETURNING work_id, kind`, answerDeadline, repliesGrace, string(work.DeliveryQuestion))
		if err != nil {
			return err
		}
		type timer struct{ WorkID, Kind string }
		due, err := pgx.CollectRows(rows, pgx.RowToStructByPos[timer])
		if err != nil {
			return err
		}
		for _, t := range due {
			if err := addEvent(ctx, tx, &t.WorkID, t.Kind, "", ""); err != nil {
				return err
			}
			switch t.Kind {
			case answerDeadline:
				err = end(ctx, tx, t.WorkID, work.Ending{State: work.StateFailed, FailureCode: work.FailureNoAnswer,
					Error: "nobody answered the question in time"})
			default:
				err = fmt.Errorf("unknown timer %q", t.Kind)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// Unended implements work.Store.
func (s *Store) Unended(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM works WHERE end_time IS NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
