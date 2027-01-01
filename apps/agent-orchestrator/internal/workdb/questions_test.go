package workdb

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

const answerWithin = 7 * 24 * time.Hour

// ask has the run in progress end with a question.
func ask(t *testing.T, s *Store, runID, question, commit string) {
	t.Helper()
	must(t, s.Finish(ctx, runID, work.Ending{State: work.StateWaiting, WaitFor: work.WaitingForHuman, Delay: answerWithin,
		Question: &work.Question{Text: question, Progress: "notes on " + question, Commit: commit}}))
}

func nothingToClaim(t *testing.T, s *Store) {
	t.Helper()
	if c, found, err := s.Claim(ctx, "none", lease); err != nil || found {
		t.Fatalf("claimed %+v, err = %v", c, err)
	}
}

func TestAQuestionIsAnsweredAndTheWorkGoesOn(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")
	ask(t, s, "r1", "A or B?", "c1")

	nothingToClaim(t, s)
	got := get(t, s, "w1")
	if got.State != work.StateWaiting || got.WaitingFor != work.WaitingForHuman || got.Attempts != 0 ||
		len(got.Questions) != 1 || got.Questions[0].Number != 1 || got.Questions[0].Text != "A or B?" || got.Questions[0].AskTime.IsZero() {
		t.Fatalf("work = %+v", got)
	}
	if left := time.Until(got.Deadline); left < answerWithin-time.Minute || left > answerWithin+time.Minute {
		t.Errorf("deadline in %s", left)
	}

	answered, err := s.Answer(ctx, "w1", 1, "B", "me")
	must(t, err)
	if q := answered.Questions[0]; answered.State != work.StateQueued || answered.WaitingFor != "" || !answered.Deadline.IsZero() ||
		q.Answer != "B" || q.AnsweredBy != "me" || q.AnswerTime.IsZero() {
		t.Errorf("work = %+v", answered)
	}

	next := claim(t, s, "r2")
	if next.Kept != "c1" || next.Progress != "notes on A or B?" || len(next.Work.Questions) != 1 || next.Work.Questions[0].Answer != "B" {
		t.Errorf("claim = %+v", next)
	}

	// It is still there for a run after one that crashed.
	crash(t, s)
	if after := claim(t, s, "r3"); after.Kept != "c1" || after.Progress == "" || len(after.Work.Questions) != 1 {
		t.Errorf("claim = %+v", after)
	}

	// Nothing was changed when the second question came: the old commit is not to come back.
	ask(t, s, "r3", "C or D?", "")
	if _, err := s.Answer(ctx, "w1", 2, "D", "me"); err != nil {
		t.Fatal(err)
	}
	if last := claim(t, s, "r4"); last.Kept != "" || last.Progress != "notes on C or D?" || len(last.Work.Questions) != 2 || last.Work.Questions[1].Number != 2 {
		t.Errorf("claim = %+v", last)
	}
}

func TestAnswersThatFitNoOpenQuestion(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	refused := func(when, id string, number int, want error) {
		t.Helper()
		if _, err := s.Answer(ctx, id, number, "x", "me"); !errors.Is(err, want) {
			t.Errorf("%s: err = %v, want %v", when, err, want)
		}
	}
	refused("no such work", "nope", 1, work.ErrNotFound)
	refused("nothing asked", "w1", 1, work.ErrNoQuestion)

	claim(t, s, "r1")
	ask(t, s, "r1", "A or B?", "")
	refused("another number", "w1", 2, work.ErrNoQuestion)
	_, err := s.Answer(ctx, "w1", 1, "A", "me")
	must(t, err)
	refused("answered", "w1", 1, work.ErrNoQuestion)

	// An answer that was sent twice does not answer the next question.
	claim(t, s, "r2")
	ask(t, s, "r2", "C or D?", "")
	refused("the question before", "w1", 1, work.ErrNoQuestion)

	_, err = s.Cancel(ctx, "w1", "me")
	must(t, err)
	refused("canceled", "w1", 2, work.ErrNoQuestion)
}

