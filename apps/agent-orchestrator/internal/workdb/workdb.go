// Package workdb keeps the work in Postgres. The database's clock decides when a lease has run out,
// so that the clocks of two processes do not have to agree.
package workdb

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

const (
	// maxConnections leaves most of the smallest plan's 20 to others: with up to three more for the locks,
	// two processes take 14.
	maxConnections = 4
	connectTimeout = 5 * time.Second

	// MaxQueued is how much work may wait for its turn, or for an outage to end. Work that waits for a
	// person is not counted: questions that nobody answers would keep all other work out. For the same
	// reason, as much again may wait for other work to be merged.
	MaxQueued = 20
	// maxQueuedUnasked of them may come from marked issues and schedules, so that people can still submit work: those fill what
	// becomes free by themselves.
	maxQueuedUnasked = MaxQueued / 2
	// maxAttempts is one run and three more.
	maxAttempts = 4
	// maxOutages is about a day of waiting for a service that is away.
	maxOutages = 50
	// steadyOutages is after how many waits they begin to grow. Until then the work goes on soon after
	// the outage has ended: an application that crashed has to wait up to ten minutes for its identity.
	steadyOutages = 9
	// maxOutageDoublings has the wait grow to 32 times the first one.
	maxOutageDoublings = 5
	// failuresToStop in a row stop new work: something is wrong that is not the issue.
	failuresToStop = 3
	// maxListed bounds a list.
	maxListed = 50
	// daysKept is how long the sums of a day are kept.
	daysKept = 366
)

// Store is a work.Store.
type Store struct {
	pool  *pgxpool.Pool
	daily work.DailyLimits
	// concurrency is held by the database's lock, so it holds for all processes together.
	concurrency work.Concurrency
	// gates lets one of this process at a time ask for each lock.
	gates   map[work.LockName]chan struct{}
	leading leadership
}

var _ work.Store = (*Store)(nil)

// Open returns a Store for the database at url. It does not connect yet. With ca, the PEM
// certificates of the server's authority, every connection is encrypted and the server is verified,
// whatever the URL says; without it the URL decides. Numbers of concurrency that are not set are 1.
func Open(ctx context.Context, url, ca string, daily work.DailyLimits, concurrency work.Concurrency) (*Store, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		// The error may repeat a part of the URL, which holds the password.
		return nil, errors.New("the database's URL cannot be read")
	}
	if ca != "" {
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM([]byte(ca)) {
			return nil, errors.New("the database's CA certificate cannot be read")
		}
		config.ConnConfig.TLSConfig = &tls.Config{RootCAs: roots, ServerName: config.ConnConfig.Host, MinVersion: tls.VersionTLS12}
		// The default sslmode adds a second try without encryption.
		config.ConnConfig.Fallbacks = nil
	}
	config.MaxConns = maxConnections
	config.ConnConfig.ConnectTimeout = connectTimeout
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	concurrency.Works, concurrency.Unasked = max(concurrency.Works, 1), max(concurrency.Unasked, 1)
	gates := map[work.LockName]chan struct{}{}
	for name := range lockKeys {
		gates[name] = make(chan struct{}, 1)
	}
	return &Store{pool: pool, daily: daily, concurrency: concurrency, gates: gates}, nil
}

// Close closes the connections.
func (s *Store) Close() {
	s.resign()
	s.pool.Close()
}

func (s *Store) transaction(ctx context.Context, do func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, do)
}

// locked is a transaction that holds the one row of control. Whoever changes the state of any work
// uses it, so that these changes happen one after another.
func (s *Store) locked(ctx context.Context, do func(tx pgx.Tx, paused bool) error) error {
	return s.transaction(ctx, func(tx pgx.Tx) error {
		var paused bool
		if err := tx.QueryRow(ctx, `SELECT paused FROM control FOR UPDATE`).Scan(&paused); err != nil {
			return err
		}
		return do(tx, paused)
	})
}

