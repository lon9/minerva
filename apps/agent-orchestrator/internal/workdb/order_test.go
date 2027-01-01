package workdb

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// submit adds work that may depend on other work.
func submit(t *testing.T, s *Store, id string, priority work.Priority, dependsOn ...string) work.Work {
	t.Helper()
	w, err := s.Add(ctx, id, work.Submission{Issue: "issue of " + id, Priority: priority, DependsOn: dependsOn})
	must(t, err)
	return w
}

// complete runs the next work, which has to be id, to its end.
func complete(t *testing.T, s *Store, id string, ending work.Ending) {
	t.Helper()
	if c := claim(t, s, "run of "+id); c.Work.ID != id {
		t.Fatalf("claimed %s, want %s", c.Work.ID, id)
	}
	must(t, s.Finish(ctx, "run of "+id, ending))
}

func unmerged(t *testing.T, s *Store) []string {
	t.Helper()
	works, err := s.Unmerged(ctx)
	must(t, err)
	ids := []string{}
	for _, w := range works {
		ids = append(ids, w.ID)
	}
	slices.Sort(ids)
	return ids
}

func isBlocked(w work.Work) bool {
	return w.State == work.StateWaiting && w.WaitingFor == work.WaitingForDependency
}

// order is the order in which the works in the queue are begun.
func order(t *testing.T, s *Store, count int) []string {
	t.Helper()
	ids := []string{}
	for i := range count {
		run := fmt.Sprint("order", i)
		ids = append(ids, claim(t, s, run).Work.ID)
		must(t, s.Finish(ctx, run, work.Ending{State: work.StateSucceeded}))
	}
	return ids
}

func TestTheNextWork(t *testing.T) {
	for name, c := range map[string]struct {
		prepare func(t *testing.T, s *Store)
		want    []string
	}{
		"in the order they came": {func(t *testing.T, s *Store) {
			submit(t, s, "b", "")
			submit(t, s, "a", "")
		}, []string{"b", "a"}},
		"the priority a person gave": {func(t *testing.T, s *Store) {
			submit(t, s, "low", work.PriorityLow)
			submit(t, s, "none", "")
			submit(t, s, "medium", work.PriorityMedium)
			submit(t, s, "high", work.PriorityHigh)
		}, []string{"high", "none", "medium", "low"}},
		"more work behind it": {func(t *testing.T, s *Store) {
			submit(t, s, "alone", "")
			submit(t, s, "one behind", "")
			submit(t, s, "two behind", "")
			submit(t, s, "x", "", "one behind")
			submit(t, s, "y", "", "two behind")
			submit(t, s, "z", "", "y")
		}, []string{"two behind", "one behind", "alone"}},
		"ended work behind it does not count": {func(t *testing.T, s *Store) {
			submit(t, s, "first", "")
			submit(t, s, "second", "")
			submit(t, s, "x", "", "second")
			_, err := s.Cancel(ctx, "x", "")
			must(t, err)
		}, []string{"first", "second"}},
		"a day in the queue before the work behind": {func(t *testing.T, s *Store) {
			submit(t, s, "needed", "")
			submit(t, s, "x", "", "needed")
			submit(t, s, "old", "")
			s.sql(t, `UPDATE works SET queued_time = now() - interval '25 hours' WHERE id = 'old'`)
		}, []string{"old", "needed"}},
		"a person's priority before a day in the queue": {func(t *testing.T, s *Store) {
			submit(t, s, "old", "")
			s.sql(t, `UPDATE works SET queued_time = now() - interval '9 days' WHERE id = 'old'`)
			submit(t, s, "high", work.PriorityHigh)
		}, []string{"high", "old"}},
		"begun work before all other": {func(t *testing.T, s *Store) {
			submit(t, s, "begun", work.PriorityLow)
			claim(t, s, "r")
			must(t, s.Finish(ctx, "r", work.Ending{State: work.StateQueued}))
			submit(t, s, "high", work.PriorityHigh)
		}, []string{"begun", "high"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			c.prepare(t, s)
			if got := order(t, s, len(c.want)); !slices.Equal(got, c.want) {
				t.Errorf("order = %q, want %q", got, c.want)
			}
		})
	}
}

