package work

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/workplace"
)

func start(t *testing.T, store Store, r Runner, options Options) *Manager {
	t.Helper()
	options.Poll = 5 * time.Millisecond
	options.Redact = func(s string) string { return strings.ReplaceAll(s, "secret", "[redacted]") }
	m := NewManager(store, r, options)
	t.Cleanup(m.Shutdown)
	return m
}

// one has the store hold one issue and returns how its run ended.
func one(t *testing.T, store *fakeStore, options Options, run func(context.Context, Claim, Journal) (string, error)) Ending {
	t.Helper()
	store.issues = []string{"issue"}
	start(t, store, runner{run: run}, options)
	waitFor(t, "the end of the run", func() bool { return len(store.ended()) > 0 })
	return store.ended()[0]
}

func TestEndings(t *testing.T) {
	t.Parallel()
	refused := errors.New("refused: secret\x00")
	cases := map[string]struct {
		url  string
		err  error
		want Ending
	}{
		"success":    {"https://pr", nil, Ending{State: StateSucceeded, PullRequestURL: "https://pr"}},
		"failure":    {"", refused, Ending{State: StateFailed, Error: "refused: [redacted]", FailureCode: "code"}},
		"outage":     {"", fault.Mark(errors.New("x"), fault.Temporary), Ending{State: StateWaiting, WaitFor: WaitingForService, Error: "x", Delay: outageDelay, FailureCode: "outage"}},
		"credential": {"", status.Error(codes.PermissionDenied, "x"), Ending{State: StateFailed, FailureCode: "credential"}},
		"closed":     {"https://pr", ErrPullRequestClosed, Ending{State: StateCanceled, Error: ErrPullRequestClosed.Error(), PullRequestURL: "https://pr"}},
		"taken back": {"", fmt.Errorf("%w: closed", codehost.ErrIssueNotReady), Ending{State: StateCanceled, Error: codehost.ErrIssueNotReady.Error() + ": closed", NotBegun: true}},
		"canceled":   {"", ErrCanceled, Ending{State: StateCanceled}},
		"reserved":   {"", ErrTokensReserved, Ending{State: StateQueued, Delay: reservedDelay, Error: ErrTokensReserved.Error()}},
		"daily":      {"", ErrDailyLimit, Ending{State: StateQueued, NextDay: true, Error: ErrDailyLimit.Error(), FailureCode: "daily_limit"}},
		"lease":      {"", ErrLeaseLost, Ending{State: StateQueued}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := one(t, &fakeStore{}, Options{FailureCode: func(error) string { return "code" }},
				func(context.Context, Claim, Journal) (string, error) { return c.url, c.err })
			if name == "credential" {
				if got.Stop == "" || got.Error == "" {
					t.Errorf("ending = %+v", got)
				}
				got.Stop, got.Error = "", ""
			}
			if got != c.want {
				t.Errorf("ending = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestAPanicFailsTheWorkAndTheWorkerGoesOn(t *testing.T) {
	t.Parallel()
	store := &fakeStore{issues: []string{"one", "two"}}
	start(t, store, runner{run: func(_ context.Context, claim Claim, _ Journal) (string, error) {
		if claim.Work.Issue == "one" {
			panic("boom")
		}
		return "url", nil
	}}, Options{})

	waitFor(t, "two runs", func() bool { return len(store.ended()) == 2 })

	if got := store.ended(); got[0].State != StateFailed || !strings.Contains(got[0].Error, "boom") || got[1].State != StateSucceeded {
		t.Errorf("endings = %+v", got)
	}
}

// Its time is up, however the interrupted call describes that.
func TestARunThatTakesTooLongFails(t *testing.T) {
	t.Parallel()
	got := one(t, &fakeStore{}, Options{Timeout: 20 * time.Millisecond}, func(ctx context.Context, _ Claim, _ Journal) (string, error) {
		<-ctx.Done()
		return "", status.Error(codes.DeadlineExceeded, "x")
	})
	if got.State != StateFailed || !strings.Contains(got.Error, ErrTookTooLong.Error()) {
		t.Errorf("ending = %+v", got)
	}
}

func TestSubmitStoresNoSecretAndNothingPostgresRefuses(t *testing.T) {
	t.Parallel()
	store := &fakeStore{}
	m := start(t, store, runner{run: func(context.Context, Claim, Journal) (string, error) { return "", nil }}, Options{})
	waitFor(t, "the store", m.ready.Load)

	if _, err := m.Submit(context.Background(), Submission{
		Issue: "a \x00secret\xff", Key: "k secret", By: "by secret", Priority: PriorityHigh, DependsOn: []string{"w\x00secret"},
	}); err != nil {
		t.Fatal(err)
	}

	store.mu.Lock()
	defer store.mu.Unlock()
	want := Submission{Issue: "a [redacted]\uFFFD", Key: "k [redacted]", By: "by [redacted]", Priority: PriorityHigh, DependsOn: []string{"w[redacted]"}}
	if !reflect.DeepEqual(store.added[0], want) {
		t.Errorf("stored %+v", store.added[0])
	}
}

func TestNothingIsAcceptedWithoutTheStore(t *testing.T) {
	t.Parallel()
	store := &fakeStore{away: true}
	m := start(t, store, runner{run: func(context.Context, Claim, Journal) (string, error) { return "", nil }}, Options{})
	ctx := context.Background()

	_, submit := m.Submit(ctx, Submission{Issue: "x"})
	_, get := m.Get(ctx, "x")
	_, list := m.List(ctx)
	_, cancel := m.Cancel(ctx, "x", "")
	_, summary := m.Status(ctx)
	for name, err := range map[string]error{"Submit": submit, "Get": get, "List": list, "Cancel": cancel,
		"Status": summary, "Pause": m.Pause(ctx, ""), "Resume": m.Resume(ctx, "")} {
		if !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if !m.Healthy() {
		t.Error("a restart does not bring the store back")
	}

	store.set(func() { store.away = false })
	waitFor(t, "the store", func() bool { _, err := m.Submit(ctx, Submission{Issue: "x"}); return err == nil })
	waitFor(t, "a run", func() bool { return len(store.ended()) == 1 })
}

func TestShutdownWaitsForTheRunAndLeavesTheWork(t *testing.T) {
	t.Parallel()
	store := &fakeStore{issues: []string{"x"}}
	running := make(chan struct{})
	var cleaned atomic.Bool
	m := start(t, store, runner{run: func(ctx context.Context, _ Claim, _ Journal) (string, error) {
		close(running)
		<-ctx.Done()
		time.Sleep(20 * time.Millisecond)
		cleaned.Store(true)
		return "", errors.New("interrupted")
	}}, Options{})
	<-running

	m.Shutdown()

	if got := store.ended(); !cleaned.Load() || len(got) != 1 || got[0] != (Ending{State: StateQueued}) {
		t.Errorf("cleaned = %v, endings = %+v", cleaned.Load(), got)
	}
}

func TestCancelEndsTheRunAtOnce(t *testing.T) {
	t.Parallel()
	store := &fakeStore{issues: []string{"x"}}
	running := make(chan struct{})
	m := start(t, store, runner{run: func(ctx context.Context, _ Claim, _ Journal) (string, error) {
		close(running)
		<-ctx.Done()
		return "", ctx.Err()
	}}, Options{})
	<-running

	if _, err := m.Cancel(context.Background(), "other", ""); err != nil {
		t.Fatal(err)
	}
	if len(store.ended()) != 0 {
		t.Fatal("canceling other work ended the run")
	}
	if _, err := m.Cancel(context.Background(), "w1", ""); err != nil {
		t.Fatal(err)
	}

	waitFor(t, "the end of the run", func() bool { return len(store.ended()) == 1 })
	if got := store.ended()[0]; got != (Ending{State: StateCanceled}) {
		t.Errorf("ending = %+v", got)
	}
}

// Another process may have canceled the work, or have taken it over.
func TestTheRunStopsWhenItMayNotGoOn(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*fakeStore)
		want   State
	}{
		"canceled":         {func(s *fakeStore) { s.canceled = true }, StateCanceled},
		"lease lost":       {func(s *fakeStore) { s.lost = true }, StateQueued},
		"store stays away": {func(s *fakeStore) { s.away = true }, StateQueued},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := &fakeStore{issues: []string{"x"}}
			var confirmed error
			start(t, store, runner{run: func(ctx context.Context, _ Claim, journal Journal) (string, error) {
				if err := journal.Confirm(ctx); err != nil {
					t.Errorf("confirm: %v", err)
				}
				store.set(func() { c.change(store) })
				<-ctx.Done()
				confirmed = journal.Confirm(ctx)
				store.set(func() { store.away = false })
				return "", ctx.Err()
			}}, Options{Lease: 100 * time.Millisecond})

			waitFor(t, "the end of the run", func() bool { return len(store.ended()) == 1 })
			if got := store.ended()[0]; got.State != c.want || confirmed == nil {
				t.Errorf("ending = %+v, confirm = %v", got, confirmed)
			}
		})
	}
}

func TestConfirmNeedsTheStore(t *testing.T) {
	t.Parallel()
	store := &fakeStore{}
	got := one(t, store, Options{}, func(ctx context.Context, _ Claim, journal Journal) (string, error) {
		store.set(func() { store.away = true })
		err := journal.Confirm(ctx)
		store.set(func() { store.away = false })
		return "", err
	})
	if got.State != StateWaiting {
		t.Errorf("ending = %+v", got)
	}
}

func TestTheLeaseIsKeptWhileTheRunLasts(t *testing.T) {
	t.Parallel()
	store := &fakeStore{}
	got := one(t, store, Options{Lease: 50 * time.Millisecond}, func(ctx context.Context, _ Claim, _ Journal) (string, error) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(150 * time.Millisecond):
			return "url", nil
		}
	})
	if got.State != StateSucceeded || store.renewals < 5 {
		t.Errorf("ending = %+v after %d renewals", got, store.renewals)
	}
}

