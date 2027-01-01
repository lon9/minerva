package workdb

import (
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// endWith has the work open a pull request and end.
func endWith(t *testing.T, s *Store, runID string, ending work.Ending) {
	t.Helper()
	claim(t, s, runID)
	must(t, s.SavePublication(ctx, runID, work.Publication{Commit: "c-" + runID}))
	must(t, s.AddUsage(ctx, runID, 3, 40))
	must(t, s.Finish(ctx, runID, ending))
}

var opened = work.Ending{State: work.StateSucceeded, PullRequestURL: "url", CI: work.CIPassed}

func reviewed(t *testing.T, s *Store) []work.Reviewed {
	t.Helper()
	got, err := s.Reviewed(ctx)
	must(t, err)
	return got
}

func TestWhichPullRequestsAreLookedAt(t *testing.T) {
	failed, superseded, merged, canceled, without := opened, opened, opened, opened, opened
	failed.State, failed.FailureCode, failed.CI = work.StateFailed, "ci_failed", work.CIFailed
	superseded.CI, merged.Merged, canceled.State, without.PullRequestURL = work.CISuperseded, true, work.StateCanceled, ""
	for name, c := range map[string]struct {
		ending work.Ending
		want   bool
	}{
		"succeeded": {opened, true}, "CI failed": {failed, true}, "superseded": {superseded, false},
		"merged": {merged, false}, "canceled": {canceled, false}, "no pull request": {without, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			add(t, s, "w1")
			endWith(t, s, "r1", c.ending)
			if got := reviewed(t, s); (len(got) == 1) != c.want {
				t.Errorf("reviewed = %+v", got)
			}
		})
	}
}