const workColumns = `id, state, issue, requested_by, error, failure_code, pull_request_url, attempts, steps, tokens,
	create_time, start_time, end_time, not_before, waiting_for, ci, priority, merge_time, issue_number, issue_mark, schedule, kind,
	merge_note, merged_commit <> '', revert_url,
	model_priority, model_reason, parent, coalesce((SELECT issue_number FROM works p WHERE p.id = works.parent), 0),
	(SELECT jsonb_agg(jsonb_build_object('id', c.id, 'state', c.state, 'merged', c.merge_time IS NOT NULL,
			'pull_request_url', c.pull_request_url) ORDER BY c.create_time, c.id)
		FROM works c WHERE c.parent = works.id),
	(SELECT jsonb_agg(jsonb_build_object('id', d.id, 'merged', d.merge_time IS NOT NULL, 'guessed', dependencies.guessed) ORDER BY d.id)
		FROM dependencies JOIN works d ON d.id = dependencies.depends_on WHERE dependencies.work_id = works.id),
	(SELECT min(due_time) FROM timers WHERE timers.work_id = works.id),
	(SELECT jsonb_agg(jsonb_build_object('number', number, 'question', question, 'ask_time', ask_time,
			'answer', answer, 'answered_by', answered_by, 'answer_time', answer_time) ORDER BY number)
		FROM questions WHERE questions.work_id = works.id),
	(SELECT jsonb_agg(jsonb_build_object('number', number, 'request', request, 'requested_by', requested_by,
			'request_time', request_time, 'pull_request', pull_request) ORDER BY number)
		FROM revisions WHERE revisions.work_id = works.id)`

// scanWork reads workColumns, and then more.
func scanWork(row pgx.Row, more ...any) (work.Work, error) {
	var w work.Work
	var start, end, notBefore, merged, deadline *time.Time
	err := row.Scan(append([]any{&w.ID, &w.State, &w.Issue, &w.RequestedBy, &w.Error, &w.FailureCode, &w.PullRequestURL,
		&w.Attempts, &w.Steps, &w.Tokens, &w.CreateTime, &start, &end, &notBefore, &w.WaitingFor, &w.CI,
		&w.Priority, &merged, &w.IssueNumber, &w.IssueMark, &w.Schedule, &w.Kind, &w.MergeNote, &w.AutoMerged, &w.RevertURL, &w.ModelPriority, &w.PriorityReason, &w.Parent, &w.ParentIssue, &w.Parts, &w.DependsOn, &deadline, &w.Questions, &w.Revisions}, more...)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return work.Work{}, work.ErrNotFound
	}
	if err != nil {
		return work.Work{}, err
	}
	utc := func(t *time.Time) time.Time {
		if t == nil {
			return time.Time{}
		}
		return t.UTC()
	}
	w.CreateTime, w.StartTime, w.EndTime = w.CreateTime.UTC(), utc(start), utc(end)
	w.NotBefore, w.MergeTime, w.Deadline = utc(notBefore), utc(merged), utc(deadline)
	return w, nil
}

func getWork(ctx context.Context, tx pgx.Tx, id string) (work.Work, error) {
	return scanWork(tx.QueryRow(ctx, `SELECT `+workColumns+` FROM works WHERE id = $1`, id))
}

// addEvent records what came in. workID is nil if it belongs to no work.
func addEvent(ctx context.Context, tx pgx.Tx, workID *string, kind, key, by string) error {
	_, err := tx.Exec(ctx, `INSERT INTO events (work_id, kind, key, requested_by) VALUES ($1, $2, nullif($3, ''), $4)`,
		workID, kind, key, by)
	return err
}