// What the store missed while it was away is not lost.
func TestUsageIsCountedInTheEnd(t *testing.T) {
	t.Parallel()
	store := &fakeStore{}
	one(t, store, Options{}, func(ctx context.Context, _ Claim, journal Journal) (string, error) {
		journal.Used(1, 10)
		store.set(func() { store.away = true })
		journal.Used(1, 20)
		store.set(func() { store.away = false })
		return "", journal.SaveBase(ctx, gitrepo.Base{Commit: "c"})
	})
	if store.steps != 2 || store.tokens != 30 || store.base.Commit != "c" {
		t.Errorf("steps = %d, tokens = %d, base = %+v", store.steps, store.tokens, store.base)
	}
}

func TestUsageIsStoredWhenTheStoreComesBackAfterTheRun(t *testing.T) {
	t.Parallel()
	store := &fakeStore{}
	store.issues = []string{"issue"}
	start(t, store, runner{run: func(_ context.Context, _ Claim, journal Journal) (string, error) {
		store.set(func() { store.away = true })
		journal.Used(1, 20)
		time.AfterFunc(50*time.Millisecond, func() { store.set(func() { store.away = false }) })
		return "url", nil
	}}, Options{})
	waitFor(t, "the end of the run", func() bool { return len(store.ended()) == 1 })
	if store.steps != 1 || store.tokens != 20 {
		t.Errorf("steps = %d, tokens = %d", store.steps, store.tokens)
	}
}

