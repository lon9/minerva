package trigger

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type recordingSyncer struct {
	mu    sync.Mutex
	calls [][]Spec
	ch    chan struct{}
}

func newRecordingSyncer() *recordingSyncer { return &recordingSyncer{ch: make(chan struct{}, 16)} }

func (s *recordingSyncer) Sync(specs []Spec) {
	s.mu.Lock()
	s.calls = append(s.calls, specs)
	s.mu.Unlock()
	s.ch <- struct{}{}
}

func (s *recordingSyncer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func waitFor(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a sync")
	}
}

func TestSyncLoop_syncsAtOnceThenOnEachChangeEventWithoutWaitingForTheResync(t *testing.T) {
	// Arrange: a resync interval far longer than the test, so only events can trigger.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	syncer := newRecordingSyncer()
	events := make(chan struct{}, 1)
	list := func(context.Context) ([]Spec, error) { return []Spec{{Key: Key{Function: "f"}}}, nil }
	done := make(chan struct{})

	// Act
	go func() { SyncLoop(ctx, list, syncer, events, time.Hour, nil); close(done) }()
	waitFor(t, syncer.ch) // the initial sync
	events <- struct{}{}
	waitFor(t, syncer.ch)

	// Assert
	require.Equal(t, 2, syncer.count())
	cancel()
	<-done
}

func TestSyncLoop_resyncsOnTheIntervalWhenNoEventArrives(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	syncer := newRecordingSyncer()
	list := func(context.Context) ([]Spec, error) { return nil, nil }

	go SyncLoop(ctx, list, syncer, make(chan struct{}), 10*time.Millisecond, nil)
	waitFor(t, syncer.ch)
	waitFor(t, syncer.ch)

	require.GreaterOrEqual(t, syncer.count(), 2)
}

func TestSyncLoop_keepsTheRunningSetWhenListingFails(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	syncer := newRecordingSyncer()
	events := make(chan struct{}, 1)
	var failed sync.WaitGroup
	failed.Add(1)
	list := func(context.Context) ([]Spec, error) { defer failed.Done(); return nil, errors.New("boom") }

	go SyncLoop(ctx, list, syncer, events, time.Hour, nil)
	failed.Wait()
	cancel()

	require.Equal(t, 0, syncer.count(), "a failed list must not call Sync with an empty set")
}