// Add implements work.Store.
func (s *Store) Add(ctx context.Context, id string, submission work.Submission) (added work.Work, err error) {
	err = s.locked(ctx, func(tx pgx.Tx, _ bool) error {
		if submission.Key != "" {
			added, err = scanWork(tx.QueryRow(ctx,
				`SELECT `+workColumns+` FROM works WHERE id = (SELECT work_id FROM events WHERE key = $1)`, submission.Key))
			if !errors.Is(err, work.ErrNotFound) {
				return err
			}
		}
		if err := takeMark(ctx, tx, submission); err != nil {
			return err
		}
		if err := takeTime(ctx, tx, submission.Schedule, submission.ScheduleTime); err != nil {
			return err
		}
		blocked, err := anyUnmerged(ctx, tx, submission.DependsOn)
		if err != nil {
			return err
		}
		state, waitingFor, alike := work.StateQueued, work.WaitingFor(""), `state = 'queued' OR waiting_for = 'external'`
		if blocked {
			state, waitingFor, alike = work.StateWaiting, work.WaitingForDependency, `waiting_for = 'dependency'`
		}
		var count int
		var unasked int
		if err := tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE issue_number <> 0 OR schedule <> '') FROM works WHERE parent = '' AND (`+alike+`)`).Scan(&count, &unasked); err != nil {
			return err
		}
		if count >= MaxQueued || (submission.IssueNumber != 0 || submission.Schedule != "") && unasked >= maxQueuedUnasked {
			return work.ErrFull
		}
		if _, err := tx.Exec(ctx, `INSERT INTO works (id, state, waiting_for, issue, requested_by, priority, issue_number, issue_mark, schedule, kind)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`, id, string(state), string(waitingFor), submission.Issue, submission.By,
			string(submission.Priority), submission.IssueNumber, submission.IssueMark, submission.Schedule, string(submission.Kind)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO dependencies (work_id, depends_on) SELECT DISTINCT $1::text, unnest($2::text[])`, id, submission.DependsOn); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, &id, "submitted", submission.Key, submission.By); err != nil {
			return err
		}
		added, err = getWork(ctx, tx, id)
		return err
	})
	if err != nil {
		return work.Work{}, err
	}
	return added, nil
}

// Get implements work.Store.
func (s *Store) Get(ctx context.Context, id string) (work.Work, error) {
	return scanWork(s.pool.QueryRow(ctx, `SELECT `+workColumns+` FROM works WHERE id = $1`, id))
}

// List implements work.Store.
func (s *Store) List(ctx context.Context) ([]work.Work, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+workColumns+` FROM works ORDER BY create_time DESC, id LIMIT $1`, maxListed)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (work.Work, error) {
		w, err := scanWork(row)
		w.Issue, w.Questions, w.Revisions = "", nil, nil
		return w, err
	})
}

// Cancel implements work.Store.
func (s *Store) Cancel(ctx context.Context, id, by string) (canceled work.Work, err error) {
	err = s.locked(ctx, func(tx pgx.Tx, _ bool) error {
		current, err := getWork(ctx, tx, id)
		if err != nil {
			return err
		}
		// A part that a person canceled is not made again.
		if _, err := tx.Exec(ctx, `UPDATE works SET dropped = true WHERE id = $1 AND parent <> '' AND end_time IS NULL`, id); err != nil {
			return err
		}
		switch current.State {
		case work.StateQueued, work.StateWaiting:
			err = end(ctx, tx, id, work.Ending{State: work.StateCanceled})
		case work.StateRunning:
			_, err = tx.Exec(ctx, `UPDATE works SET cancel_requested = true WHERE id = $1`, id)
		default:
			return work.ErrEnded
		}
		if err != nil {
			return err
		}
		if err := addEvent(ctx, tx, &id, "canceled", "", by); err != nil {
			return err
		}
		canceled, err = getWork(ctx, tx, id)
		return err
	})
	if err != nil {
		return work.Work{}, err
	}
	return canceled, nil
}

// Pause implements work.Store.
func (s *Store) Pause(ctx context.Context, reason, by string) error {
	return s.locked(ctx, func(tx pgx.Tx, _ bool) error {
		if err := pause(ctx, tx, reason, ""); err != nil {
			return err
		}
		return addEvent(ctx, tx, nil, "paused", "", by)
	})
}