func TestLeftoversAreRemovedBeforeTheNextRun(t *testing.T) {
	t.Parallel()
	left := Leftover{RunID: "old", Place: workplace.Workplace{TaskID: "t"}}
	store := &fakeStore{leftovers: []Leftover{left}, issues: []string{"x"}}
	var removed atomic.Bool
	start(t, store, runner{
		cleanUp: func(got Leftover) error { removed.Store(got == left); return nil },
		run: func(context.Context, Claim, Journal) (string, error) {
			if !removed.Load() {
				t.Error("the run began first")
			}
			return "", nil
		},
	}, Options{})
	waitFor(t, "the run", func() bool { return len(store.ended()) == 1 })
	if len(store.leftovers) != 0 {
		t.Error("the leftover is still recorded")
	}
}

// They are not left for the next regular look: the work may be taken up again right away.
func TestLeftoversOfACrashAreRemovedAtOnce(t *testing.T) {
	t.Parallel()
	store := &fakeStore{}
	var removed atomic.Bool
	start(t, store, runner{
		cleanUp: func(Leftover) error { removed.Store(true); return nil },
		run: func(context.Context, Claim, Journal) (string, error) {
			if !removed.Load() {
				t.Error("the run began first")
			}
			return "", nil
		},
	}, Options{})
	time.Sleep(20 * time.Millisecond) // the first look is over

	store.set(func() { store.crashed, store.issues = []Leftover{{RunID: "old"}}, []string{"x"} })

	waitFor(t, "the run", func() bool { return len(store.ended()) == 1 })
}

func TestAStuckWorkerIsNotHealthy(t *testing.T) {
	t.Parallel()
	m := &Manager{}
	m.alive(time.Minute)
	if !m.Healthy() {
		t.Error("not healthy")
	}
	m.alive(-time.Second)
	if m.Healthy() {
		t.Error("healthy")
	}
}

func TestAMergeThatARunSeesIsStored(t *testing.T) {
	t.Parallel()
	store := &fakeStore{issues: []string{"x"}}
	start(t, store, runner{merged: true, run: func(context.Context, Claim, Journal) (string, error) { return "url", nil }}, Options{})
	waitFor(t, "the end of the run", func() bool { return len(store.ended()) > 0 })
	if got := store.ended()[0]; !got.Merged || got.State != StateSucceeded {
		t.Errorf("ending = %+v", got)
	}
}

func TestEndedWorkThatOthersWaitForIsFollowed(t *testing.T) {
	t.Parallel()
	store := &fakeStore{unmerged: []Work{{ID: "open"}, {ID: "merged"}, {ID: "never"}, {ID: "away"}}}
	start(t, store, runner{merge: func(w Work) (Merge, error) {
		switch w.ID {
		case "merged":
			return MergeDone, nil
		case "never":
			return MergeNever, nil
		case "away":
			return MergeNever, errors.New("GitHub is away")
		}
		return MergeOpen, nil
	}}, Options{})

	settled := func() (settled map[string]bool) {
		store.set(func() { settled = maps.Clone(store.settled) })
		return settled
	}
	want := map[string]bool{"merged": true, "never": false}
	waitFor(t, "the merges", func() bool { return len(settled()) >= len(want) })
	waitFor(t, "another round", func() bool { return store.rounds() > 3 })
	if got := settled(); !maps.Equal(got, want) {
		t.Errorf("settled = %v, want %v", got, want)
	}
}