func TestWhileNewWorkIsStoppedOnlyBegunWorkGoesOnWhateverThePriority(t *testing.T) {
	s := newStore(t)
	submit(t, s, "begun", work.PriorityLow)
	claim(t, s, "r")
	must(t, s.Finish(ctx, "r", work.Ending{State: work.StateQueued}))
	submit(t, s, "high", work.PriorityHigh)
	must(t, s.Pause(ctx, "x", ""))

	complete(t, s, "begun", work.Ending{State: work.StateSucceeded})
	nothingToClaim(t, s)
}

func TestWorkBeginsWhenAllItDependsOnIsMerged(t *testing.T) {
	url := newDatabase(t)
	first := openStore(t, url)
	must(t, first.Migrate(ctx))
	submit(t, first, "a", "")
	submit(t, first, "b", "")
	added := submit(t, first, "c", work.PriorityHigh, "b", "a", "b")
	if !isBlocked(added) || added.Priority != work.PriorityHigh || !slices.Equal(added.DependsOn, []work.Dependency{{ID: "a"}, {ID: "b"}}) {
		t.Fatalf("work = %+v", added)
	}
	first.Close()

	s := openStore(t, url)
	// The pull request of a is open when a ends, and that of b was merged before.
	complete(t, s, "a", work.Ending{State: work.StateSucceeded, PullRequestURL: pullURL})
	complete(t, s, "b", work.Ending{State: work.StateSucceeded, PullRequestURL: pullURL, Merged: true})
	nothingToClaim(t, s)
	if got := unmerged(t, s); !slices.Equal(got, []string{"a"}) {
		t.Errorf("unmerged = %q", got)
	}
	if list, err := s.List(ctx); err != nil || !isBlocked(list[0]) || !slices.Equal(list[0].DependsOn, []work.Dependency{{ID: "a"}, {ID: "b", Merged: true}}) {
		t.Errorf("list = %+v, err = %v", list, err)
	}

	s.sql(t, `UPDATE works SET queued_time = now() - interval '9 days'`)
	must(t, s.SettleMerge(ctx, "a", true, ""))
	got := get(t, s, "c")
	if got.State != work.StateQueued || got.WaitingFor != "" || get(t, s, "a").MergeTime.IsZero() {
		t.Errorf("work = %+v", got)
	}
	if status, err := s.Status(ctx); err != nil || status.OldestQueuedSeconds > 60 {
		t.Errorf("the time it was blocked counts as time in the queue: %+v, err = %v", status, err)
	}
	if got := unmerged(t, s); len(got) != 0 {
		t.Errorf("unmerged = %q", got)
	}
	// Again changes nothing.
	must(t, s.SettleMerge(ctx, "a", true, ""))
	complete(t, s, "c", work.Ending{State: work.StateSucceeded})
}

func TestWorkThatDependsOnMergedWorkIsQueued(t *testing.T) {
	s := newStore(t)
	submit(t, s, "a", "")
	complete(t, s, "a", work.Ending{State: work.StateSucceeded, Merged: true})
	if got := submit(t, s, "b", "", "a"); got.State != work.StateQueued {
		t.Errorf("work = %+v", got)
	}
}

// Work that failed or was canceled can still have a pull request that a person merges.
func TestWorkThatEndedOtherwiseIsStillLookedAt(t *testing.T) {
	s := newStore(t)
	submit(t, s, "failed", "")
	complete(t, s, "failed", work.Ending{State: work.StateFailed, PullRequestURL: pullURL})
	submit(t, s, "canceled", "")
	submit(t, s, "x", "", "failed")
	submit(t, s, "y", "", "canceled")
	if got := unmerged(t, s); !slices.Equal(got, []string{"failed"}) {
		t.Errorf("unmerged = %q", got)
	}
	_, err := s.Cancel(ctx, "canceled", "")
	must(t, err)

	if got := unmerged(t, s); !slices.Equal(got, []string{"canceled", "failed"}) {
		t.Errorf("unmerged = %q", got)
	}
	nothingToClaim(t, s)
}

