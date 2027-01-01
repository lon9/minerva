package work

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// blocked is a runner whose runs go on until they are stopped.
type blocked struct {
	mu      sync.Mutex
	started []string
	stopped []string
}

func (b *blocked) run(ctx context.Context, claim Claim, _ Journal) (string, error) {
	b.mu.Lock()
	b.started = append(b.started, claim.Work.ID)
	b.mu.Unlock()
	<-ctx.Done()
	// It still cleans up.
	time.Sleep(20 * time.Millisecond)
	b.mu.Lock()
	b.stopped = append(b.stopped, claim.Work.ID)
	b.mu.Unlock()
	return "", errors.New("interrupted")
}

func (b *blocked) seen() (started, stopped []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Sorted(slices.Values(b.started)), slices.Sorted(slices.Values(b.stopped))
}

// twoRuns starts a manager whose store gives out two pieces of work.
func twoRuns(t *testing.T) (*Manager, *fakeStore, *blocked) {
	t.Helper()
	store, b := &fakeStore{issues: []string{"a", "b"}, atOnce: 2}, &blocked{}
	m := start(t, store, runner{run: b.run}, Options{})
	waitFor(t, "two runs", func() bool { started, _ := b.seen(); return len(started) == 2 })
	return m, store, b
}

func TestCancelingEndsOnlyTheRunOfThatWork(t *testing.T) {
	t.Parallel()
	m, store, b := twoRuns(t)

	if _, err := m.Cancel(context.Background(), "w2", ""); err != nil {
		t.Fatal(err)
	}

	waitFor(t, "the end of one run", func() bool { return len(store.ended()) == 1 })
	time.Sleep(30 * time.Millisecond)
	if _, stopped := b.seen(); !slices.Equal(stopped, []string{"w2"}) {
		t.Errorf("stopped = %v", stopped)
	}
}

func TestShutdownWaitsForAllRuns(t *testing.T) {
	t.Parallel()
	m, store, b := twoRuns(t)

	m.Shutdown()

	if _, stopped := b.seen(); len(stopped) != 2 || len(store.ended()) != 2 {
		t.Errorf("stopped = %v, endings = %+v", stopped, store.ended())
	}
}

func TestTheWorkBetweenRunsGoesOnWhileARunLasts(t *testing.T) {
	t.Parallel()
	store, b := &fakeStore{issues: []string{"a"}}, &blocked{}
	start(t, store, runner{run: b.run}, Options{})
	waitFor(t, "the run", func() bool { started, _ := b.seen(); return len(started) == 1 })
	fired := func() (n int) {
		store.set(func() { n = store.fired })
		return n
	}
	before := fired()

	waitFor(t, "the timers", func() bool { return fired() > before+2 })
}

// One run that is stuck is enough for a restart, also while the worker goes on.
func TestARunThatIsStuckIsNotHealthy(t *testing.T) {
	t.Parallel()
	moving, stuck := &running{work: "w1"}, &running{work: "w2"}
	moving.alive(time.Minute)
	stuck.alive(-time.Second)
	m := &Manager{runs: map[string]*running{"r1": moving}}
	m.alive(time.Minute)
	if !m.Healthy() {
		t.Fatal("not healthy")
	}

	m.runs["r2"] = stuck

	if m.Healthy() {
		t.Error("healthy")
	}
}

// held is a runner whose first run goes on cleaning up after it was stopped, until it is released.
type held struct {
	release chan struct{}
	mu      sync.Mutex
	runIDs  []string
}

func (h *held) run(_ context.Context, claim Claim, _ Journal) (string, error) {
	h.mu.Lock()
	h.runIDs = append(h.runIDs, claim.RunID)
	h.mu.Unlock()
	<-h.release
	return "", errors.New("interrupted")
}

func (h *held) started() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.runIDs)
}

// The store may give the work out again while this process is still busy with the run that lost its lease.
func TestNothingIsTakenWhileARunThatLostItsLeaseCleansUp(t *testing.T) {
	t.Parallel()
	store, h := &fakeStore{issues: []string{"a"}}, &held{release: make(chan struct{})}
	start(t, store, runner{run: h.run, cleanUp: func(Leftover) error { return nil }}, Options{Lease: 30 * time.Millisecond})
	waitFor(t, "the run", func() bool { return len(h.started()) == 1 })
	store.set(func() { store.lost = true })
	time.Sleep(60 * time.Millisecond)

	store.set(func() { store.running, store.issues = 0, []string{"a"} })
	time.Sleep(60 * time.Millisecond)

	if got := len(h.started()); got != 1 {
		t.Errorf("%d runs were started", got)
	}
	close(h.release)
	waitFor(t, "the next run", func() bool { return len(h.started()) == 2 })
}

// What a run in progress made is its own to remove, also if the store takes it for lost.
func TestTheWorkplacesOfARunInProgressAreNotRemoved(t *testing.T) {
	t.Parallel()
	store, h := &fakeStore{issues: []string{"a"}}, &held{release: make(chan struct{})}
	var removed atomic.Bool
	start(t, store, runner{run: h.run, cleanUp: func(Leftover) error { removed.Store(true); return nil }}, Options{})
	waitFor(t, "the run", func() bool { return len(h.started()) == 1 })

	runID := h.started()[0]
	store.set(func() { store.crashed = []Leftover{{RunID: runID}} })
	time.Sleep(40 * time.Millisecond)

	if removed.Load() {
		t.Error("removed while the run lasts")
	}
	close(h.release)
}
