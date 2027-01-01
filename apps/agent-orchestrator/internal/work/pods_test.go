package work

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestAProcessRunsNoMoreThanItMay(t *testing.T) {
	t.Parallel()
	store, b := &fakeStore{issues: []string{"a", "b", "c"}, atOnce: 3}, &blocked{}
	start(t, store, runner{run: b.run}, Options{MaxRuns: 2})

	waitFor(t, "two runs", func() bool { started, _ := b.seen(); return len(started) == 2 })
	time.Sleep(50 * time.Millisecond)

	if started, _ := b.seen(); len(started) != 2 {
		t.Errorf("started = %v", started)
	}
}

// Only one process does what is done between the runs; every one of them runs work.
func TestAProcessThatDoesNotLeadOnlyRunsWork(t *testing.T) {
	t.Parallel()
	store, b := &fakeStore{issues: []string{"a"}, follows: true}, &blocked{}
	start(t, store, runner{run: b.run}, Options{})

	waitFor(t, "the run", func() bool { started, _ := b.seen(); return slices.Equal(started, []string{"w1"}) })
	time.Sleep(30 * time.Millisecond)
	if fired := store.firings(); fired != 0 {
		t.Errorf("a follower fired the timers %d times", fired)
	}

	store.set(func() { store.follows = false })

	waitFor(t, "the timers", func() bool { return store.firings() > 0 })
}

// A run must not go on past its lease, also if the store cannot be asked in time: another process takes
// the work over.
func TestARunStopsWhenItsLeaseRunsOut(t *testing.T) {
	t.Parallel()
	store := &fakeStore{issues: []string{"a"}, renewDelay: time.Hour}
	lease := 400 * time.Millisecond
	stopped := make(chan time.Duration, 1)
	start(t, store, runner{run: func(ctx context.Context, _ Claim, _ Journal) (string, error) {
		began := time.Now()
		<-ctx.Done()
		if !errors.Is(context.Cause(ctx), ErrLeaseLost) {
			return "", context.Cause(ctx)
		}
		stopped <- time.Since(began)
		return "", ErrLeaseLost
	}}, Options{Lease: lease})

	select {
	case after := <-stopped:
		if after > 2*lease {
			t.Errorf("stopped after %v", after)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the run went on past its lease")
	}
}

func TestARunWaitsForASlotAndGivesItBack(t *testing.T) {
	t.Parallel()
	store := &fakeStore{issues: []string{"a"}, slotsTaken: 1}
	got := make(chan error, 1)
	start(t, store, runner{run: func(ctx context.Context, _ Claim, journal Journal) (string, error) {
		release, err := journal.TakeSlot(ctx)
		got <- err
		if err == nil {
			release()
			release()
		}
		return "", nil
	}}, Options{})

	select {
	case <-got:
		t.Fatal("a slot was given out though none was free")
	case <-time.After(50 * time.Millisecond):
	}
	store.set(func() { store.slotsTaken = 0 })

	if err := <-got; err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the end of the run", func() bool { return len(store.ended()) == 1 })
	if freed := store.freedSlots(); freed != 1 {
		t.Errorf("freed = %d", freed)
	}
}

func TestARunThatIsStoppedWhileItWaitsForASlotEnds(t *testing.T) {
	t.Parallel()
	store := &fakeStore{issues: []string{"a"}, slotsTaken: 1}
	got := make(chan error, 1)
	m := start(t, store, runner{run: func(ctx context.Context, _ Claim, journal Journal) (string, error) {
		_, err := journal.TakeSlot(ctx)
		got <- err
		return "", err
	}}, Options{})
	waitFor(t, "the run", func() bool { return store.asked() > 0 })

	if _, err := m.Cancel(context.Background(), "w1", ""); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-got:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the run still waits")
	}
}

// A store that is away for a while must not leave the slot taken: the run asks for it again.
func TestASlotThatCannotBeGivenBackIsTriedAgain(t *testing.T) {
	t.Parallel()
	store := &fakeStore{issues: []string{"a"}, freeFails: freeTries + 2}
	released := make(chan time.Duration, 1)
	start(t, store, runner{run: func(ctx context.Context, _ Claim, journal Journal) (string, error) {
		release, err := journal.TakeSlot(ctx)
		if err != nil {
			return "", err
		}
		began := time.Now()
		release()
		released <- time.Since(began)
		<-ctx.Done()
		return "", ctx.Err()
	}}, Options{})

	// It does not hold the run up.
	if took := <-released; took > slotPoll {
		t.Errorf("release took %v", took)
	}
	deadline := time.Now().Add(20 * time.Second)
	for store.freedSlots() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the slot was not given back")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
