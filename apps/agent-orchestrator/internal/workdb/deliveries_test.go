package workdb

import (
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

func addForIssue(t *testing.T, s *Store, id string, issue int) {
	t.Helper()
	_, err := s.Add(ctx, id, forIssue(issue, "mark of "+id))
	must(t, err)
}

// next returns the delivery that is due, and fails the test unless it is this one.
func next(t *testing.T, s *Store, workID string, kind work.DeliveryKind, question int) work.Delivery {
	t.Helper()
	d, found, err := s.NextDelivery(ctx)
	must(t, err)
	if !found || d.Work.ID != workID || d.Kind != kind || d.Number != question || d.ID == "" || d.Time.IsZero() {
		t.Fatalf("delivery = %+v, found = %v", d, found)
	}
	return d
}

func nothingToDeliver(t *testing.T, s *Store) {
	t.Helper()
	if d, found, err := s.NextDelivery(ctx); err != nil || found {
		t.Fatalf("delivery = %+v, err = %v", d, err)
	}
}

func openQuestions(t *testing.T, s *Store) []work.OpenQuestion {
	t.Helper()
	open, err := s.OpenQuestions(ctx)
	must(t, err)
	return open
}

func triesAreDue(t *testing.T, s *Store) {
	t.Helper()
	s.sql(t, `UPDATE deliveries SET next_try_time = now()`)
}

func TestTheEndOfWorkForAnIssueIsToldOnce(t *testing.T) {
	for _, state := range []work.State{work.StateSucceeded, work.StateFailed} {
		t.Run(string(state), func(t *testing.T) {
			s := newStore(t)
			addForIssue(t, s, "w1", 7)
			claim(t, s, "r1")
			must(t, s.Finish(ctx, "r1", work.Ending{State: state, FailureCode: "x", PullRequestURL: "url", CI: work.CIPassed}))

			d := next(t, s, "w1", work.DeliveryResult, 0)
			if d.Again || d.Work.State != state || d.Work.IssueNumber != 7 || d.Work.PullRequestURL != "url" || d.Work.CI != work.CIPassed {
				t.Errorf("delivery = %+v", d)
			}
			must(t, s.Delivered(ctx, d.ID, 100))
			triesAreDue(t, s)
			nothingToDeliver(t, s)
		})
	}
}

func TestWhatIsNotTold(t *testing.T) {
	for name, ending := range map[string]work.Ending{
		"canceled":  {State: work.StateCanceled},
		"merged":    {State: work.StateSucceeded, Merged: true},
		"put off":   {State: work.StateQueued},
		"an outage": {State: work.StateWaiting, WaitFor: work.WaitingForService},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			addForIssue(t, s, "w1", 7)
			claim(t, s, "r1")
			must(t, s.Finish(ctx, "r1", ending))
			nothingToDeliver(t, s)
		})
	}
	t.Run("without an issue", func(t *testing.T) {
		s := newStore(t)
		add(t, s, "w1")
		claim(t, s, "r1")
		ask(t, s, "r1", "A or B?", "")
		nothingToDeliver(t, s)
		_, err := s.Answer(ctx, "w1", 1, "A", "")
		must(t, err)
		claim(t, s, "r2")
		must(t, s.Finish(ctx, "r2", work.Ending{State: work.StateSucceeded}))
		nothingToDeliver(t, s)
	})
}

// The application stopped after it was handed out: before the comment, or after it.
func TestADeliveryThatIsNotKnownToBeSentIsTriedAgain(t *testing.T) {
	url := newDatabase(t)
	first := openStore(t, url)
	must(t, first.Migrate(ctx))
	addForIssue(t, first, "w1", 7)
	claim(t, first, "r1")
	must(t, first.Finish(ctx, "r1", work.Ending{State: work.StateFailed}))
	before := next(t, first, "w1", work.DeliveryResult, 0)
	first.Close()

	s := openStore(t, url)
	// Another process may still be at it.
	nothingToDeliver(t, s)
	var wait float64
	must(t, s.pool.QueryRow(ctx, `SELECT extract(epoch FROM next_try_time - now())::float8 FROM deliveries`).Scan(&wait))
	if wait < 90 {
		t.Errorf("tried again after %.0f seconds, while the first try may still go on", wait)
	}
	triesAreDue(t, s)
	after := next(t, s, "w1", work.DeliveryResult, 0)
	if after.ID != before.ID || !after.Again || !after.Time.Equal(before.Time) {
		t.Errorf("before = %+v, after = %+v", before, after)
	}
}

func TestADeliveryThatKeepsFailingIsGivenUpAndHoldsNothingBack(t *testing.T) {
	s := newStore(t)
	addForIssue(t, s, "w1", 7)
	claim(t, s, "r1")
	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateFailed}))
	next(t, s, "w1", work.DeliveryResult, 0)
	addForIssue(t, s, "w2", 8)
	claim(t, s, "r2")
	must(t, s.Finish(ctx, "r2", work.Ending{State: work.StateSucceeded}))
	must(t, s.Delivered(ctx, next(t, s, "w2", work.DeliveryResult, 0).ID, 1))

	s.sql(t, `UPDATE deliveries SET tries = $1`, maxDeliveryTries-1)
	triesAreDue(t, s)
	next(t, s, "w1", work.DeliveryResult, 0)
	triesAreDue(t, s)
	nothingToDeliver(t, s)
}