func TestPullRequestsAreNotLookedAtForever(t *testing.T) {
	for name, stop := range map[string]func(s *Store) error{
		"merged": func(s *Store) error { return s.SettleMerge(ctx, "w1", true, "") },
		"closed": func(s *Store) error { return s.SettleMerge(ctx, "w1", false, "") },
		"late": func(s *Store) error {
			_, err := s.pool.Exec(ctx, `UPDATE works SET review_until = review_until - interval '14 days'`)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			add(t, s, "w1")
			endWith(t, s, "r1", opened)
			must(t, stop(s))
			if got := reviewed(t, s); len(got) != 0 {
				t.Errorf("reviewed = %+v", got)
			}
			if err := s.Revise(ctx, "w1", []int64{5}, work.Revision{}); !errors.Is(err, work.ErrTaken) || get(t, s, "w1").State != work.StateSucceeded {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestARevisionHasTheWorkGoOn(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	endWith(t, s, "r1", opened)
	add(t, s, "other")

	must(t, s.Revise(ctx, "w1", []int64{10}, work.Revision{Text: "Do it", RequestedBy: "github:octo", PullRequest: 7}))

	w := get(t, s, "w1")
	if w.State != work.StateQueued || !w.EndTime.IsZero() || w.CI != "" || len(w.Revisions) != 1 {
		t.Fatalf("work = %+v", w)
	}
	if r := w.Revisions[0]; r.Number != 1 || r.Text != "Do it" || r.RequestedBy != "github:octo" || r.PullRequest != 7 || r.Time.IsZero() {
		t.Errorf("revision = %+v", r)
	}
	if err := s.Revise(ctx, "w1", []int64{11}, work.Revision{}); !errors.Is(err, work.ErrTaken) || len(reviewed(t, s)) != 0 {
		t.Errorf("open work is revised: %v", err)
	}
	c := claim(t, s, "r2")
	if c.Work.ID != "w1" || c.StepsBefore != 3 || c.TokensBefore != 40 || c.Work.Attempts != 1 || c.Kept != "" || c.Publication == nil || c.Publication.Commit != "c-r1" {
		t.Errorf("claim = %+v", c)
	}

	must(t, s.Finish(ctx, "r2", opened))
	got := reviewed(t, s)
	if len(got) != 1 || len(got[0].Seen) != 1 || got[0].Seen[0] != 10 {
		t.Fatalf("reviewed = %+v", got)
	}
	if err := s.Revise(ctx, "w1", []int64{10}, work.Revision{}); !errors.Is(err, work.ErrTaken) {
		t.Errorf("the same review counts again: %v", err)
	}
	if list, err := s.List(ctx); err != nil || list[0].Revisions != nil || list[1].Revisions != nil {
		t.Errorf("list = %+v, err = %v", list, err)
	}
}

func TestARevisionIsToldOnThePullRequest(t *testing.T) {
	for name, issue := range map[string]int{"for an issue": 3, "for none": 0} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			if issue > 0 {
				addForIssue(t, s, "w1", issue)
			} else {
				add(t, s, "w1")
			}
			endWith(t, s, "r1", opened)
			must(t, s.Revise(ctx, "w1", []int64{1}, work.Revision{PullRequest: 7}))
			// The issue is still told of the first result.
			if issue > 0 {
				must(t, s.Delivered(ctx, next(t, s, "w1", work.DeliveryResult, 0).ID, 1))
			}
			nothingToDeliver(t, s)
			claim(t, s, "r2")
			must(t, s.Finish(ctx, "r2", opened))
			if d := next(t, s, "w1", work.DeliveryResult, 1); len(d.Work.Revisions) != 1 || d.Work.Revisions[0].PullRequest != 7 {
				t.Errorf("delivery = %+v", d)
			}
		})
	}
}

func TestRevisionsHaveALimitThatIsToldOnce(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	endWith(t, s, "r", opened)
	for i := range work.MaxRevisions {
		must(t, s.Revise(ctx, "w1", []int64{int64(i + 1)}, work.Revision{PullRequest: 7}))
		run := string(rune('a' + i))
		claim(t, s, run)
		must(t, s.Finish(ctx, run, opened))
		must(t, s.Delivered(ctx, next(t, s, "w1", work.DeliveryResult, i+1).ID, 1))
	}

	if err := s.Revise(ctx, "w1", []int64{100}, work.Revision{PullRequest: 7}); !errors.Is(err, work.ErrTooManyRevisions) {
		t.Fatalf("err = %v", err)
	}

	next(t, s, "w1", work.DeliveryLimit, work.MaxRevisions)
	if w := get(t, s, "w1"); w.State != work.StateSucceeded || len(w.Revisions) != work.MaxRevisions {
		t.Errorf("work = %+v", w)
	}
	if got := reviewed(t, s); len(got) != 0 {
		t.Errorf("reviewed = %+v", got)
	}
	must(t, s.Prune(ctx, time.Hour))
}

func TestAReviewThatWasBegunEarlierIsNotLost(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	endWith(t, s, "r1", opened)
	for i, ids := range [][]int64{{200, 201}, {100}} {
		must(t, s.Revise(ctx, "w1", ids, work.Revision{PullRequest: 7}))
		run := string(rune('a' + i))
		claim(t, s, run)
		must(t, s.Finish(ctx, run, opened))
	}
	if got := reviewed(t, s); len(got) != 1 || len(got[0].Seen) != 3 {
		t.Errorf("reviewed = %+v", got)
	}
	if err := s.Revise(ctx, "w1", []int64{300, 201}, work.Revision{}); !errors.Is(err, work.ErrTaken) {
		t.Errorf("err = %v", err)
	}
}

func TestFailedRevisionsDoNotStopOtherWork(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	endWith(t, s, "r1", opened)
	failed := opened
	failed.State, failed.FailureCode = work.StateFailed, "no_changes"
	for i := range failuresToStop {
		must(t, s.Revise(ctx, "w1", []int64{int64(i + 1)}, work.Revision{PullRequest: 7}))
		run := string(rune('a' + i))
		claim(t, s, run)
		must(t, s.Finish(ctx, run, failed))
	}
	if status, err := s.Status(ctx); err != nil || status.Paused {
		t.Errorf("status = %+v, err = %v", status, err)
	}
	failed.Stop = "a key"
	must(t, s.Revise(ctx, "w1", []int64{50}, work.Revision{PullRequest: 7}))
	claim(t, s, "key")
	must(t, s.Finish(ctx, "key", failed))
	if status, err := s.Status(ctx); err != nil || !status.Paused {
		t.Errorf("a refused key: status = %+v, err = %v", status, err)
	}

	// Meanwhile nothing begins, and the request is not used up.
	if err := s.Revise(ctx, "w1", []int64{60}, work.Revision{PullRequest: 7}); !errors.Is(err, work.ErrTaken) {
		t.Errorf("while paused: %v", err)
	}
	must(t, s.Resume(ctx, ""))
	must(t, s.Revise(ctx, "w1", []int64{60}, work.Revision{PullRequest: 7}))
}

func TestACancelThatCameTooLateDoesNotEndARevision(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")
	must(t, s.SavePublication(ctx, "r1", work.Publication{Commit: "c"}))
	_, err := s.Cancel(ctx, "w1", "")
	must(t, err)
	must(t, s.Finish(ctx, "r1", opened))
	must(t, s.Revise(ctx, "w1", []int64{1}, work.Revision{PullRequest: 7}))
	claim(t, s, "r2")
	must(t, s.Renew(ctx, "r2", lease))
}

func TestAQuestionAboutARevisionIsAskedOnThePullRequest(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	endWith(t, s, "r1", opened)
	must(t, s.Revise(ctx, "w1", []int64{1}, work.Revision{PullRequest: 7}))
	claim(t, s, "r2")
	must(t, s.Finish(ctx, "r2", work.Ending{State: work.StateWaiting, WaitFor: work.WaitingForHuman, Delay: time.Hour, Question: &work.Question{Text: "Which?"}}))
	must(t, s.Delivered(ctx, next(t, s, "w1", work.DeliveryQuestion, 1).ID, 99))
	if open := openQuestions(t, s); len(open) != 1 || open[0].Issue != 7 || open[0].Comment != 99 {
		t.Errorf("open = %+v", open)
	}
}
