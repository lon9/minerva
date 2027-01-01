package workdb

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// NewIssues implements work.Store.
func (s *Store) NewIssues(ctx context.Context, issues []codehost.Issue) ([]codehost.Issue, error) {
	numbers, marks := make([]int, len(issues)), make([]string, len(issues))
	for i, issue := range issues {
		numbers[i], marks[i] = issue.Number, issue.Mark
	}
	var fresh []int
	err := s.locked(ctx, func(tx pgx.Tx, _ bool) error {
		// Otherwise the issue would begin again when its work ends, whatever became of it. Work that the model has not
		// seen is canceled instead, and the new mark takes its place.
		if _, err := tx.Exec(ctx, `INSERT INTO marks (mark, issue_number)
			SELECT mark, number FROM unnest($1::integer[], $2::text[]) AS given (number, mark)
			WHERE EXISTS (SELECT FROM works w WHERE w.issue_number = given.number AND w.end_time IS NULL
				-- After a triage alone, the work is begun again for a new mark.
				AND (w.base_commit <> '' AND w.tokens > w.tokens_before OR w.publication IS NOT NULL
					OR EXISTS (SELECT FROM works c WHERE c.parent = w.id)))
			ON CONFLICT DO NOTHING`, numbers, marks); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT number FROM unnest($1::integer[], $2::text[]) AS given (number, mark)
		WHERE NOT EXISTS (SELECT FROM marks WHERE marks.mark = given.mark)
			AND NOT EXISTS (SELECT FROM works WHERE issue_number = given.number AND end_time IS NULL)`, numbers, marks)
		if err != nil {
			return err
		}
		fresh, err = pgx.CollectRows(rows, pgx.RowTo[int])
		return err
	})
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(issues), func(issue codehost.Issue) bool {
		return !slices.Contains(fresh, issue.Number)
	}), nil
}

// takeMark records the mark that begins the work. If the work is not added after all, neither is the mark.
func takeMark(ctx context.Context, tx pgx.Tx, submission work.Submission) error {
	if submission.IssueNumber == 0 {
		return nil
	}
	var open bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM works WHERE issue_number = $1 AND end_time IS NULL)`,
		submission.IssueNumber).Scan(&open); err != nil {
		return err
	}
	if open {
		return work.ErrTaken
	}
	tag, err := tx.Exec(ctx, `INSERT INTO marks (mark, issue_number) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
		submission.IssueMark, submission.IssueNumber)
	if err == nil && tag.RowsAffected() == 0 {
		return work.ErrTaken
	}
	return err
}