func TestAQuestionIsToldAndItsAnswerIsLookedFor(t *testing.T) {
	s := newStore(t)
	addForIssue(t, s, "w1", 7)
	claim(t, s, "r1")
	ask(t, s, "r1", "A or B?", "")
	if open := openQuestions(t, s); len(open) != 0 {
		t.Errorf("open before it was told = %+v", open)
	}

	d := next(t, s, "w1", work.DeliveryQuestion, 1)
	if len(d.Work.Questions) != 1 || d.Work.Questions[0].Text != "A or B?" || time.Until(d.Work.Deadline) < time.Hour {
		t.Errorf("work = %+v", d.Work)
	}
	must(t, s.Delivered(ctx, d.ID, 1<<33))
	if open := openQuestions(t, s); len(open) != 1 || open[0].Time.IsZero() || open[0] != (work.OpenQuestion{WorkID: "w1", Number: 1, Issue: 7, Comment: 1 << 33, Time: open[0].Time}) {
		t.Fatalf("open = %+v", open)
	}

	_, err := s.Answer(ctx, "w1", 1, "A", "github:octo")
	must(t, err)
	if open := openQuestions(t, s); len(open) != 0 {
		t.Errorf("open after the answer = %+v", open)
	}

	// What was written after the first question does not answer the second one.
	claim(t, s, "r2")
	ask(t, s, "r2", "C or D?", "")
	if open := openQuestions(t, s); len(open) != 0 {
		t.Errorf("open before the second was told = %+v", open)
	}
	must(t, s.Delivered(ctx, next(t, s, "w1", work.DeliveryQuestion, 2).ID, 1<<33+5))
	if open := openQuestions(t, s); len(open) != 1 || open[0].Number != 2 || open[0].Comment != 1<<33+5 {
		t.Errorf("open = %+v", open)
	}
}

func TestAQuestionThatIsSettledIsNotTold(t *testing.T) {
	for name, settle := range map[string]func(s *Store) error{
		"answered": func(s *Store) error { _, err := s.Answer(ctx, "w1", 1, "A", ""); return err },
		"canceled": func(s *Store) error { _, err := s.Cancel(ctx, "w1", ""); return err },
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			addForIssue(t, s, "w1", 7)
			claim(t, s, "r1")
			ask(t, s, "r1", "A or B?", "")
			must(t, settle(s))
			nothingToDeliver(t, s)
		})
	}
}

func TestAQuestionNobodyAnsweredIsTold(t *testing.T) {
	s := newStore(t)
	addForIssue(t, s, "w1", 7)
	claim(t, s, "r1")
	ask(t, s, "r1", "A or B?", "")
	must(t, s.Delivered(ctx, next(t, s, "w1", work.DeliveryQuestion, 1).ID, 5))
	s.sql(t, `UPDATE timers SET due_time = now() - interval '1 second'`)
	must(t, s.Heard(ctx, openQuestions(t, s)[0]))
	must(t, s.Fire(ctx))

	if d := next(t, s, "w1", work.DeliveryResult, 0); d.Work.FailureCode != "no_answer" {
		t.Errorf("delivery = %+v", d)
	}
	if open := openQuestions(t, s); len(open) != 0 {
		t.Errorf("open = %+v", open)
	}
}

// Nobody can reply where there is no comment.
func TestAQuestionWhoseIssueIsGoneHasNoReplies(t *testing.T) {
	s := newStore(t)
	addForIssue(t, s, "w1", 7)
	claim(t, s, "r1")
	ask(t, s, "r1", "A or B?", "")
	must(t, s.Delivered(ctx, next(t, s, "w1", work.DeliveryQuestion, 1).ID, 0))
	triesAreDue(t, s)
	nothingToDeliver(t, s)
	if open := openQuestions(t, s); len(open) != 0 {
		t.Errorf("open = %+v", open)
	}
}

func TestARunThatLostItsLeaseTellsNothing(t *testing.T) {
	s := newStore(t)
	addForIssue(t, s, "w1", 7)
	claim(t, s, "r1")
	crash(t, s)
	if err := s.Finish(ctx, "r1", work.Ending{State: work.StateFailed}); !errors.Is(err, work.ErrLeaseLost) {
		t.Fatalf("err = %v", err)
	}
	nothingToDeliver(t, s)
}

// A run can take an hour, and GitHub can be away: what was written in time counts all the same.
func TestAQuestionIsNotGivenUpBeforeItsRepliesWereReadAfterTheDeadline(t *testing.T) {
	s := newStore(t)
	addForIssue(t, s, "w1", 7)
	claim(t, s, "r1")
	ask(t, s, "r1", "A or B?", "")
	must(t, s.Delivered(ctx, next(t, s, "w1", work.DeliveryQuestion, 1).ID, 5))
	early := openQuestions(t, s)[0]
	time.Sleep(2 * time.Millisecond)
	s.sql(t, `UPDATE timers SET due_time = now()`)
	isOpen := func(want bool) {
		t.Helper()
		must(t, s.Fire(ctx))
		if got := get(t, s, "w1").State == work.StateWaiting; got != want {
			t.Fatalf("open = %v", got)
		}
	}
	isOpen(true)
	must(t, s.Heard(ctx, early))
	isOpen(true)
	must(t, s.Heard(ctx, openQuestions(t, s)[0]))
	isOpen(false)
}

func TestAQuestionWhoseRepliesCannotBeReadIsGivenUpInTheEnd(t *testing.T) {
	s := newStore(t)
	addForIssue(t, s, "w1", 7)
	claim(t, s, "r1")
	ask(t, s, "r1", "A or B?", "")
	must(t, s.Delivered(ctx, next(t, s, "w1", work.DeliveryQuestion, 1).ID, 5))
	s.sql(t, `UPDATE timers SET due_time = now() - interval '25 hours'`)
	must(t, s.Fire(ctx))
	if got := get(t, s, "w1"); got.FailureCode != "no_answer" {
		t.Errorf("work = %+v", got)
	}
}
