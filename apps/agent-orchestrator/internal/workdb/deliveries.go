package workdb

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

const (
	// deliveryDelay is how long a delivery that was handed out is held back. It is longer than one try may take, so
	// that two processes are not at the same one. It doubles with each try, up to maxDeliveryDoublings times.
	deliveryDelay        = 2 * time.Minute
	maxDeliveryDoublings = 5
	// maxDeliveryTries is about two days.
	maxDeliveryTries = 50
	// repliesGrace is how long after its deadline a question is given up although its replies cannot be read.
	repliesGrace = 24 * time.Hour
)

// plan has something be told on the issue that the work is for, if there is one, or on the pull request after a revision. It belongs in the transaction that
// makes it true.
func plan(ctx context.Context, tx pgx.Tx, workID string, kind work.DeliveryKind) error {
	_, err := tx.Exec(ctx, `INSERT INTO deliveries (work_id, kind, number)
		SELECT id, $2::text, CASE WHEN $2::text = $3::text THEN (SELECT max(number) FROM questions WHERE work_id = works.id) ELSE revised.number END
		FROM works, LATERAL (SELECT count(*) AS number FROM revisions WHERE work_id = works.id) revised
		WHERE id = $1 AND (issue_number <> 0 OR revised.number > 0 OR merge_note <> '')`, workID, string(kind), string(work.DeliveryQuestion))
	return err
}

// dropQuestions has questions that were not told yet not be told any more.
func dropQuestions(ctx context.Context, tx pgx.Tx, workID string) error {
	_, err := tx.Exec(ctx, `DELETE FROM deliveries WHERE work_id = $1 AND kind = $2 AND sent_time IS NULL`,
		workID, string(work.DeliveryQuestion))
	return err
}

// NextDelivery implements work.Store. That it is handed out is stored first: whatever happens then, the next try
// knows that there was one.
func (s *Store) NextDelivery(ctx context.Context) (due work.Delivery, found bool, err error) {
	err = s.transaction(ctx, func(tx pgx.Tx) error {
		var workID string
		err := tx.QueryRow(ctx, `UPDATE deliveries SET tries = tries + 1, first_try_time = coalesce(first_try_time, now()),
				next_try_time = now() + $1::interval * power(2, least(tries, $2::integer))
			WHERE id = (SELECT id FROM deliveries WHERE sent_time IS NULL AND next_try_time <= now() AND tries < $3
				ORDER BY create_time, id LIMIT 1 FOR UPDATE SKIP LOCKED)
			RETURNING id::text, work_id, kind, number, tries > 1, first_try_time`, deliveryDelay, maxDeliveryDoublings, maxDeliveryTries).
			Scan(&due.ID, &workID, &due.Kind, &due.Number, &due.Again, &due.Time)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		due.Work, err = getWork(ctx, tx, workID)
		found = err == nil
		return err
	})
	if err != nil || !found {
		return work.Delivery{}, false, err
	}
	return due, true, nil
}

// Delivered implements work.Store. The delivery may be gone, if the question was answered meanwhile.
func (s *Store) Delivered(ctx context.Context, id string, comment int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE deliveries SET sent_time = now(), comment_id = $2 WHERE id = $1`, id, comment)
	return err
}

// OpenQuestions implements work.Store.
func (s *Store) OpenQuestions(ctx context.Context) ([]work.OpenQuestion, error) {
	rows, err := s.pool.Query(ctx, `SELECT works.id, d.number,
			coalesce((SELECT pull_request FROM revisions WHERE work_id = works.id ORDER BY number DESC LIMIT 1), works.issue_number), d.comment_id, now()
		FROM works JOIN deliveries d ON d.work_id = works.id AND d.kind = $1
		WHERE works.waiting_for = 'human' AND d.comment_id <> 0
			AND d.number = (SELECT max(number) FROM questions WHERE questions.work_id = works.id)
		ORDER BY d.create_time, d.id`, string(work.DeliveryQuestion))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[work.OpenQuestion])
}

// Heard implements work.Store.
func (s *Store) Heard(ctx context.Context, question work.OpenQuestion) error {
	_, err := s.pool.Exec(ctx, `UPDATE deliveries SET heard_time = $4 WHERE work_id = $1 AND kind = $2 AND number = $3`,
		question.WorkID, string(work.DeliveryQuestion), question.Number, question.Time)
	return err
}