func TestAQuestionNobodyAnswersEndsTheWork(t *testing.T) {
	url := newDatabase(t)
	first := openStore(t, url)
	must(t, first.Migrate(ctx))
	for i := range failuresToStop {
		id, run := fmt.Sprintf("w%d", i), fmt.Sprintf("r%d", i)
		add(t, first, id)
		claim(t, first, run)
		ask(t, first, run, "A or B?", "")
	}
	must(t, first.Fire(ctx))
	if got := get(t, first, "w0"); got.State != work.StateWaiting {
		t.Fatalf("ended before the deadline: %+v", got)
	}
	first.sql(t, `UPDATE timers SET due_time = now() - interval '1 second'`)
	first.Close()

	// After a restart, and only once.
	s := openStore(t, url)
	must(t, s.Fire(ctx))
	must(t, s.Fire(ctx))

	got := get(t, s, "w0")
	if got.State != work.StateFailed || got.FailureCode != "no_answer" || got.Error == "" || got.WaitingFor != "" || got.EndTime.IsZero() {
		t.Errorf("work = %+v", got)
	}
	var events, failed int
	must(t, s.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE kind = 'answer_deadline'`).Scan(&events))
	must(t, s.pool.QueryRow(ctx, `SELECT sum(failed) FROM days`).Scan(&failed))
	if events != failuresToStop || failed != failuresToStop {
		t.Errorf("%d events, %d failures", events, failed)
	}
	// People who do not answer are no sign that something is broken.
	if status, err := s.Status(ctx); err != nil || status.Paused {
		t.Errorf("status = %+v, err = %v", status, err)
	}
}

// An answer or a cancellation leaves no timer that could end the work later.
func TestNoTimerIsLeft(t *testing.T) {
	for name, leave := range map[string]func(s *Store) error{
		"answered": func(s *Store) error { _, err := s.Answer(ctx, "w1", 1, "A", ""); return err },
		"canceled": func(s *Store) error { _, err := s.Cancel(ctx, "w1", ""); return err },
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			add(t, s, "w1")
			claim(t, s, "r1")
			ask(t, s, "r1", "A or B?", "")
			must(t, leave(s))
			var timers int
			must(t, s.pool.QueryRow(ctx, `SELECT count(*) FROM timers`).Scan(&timers))
			if timers != 0 {
				t.Errorf("%d timers", timers)
			}
		})
	}
}

func TestACancellationWinsOverAQuestion(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")
	_, err := s.Cancel(ctx, "w1", "me")
	must(t, err)

	ask(t, s, "r1", "A or B?", "c1")

	if got := get(t, s, "w1"); got.State != work.StateCanceled || !got.Deadline.IsZero() {
		t.Errorf("work = %+v", got)
	}
}

func TestUnansweredQuestionsTakeNoRoomInTheQueue(t *testing.T) {
	s := newStore(t)
	add(t, s, "asks")
	claim(t, s, "r1")
	ask(t, s, "r1", "A or B?", "")
	for i := range MaxQueued {
		add(t, s, fmt.Sprintf("w%d", i))
	}
	status, err := s.Status(ctx)
	must(t, err)
	if status.UnansweredQuestions != 1 {
		t.Errorf("status = %+v", status)
	}

	// Its turn is counted from the answer, not from days ago.
	s.sql(t, `UPDATE works SET create_time = now() - interval '5 days' WHERE id = 'asks'`)
	_, err = s.Answer(ctx, "asks", 1, "A", "")
	must(t, err)
	status, err = s.Status(ctx)
	must(t, err)
	if status.UnansweredQuestions != 0 || status.OldestQueuedSeconds > 60 {
		t.Errorf("status = %+v", status)
	}
}

func TestAnsweredWorkGoesOnWhileNewWorkIsStopped(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")
	ask(t, s, "r1", "A or B?", "")
	add(t, s, "w2")
	must(t, s.Pause(ctx, "why", ""))
	_, err := s.Answer(ctx, "w1", 1, "A", "")
	must(t, err)

	if next := claim(t, s, "r2"); next.Work.ID != "w1" {
		t.Errorf("claimed %s", next.Work.ID)
	}
}

func TestUnendedWork(t *testing.T) {
	s := newStore(t)
	add(t, s, "asks")
	claim(t, s, "r1")
	ask(t, s, "r1", "A or B?", "")
	add(t, s, "queued")
	add(t, s, "canceled")
	_, err := s.Cancel(ctx, "canceled", "")
	must(t, err)

	unended, err := s.Unended(ctx)
	must(t, err)
	if fmt.Sprint(unended) != "[asks queued]" {
		t.Errorf("unended = %v", unended)
	}
}

// The database of the version before knows only one reason to wait.
func TestWaitingWorkOfTheFirstSchemaIsKept(t *testing.T) {
	s := openStore(t, newDatabase(t))
	must(t, s.migrate(ctx, schema[:1]))
	s.sql(t, `INSERT INTO works (id, state, issue, requested_by, not_before) VALUES ('w1', 'waiting', 'x', '', now())`)

	must(t, s.Migrate(ctx))

	if next := claim(t, s, "r1"); next.Work.ID != "w1" {
		t.Errorf("claim = %+v", next)
	}
}