// pause stops new work. notice is what a person has to be told, or empty. Failures do not replace a
// credential that was refused: that is what has to be solved first.
func pause(ctx context.Context, tx pgx.Tx, reason string, notice work.NoticeKind) error {
	_, err := tx.Exec(ctx, `UPDATE control SET paused = true, pause_reason = $1, pause_notice = $2
		WHERE NOT ($2 = $3 AND pause_notice = $4)`, reason, string(notice), string(work.NoticeFailures), string(work.NoticeCredential))
	return err
}

// Resume implements work.Store. Whoever resumes takes the work to be running: if it is stopped again,
// that is told again, also on the same day.
func (s *Store) Resume(ctx context.Context, by string) error {
	return s.locked(ctx, func(tx pgx.Tx, _ bool) error {
		if _, err := tx.Exec(ctx, `UPDATE control SET paused = false, pause_reason = '', pause_notice = '', failures = 0, held_time = now(), merging_stopped = '',
				planning_stopped = '', plan_failures = 0, planning_resumed = CASE WHEN planning_stopped = '' THEN planning_resumed ELSE now() END`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM notices WHERE kind IN ($1, $2, $3, $4)`,
			string(work.NoticeFailures), string(work.NoticeCredential), string(work.NoticeMergingStopped), string(work.NoticePlanningStopped)); err != nil {
			return err
		}
		return addEvent(ctx, tx, nil, "resumed", "", by)
	})
}

// Status implements work.Store.
func (s *Store) Status(ctx context.Context) (work.Status, error) {
	status := work.Status{
		Works: map[work.State]int{}, Failures: map[string]int{}, Proposals: map[work.Outcome]int{}, Splits: map[work.State]int{}, DailyWorks: s.daily.Works, DailyTokens: s.daily.Tokens,
	}
	// One snapshot, so that the numbers fit together.
	options := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	err := pgx.BeginTxFunc(ctx, s.pool, options, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT paused, pause_reason, merging_stopped, planning_stopped FROM control`).
			Scan(&status.Paused, &status.PauseReason, &status.MergingStopped, &status.PlanningStopped); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*),
				count(*) FILTER (WHERE NOT edited AND ci <> $1 AND NOT EXISTS (SELECT FROM revisions WHERE work_id = works.id)),
				count(*) FILTER (WHERE merged_commit <> ''), count(*) FILTER (WHERE revert_url <> '')
			FROM works WHERE merge_time IS NOT NULL AND NOT EXISTS (SELECT FROM works c WHERE c.parent = works.id)`, string(work.CISuperseded)).
			Scan(&status.Merged, &status.MergedUnedited, &status.AutoMerged, &status.Reverted); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT
				count(*) FILTER (WHERE waiting_for = 'human'),
				coalesce(extract(epoch FROM now() - min(queued_time) FILTER (WHERE state = 'queued')), 0)::bigint,
				coalesce(avg((SELECT sum(extract(epoch FROM runs.end_time - runs.start_time)) FROM runs WHERE runs.work_id = works.id))
					FILTER (WHERE state IN ('succeeded', 'failed')), 0)::bigint,
				coalesce(avg(tokens) FILTER (WHERE state IN ('succeeded', 'failed')), 0)::bigint
			FROM works`).Scan(&status.UnansweredQuestions, &status.OldestQueuedSeconds, &status.AverageSeconds, &status.AverageTokens); err != nil {
			return err
		}
		var err error
		if status.TodayStarted, status.TodayTokens, err = usedToday(ctx, tx); err != nil {
			return err
		}
		running, err := tx.Query(ctx, `SELECT work_id FROM runs WHERE state = 'running' ORDER BY work_id`)
		if err != nil {
			return err
		}
		if status.Running, err = pgx.CollectRows(running, pgx.RowTo[string]); err != nil {
			return err
		}
		var name string
		var count int
		rows, err := tx.Query(ctx, `SELECT state, count(*) FROM works GROUP BY state`)
		if err != nil {
			return err
		}
		if _, err := pgx.ForEachRow(rows, []any{&name, &count}, func() error {
			status.Works[work.State(name)] = count
			return nil
		}); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT CASE outcome WHEN '' THEN 'open' ELSE outcome END, count(*) FROM proposals GROUP BY 1`)
		if err != nil {
			return err
		}
		if _, err := pgx.ForEachRow(rows, []any{&name, &count}, func() error {
			status.Proposals[work.Outcome(name)] = count
			return nil
		}); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT coalesce(sum(rounds), 0)::bigint FROM works`).Scan(&status.Replans); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT state, count(*) FROM works WHERE EXISTS (SELECT FROM works c WHERE c.parent = works.id) GROUP BY state`)
		if err != nil {
			return err
		}
		if _, err := pgx.ForEachRow(rows, []any{&name, &count}, func() error {
			status.Splits[work.State(name)] = count
			return nil
		}); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT failure_code, count(*) FROM works WHERE state = 'failed' GROUP BY failure_code`)
		if err != nil {
			return err
		}
		_, err = pgx.ForEachRow(rows, []any{&name, &count}, func() error {
			status.Failures[name] = count
			return nil
		})
		return err
	})
	return status, err
}

