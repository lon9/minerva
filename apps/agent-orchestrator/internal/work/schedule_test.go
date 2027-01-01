package work

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/repoconfig"
)

var noon = time.Date(2027, 1, 6, 12, 0, 0, 0, time.UTC)

func dueNow(name string, last Work) Due {
	return Due{Schedule: repoconfig.Schedule{Name: name, Issue: "Tidy up, secret"}, Time: noon, Last: last}
}

func scheduler(t *testing.T, store *fakeStore, r runner) *Manager {
	return &Manager{store: store, ctx: t.Context(), wake: make(chan struct{}, 1), runner: r,
		options: Options{Redact: func(s string) string { return strings.ReplaceAll(s, "secret", "[redacted]") }}}
}

func TestAScheduleBeginsWork(t *testing.T) {
	t.Parallel()
	store := &fakeStore{dueNow: []Due{dueNow("tidy", Work{})}}
	m := scheduler(t, store, runner{schedules: func() ([]repoconfig.Schedule, error) {
		return []repoconfig.Schedule{{Name: "tidy"}}, nil
	}})

	if wait := m.schedule(); wait != intakeInterval {
		t.Errorf("wait = %v", wait)
	}

	if len(store.schedules) != 1 || len(store.added) != 1 {
		t.Fatalf("schedules = %+v, added = %+v", store.schedules, store.added)
	}
	got := store.added[0]
	if got.Issue != "Tidy up, [redacted]" || got.By != "schedule:tidy" || got.Schedule != "tidy" || !got.ScheduleTime.Equal(noon) {
		t.Errorf("added = %+v", got)
	}
}

func TestScheduledWorkHasTheSameIDEachTime(t *testing.T) {
	first, later := dueNow("tidy", Work{}), dueNow("tidy", Work{})
	later.Time = noon.Add(24 * time.Hour)
	elsewhere := first
	elsewhere.Time = noon.In(time.FixedZone("", 3600))
	if scheduledID(first) != scheduledID(elsewhere) || scheduledID(first) == scheduledID(later) ||
		scheduledID(first) == scheduledID(dueNow("other", Work{})) {
		t.Error("the id does not stand for the schedule and its time")
	}
}

func TestAScheduleIsSkippedWhileItsLastWorkIsOpen(t *testing.T) {
	t.Parallel()
	const url = "https://github.com/o/r/pull/1"
	for name, c := range map[string]struct {
		last  Work
		merge Merge
		asked bool
		skip  bool
	}{
		"not ended":           {Work{ID: "w"}, MergeDone, false, true},
		"no pull request":     {Work{ID: "w", EndTime: noon}, MergeOpen, false, false},
		"known to be merged":  {Work{ID: "w", EndTime: noon, PullRequestURL: url, MergeTime: noon}, MergeOpen, false, false},
		"pull request open":   {Work{ID: "w", EndTime: noon, PullRequestURL: url}, MergeOpen, true, true},
		"pull request merged": {Work{ID: "w", EndTime: noon, PullRequestURL: url}, MergeDone, true, false},
		"pull request closed": {Work{ID: "w", EndTime: noon, PullRequestURL: url}, MergeNever, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			store, asked := &fakeStore{dueNow: []Due{dueNow("tidy", c.last)}}, false
			scheduler(t, store, runner{merge: func(Work) (Merge, error) { asked = true; return c.merge, nil }}).schedule()
			if skipped := len(store.skipped) == 1; skipped != c.skip || (len(store.added) == 1) == c.skip || asked != c.asked {
				t.Errorf("skipped = %v, added = %+v, asked = %v", store.skipped, store.added, asked)
			}
		})
	}
}

func TestSchedulesThatCannotBeReadChangeNothing(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		err  error
		want time.Duration
	}{
		"away":        {fault.Mark(errors.New("x"), fault.Temporary), intakeInterval},
		"broken file": {errors.New("x"), intakeRetry},
	} {
		t.Run(name, func(t *testing.T) {
			store := &fakeStore{dueNow: []Due{dueNow("tidy", Work{})}}
			m := scheduler(t, store, runner{schedules: func() ([]repoconfig.Schedule, error) { return nil, c.err }})
			if wait := m.schedule(); wait != c.want || len(store.added) != 0 || store.schedules != nil {
				t.Errorf("wait = %v, added = %+v", wait, store.added)
			}
		})
	}
}

func TestOneScheduleThatCannotBeginKeepsNoOtherBack(t *testing.T) {
	t.Parallel()
	stuck := dueNow("stuck", Work{ID: "w", EndTime: noon, PullRequestURL: "https://github.com/o/r/pull/1"})
	store := &fakeStore{dueNow: []Due{stuck, dueNow("tidy", Work{})}}
	m := scheduler(t, store, runner{merge: func(Work) (Merge, error) { return MergeOpen, errors.New("x") }})
	if m.schedule(); len(store.added) != 1 || store.added[0].Schedule != "tidy" || len(store.skipped) != 0 {
		t.Errorf("added = %+v, skipped = %v", store.added, store.skipped)
	}

	// Nothing is recorded, so it is due again at the next look.
	store.addErr = ErrFull
	if wait := m.schedule(); wait != intakeInterval && wait != intakeRetry || len(store.skipped) != 0 {
		t.Errorf("wait = %v, skipped = %v", wait, store.skipped)
	}
}

func TestTheWorkerLooksAtTheSchedules(t *testing.T) {
	t.Parallel()
	store := &fakeStore{dueNow: []Due{dueNow("tidy", Work{})}}
	m := NewManager(store, runner{run: func(context.Context, Claim, Journal) (string, error) { return "", nil }}, Options{Poll: time.Millisecond})
	defer m.Shutdown()
	waitFor(t, "the work", func() (found bool) {
		store.set(func() { found = len(store.added) > 0 })
		return found
	})
}

func TestThePlanningScheduleBeginsAPlan(t *testing.T) {
	t.Parallel()
	store := &fakeStore{dueNow: []Due{dueNow(repoconfig.PlanSchedule, Work{}), dueNow("tidy", Work{})}}

	scheduler(t, store, runner{}).schedule()

	if len(store.added) != 2 || store.added[0].Kind != KindPlan || store.added[1].Kind != "" {
		t.Errorf("added = %+v", store.added)
	}
}