func TestWorkIsGivenUpWhenWhatItDependsOnWillNotBeMerged(t *testing.T) {
	s := newStore(t)
	submit(t, s, "a", "")
	submit(t, s, "other", "")
	submit(t, s, "b", "", "a")
	submit(t, s, "c", "", "b", "other")
	submit(t, s, "d", "", "a")
	submit(t, s, "unrelated", "", "other")
	complete(t, s, "a", work.Ending{State: work.StateSucceeded, PullRequestURL: pullURL})

	must(t, s.SettleMerge(ctx, "a", false, ""))

	if got := get(t, s, "a"); got.State != work.StateSucceeded || !got.MergeTime.IsZero() {
		t.Errorf("a = %+v", got)
	}
	for _, id := range []string{"b", "c", "d"} {
		if got := get(t, s, id); got.State != work.StateCanceled || got.Error == "" || got.EndTime.IsZero() {
			t.Errorf("%s = %+v", id, got)
		}
	}
	if !isBlocked(get(t, s, "unrelated")) {
		t.Error("unrelated work was given up")
	}
	// It says nothing about the application.
	if paused(t, s) {
		t.Error("new work was stopped")
	}
	if got := unmerged(t, s); len(got) != 0 {
		t.Errorf("unmerged = %q", got)
	}
}

func TestAddRefusesUnknownDependencies(t *testing.T) {
	s := newStore(t)
	submit(t, s, "a", "")
	for _, dependsOn := range [][]string{{"nope"}, {"a", "nope"}, {"b"}} {
		if _, err := s.Add(ctx, "b", work.Submission{Issue: "x", DependsOn: dependsOn}); !errors.Is(err, work.ErrNoDependency) {
			t.Errorf("%q: err = %v", dependsOn, err)
		}
	}
	if list, err := s.List(ctx); err != nil || len(list) != 1 {
		t.Errorf("list = %+v, err = %v", list, err)
	}
}

func TestARepeatedRequestReturnsTheWorkWhateverItDependsOn(t *testing.T) {
	s := newStore(t)
	submit(t, s, "a", "")
	_, err := s.Add(ctx, "b", work.Submission{Issue: "x", Key: "key", DependsOn: []string{"a"}})
	must(t, err)
	got, err := s.Add(ctx, "c", work.Submission{Issue: "x", Key: "key", DependsOn: []string{"gone"}})
	if err != nil || got.ID != "b" {
		t.Errorf("work = %+v, err = %v", got, err)
	}
}

// Pull requests that nobody merges must not keep other work out.
func TestBlockedWorkHasALimitOfItsOwn(t *testing.T) {
	s := newStore(t)
	submit(t, s, "a", "")
	for i := range MaxQueued {
		submit(t, s, fmt.Sprint("b", i), "", "a")
	}
	if _, err := s.Add(ctx, "more", work.Submission{Issue: "x", DependsOn: []string{"a"}}); !errors.Is(err, work.ErrFull) {
		t.Errorf("err = %v", err)
	}
	submit(t, s, "free", "")
}