// usedToday returns how much work was begun today, and the tokens of all runs.
func usedToday(ctx context.Context, tx pgx.Tx) (started, tokens int, err error) {
	err = tx.QueryRow(ctx, `SELECT coalesce(sum(started), 0)::bigint, coalesce(sum(tokens), 0)::bigint
		FROM days WHERE day = `+today).Scan(&started, &tokens)
	return started, tokens, err
}

// noRoomToday says whether no more work may begin today.
func (s *Store) noRoomToday(started, tokens int) bool {
	return started >= s.daily.Works || s.daily.Tokens-tokens < s.daily.WorkTokens
}

// Prune implements work.Store. Everything that belongs to the work goes with it, also that
// other work depends on it: so it has to stay while that work is open. The lock keeps out a
// submission that is just about to depend on it.
func (s *Store) Prune(ctx context.Context, retention time.Duration) error {
	return s.locked(ctx, func(tx pgx.Tx, _ bool) error {
		if _, err := tx.Exec(ctx, `DELETE FROM works WHERE end_time < now() - $1::interval
				AND NOT EXISTS (SELECT FROM dependencies JOIN works w ON w.id = dependencies.work_id
					WHERE dependencies.depends_on = works.id AND w.end_time IS NULL)
				-- Its pull request may still be open, and has the schedule be skipped.
				AND NOT (pull_request_url <> '' AND merge_time IS NULL AND schedule IN (SELECT name FROM schedules)
					AND NOT EXISTS (SELECT FROM works newer WHERE newer.schedule = works.schedule AND newer.create_time > works.create_time))
				-- A task that was split is kept as a whole while any of it is open. Its parts stay as long as it
				-- does: they are how it is known to have been split, and go in the pass after it.
				AND NOT EXISTS (SELECT FROM works p WHERE p.id = works.parent)
				AND NOT EXISTS (SELECT FROM works c WHERE c.parent = works.id AND c.end_time IS NULL)
				-- A plan still has to see what becomes of its pull request.
				AND NOT (pull_request_url <> '' AND EXISTS (SELECT FROM proposals WHERE work_id = works.id AND outcome = ''))`, retention); err != nil {
			return fmt.Errorf("delete old work: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM events WHERE work_id IS NULL AND create_time < now() - $1::interval`, retention); err != nil {
			return fmt.Errorf("delete old events: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM notices WHERE day < `+today+` - $1::integer`, daysKept); err != nil {
			return fmt.Errorf("delete old notices: %w", err)
		}
		_, err := tx.Exec(ctx, `DELETE FROM days WHERE day < `+today+` - $1::integer`, daysKept)
		return err
	})
}
