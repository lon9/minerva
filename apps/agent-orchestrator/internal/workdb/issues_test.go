package workdb

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

func forIssue(number int, mark string) work.Submission {
	return work.Submission{Issue: "x", IssueNumber: number, IssueMark: mark}
}

// isNew says whether the mark on issue 1 would begin work, and fails the test unless Add agrees.
func isNew(t *testing.T, s *Store, mark string) bool {
	t.Helper()
	// Issue 2 is always new.
	fresh, err := s.NewIssues(ctx, []codehost.Issue{{Number: 1, Mark: mark}, {Number: 2, Mark: "other"}})
	must(t, err)
	if !slices.ContainsFunc(fresh, func(i codehost.Issue) bool { return i.Number == 2 }) {
		t.Fatalf("new = %+v", fresh)
	}
	if len(fresh) == 1 {
		if _, err := s.Add(ctx, "no", forIssue(1, mark)); !errors.Is(err, work.ErrTaken) {
			t.Fatalf("err = %v", err)
		}
	}
	return len(fresh) == 2
}

func TestAMarkBeginsWorkOnce(t *testing.T) {
	s := newStore(t)
	if !isNew(t, s, "a") {
		t.Fatal("the first mark is not new")
	}
	added, err := s.Add(ctx, "w1", forIssue(1, "a"))
	must(t, err)
	if added.IssueNumber != 1 {
		t.Errorf("work = %+v", added)
	}
	if isNew(t, s, "a") || isNew(t, s, "b") {
		t.Error("an issue with open work is new")
	}

	_, err = s.Cancel(ctx, "w1", "")
	must(t, err)
	if isNew(t, s, "a") {
		t.Error("the same mark begins work again")
	}
	if !isNew(t, s, "b") {
		t.Error("a new mark begins no work")
	}
}

// Whoever closes the pull request would otherwise have the work begin again.
func TestAMarkMadeWhileTheModelWorksIsUsedUp(t *testing.T) {
	s := newStore(t)
	_, err := s.Add(ctx, "w1", forIssue(1, "a"))
	must(t, err)
	claim(t, s, "r1")
	if isNew(t, s, "b") {
		t.Fatal("an issue with open work is new")
	}
	// A run that works on it chooses its base first. A triage does not: what it saw is no work yet.
	must(t, s.SaveBase(ctx, "r1", gitrepo.Base{Branch: "main", Commit: "abc"}))
	must(t, s.AddUsage(ctx, "r1", 1, 1))
	if isNew(t, s, "c") {
		t.Fatal("an issue with open work is new")
	}
	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateCanceled}))

	if isNew(t, s, "c") {
		t.Error("the mark begins work after all")
	}
	// The model had seen nothing yet: that work was to make way.
	if !isNew(t, s, "b") {
		t.Error("the issue would never begin")
	}
}

func TestWorkThatWasTakenBackDoesNotCountForTheDay(t *testing.T) {
	s := newStore(t)
	for i, ending := range []work.Ending{{State: work.StateCanceled, NotBegun: true}, {State: work.StateCanceled}} {
		_, err := s.Add(ctx, fmt.Sprintf("w%d", i), forIssue(1, fmt.Sprint(i)))
		must(t, err)
		if got := claim(t, s, fmt.Sprintf("r%d", i)); got.Work.IssueMark != fmt.Sprint(i) {
			t.Errorf("claim = %+v", got)
		}
		must(t, s.Finish(ctx, fmt.Sprintf("r%d", i), ending))
		status, err := s.Status(ctx)
		must(t, err)
		if status.TodayStarted != i {
			t.Errorf("after %d: started = %d", i, status.TodayStarted)
		}
	}
}

func TestIssuesLeaveRoomForOtherWork(t *testing.T) {
	s := newStore(t)
	for i := range maxQueuedUnasked {
		_, err := s.Add(ctx, fmt.Sprintf("i%d", i), forIssue(i+10, fmt.Sprint(i)))
		must(t, err)
	}
	if _, err := s.Add(ctx, "more", forIssue(1, "a")); !errors.Is(err, work.ErrFull) {
		t.Errorf("err = %v", err)
	}
	add(t, s, "w1")
}

// The issue may stay open and marked for longer than the work is kept.
func TestAMarkIsRememberedWhenItsWorkIsDeleted(t *testing.T) {
	s := newStore(t)
	_, err := s.Add(ctx, "w1", forIssue(1, "a"))
	must(t, err)
	_, err = s.Cancel(ctx, "w1", "")
	must(t, err)
	s.sql(t, `UPDATE works SET end_time = now() - interval '2 days'`)
	must(t, s.Prune(ctx, 24*time.Hour))
	if _, err := s.Get(ctx, "w1"); !errors.Is(err, work.ErrNotFound) {
		t.Fatal(err)
	}

	if isNew(t, s, "a") {
		t.Error("the mark begins work again")
	}
}

func TestAnIssueThatFoundNoRoomIsStillNew(t *testing.T) {
	s := newStore(t)
	for i := range MaxQueued {
		add(t, s, fmt.Sprintf("w%d", i))
	}
	if _, err := s.Add(ctx, "more", forIssue(1, "a")); !errors.Is(err, work.ErrFull) {
		t.Fatal(err)
	}
	if !isNew(t, s, "a") {
		t.Error("the issue would never begin")
	}
}

func TestTwoProcessesBeginOneWorkForAnIssue(t *testing.T) {
	s := newStore(t)
	var wg sync.WaitGroup
	var added atomic.Int32
	for i := range 8 {
		wg.Go(func() {
			_, err := s.Add(ctx, fmt.Sprintf("w%d", i), forIssue(1, fmt.Sprint(i%2)))
			switch {
			case err == nil:
				added.Add(1)
			case !errors.Is(err, work.ErrTaken):
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if added.Load() != 1 {
		t.Errorf("added %d", added.Load())
	}
}

// Work that came in by the API has no issue, and as much of it as wanted.
func TestWorkWithoutAnIssueIsNotKeptOut(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	add(t, s, "w2")
}