func TestPruneKeepsWhatOpenWorkDependsOn(t *testing.T) {
	s := newStore(t)
	submit(t, s, "a", "")
	complete(t, s, "a", work.Ending{State: work.StateSucceeded, PullRequestURL: pullURL})
	submit(t, s, "b", "", "a")
	s.sql(t, `UPDATE works SET end_time = now() - interval '100 days' WHERE id = 'a'`)

	must(t, s.Prune(ctx, 90*24*time.Hour))
	if !isBlocked(get(t, s, "b")) || get(t, s, "a").ID != "a" {
		t.Error("the work b depends on is gone")
	}

	_, err := s.Cancel(ctx, "b", "")
	must(t, err)
	must(t, s.Prune(ctx, 90*24*time.Hour))
	if _, err := s.Get(ctx, "a"); !errors.Is(err, work.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestWorkFromBeforePrioritiesGoesOn(t *testing.T) {
	s := openStore(t, newDatabase(t))
	must(t, s.migrate(ctx, schema[:3]))
	s.sql(t, `INSERT INTO works (id, state, issue, requested_by) VALUES ('a', 'queued', 'x', 'me')`)
	must(t, s.Migrate(ctx))
	if got := claim(t, s, "r").Work; got.ID != "a" || got.Priority != "" || got.DependsOn != nil {
		t.Errorf("work = %+v", got)
	}
}

// A person can merge or close the pull request instead of answering the question about it.
func TestAPullRequestIsFollowedWhileAQuestionWaits(t *testing.T) {
	for name, c := range map[string]struct {
		merged   bool
		asked, x work.State
	}{
		"merged": {merged: true, asked: work.StateSucceeded, x: work.StateQueued},
		"closed": {merged: false, asked: work.StateCanceled, x: work.StateCanceled},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			submit(t, s, "a", "")
			claim(t, s, "r1")
			publish(t, s, "r1", "c1")
			submit(t, s, "x", "", "a")
			if got := unmerged(t, s); len(got) != 0 {
				t.Errorf("work that looks at its pull request itself is followed: %q", got)
			}
			due(t, s)
			claim(t, s, "r2")
			must(t, s.Finish(ctx, "r2", work.Ending{State: work.StateWaiting, WaitFor: work.WaitingForHuman, Delay: time.Hour,
				Question: &work.Question{Text: "A or B?"}}))
			if got := unmerged(t, s); !slices.Equal(got, []string{"a"}) {
				t.Fatalf("unmerged = %q", got)
			}

			must(t, s.SettleMerge(ctx, "a", c.merged, ""))

			a := get(t, s, "a")
			if a.State != c.asked || a.EndTime.IsZero() || !a.Deadline.IsZero() || a.MergeTime.IsZero() == c.merged {
				t.Errorf("a = %+v", a)
			}
			if x := get(t, s, "x"); x.State != c.x {
				t.Errorf("x = %+v", x)
			}
		})
	}
}

// The question was answered while the pull request was looked at: the next run sees that it is closed.
func TestWorkThatWentOnIsNotGivenUp(t *testing.T) {
	s := newStore(t)
	submit(t, s, "a", "")
	submit(t, s, "x", "", "a")
	must(t, s.SettleMerge(ctx, "a", false, ""))
	if get(t, s, "a").State != work.StateQueued || !isBlocked(get(t, s, "x")) {
		t.Error("open work was given up")
	}
}

// Prune must not take the work that a submission in progress depends on.
func TestPruneWaitsForASubmission(t *testing.T) {
	s := newStore(t)
	submit(t, s, "a", "")
	complete(t, s, "a", work.Ending{State: work.StateSucceeded, PullRequestURL: pullURL})
	s.sql(t, `UPDATE works SET end_time = now() - interval '100 days' WHERE id = 'a'`)
	pruned := make(chan error, 1)

	must(t, s.locked(ctx, func(tx pgx.Tx, _ bool) error {
		if _, err := tx.Exec(ctx, `INSERT INTO works (id, state, waiting_for, issue, requested_by) VALUES ('b', 'waiting', 'dependency', 'x', '')`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO dependencies VALUES ('b', 'a')`); err != nil {
			return err
		}
		go func() { pruned <- s.Prune(ctx, 90*24*time.Hour) }()
		// Long enough for Prune to come to the lock.
		time.Sleep(300 * time.Millisecond)
		return nil
	}))

	must(t, <-pruned)
	if got := get(t, s, "b"); len(got.DependsOn) != 1 {
		t.Errorf("b = %+v", got)
	}
}
