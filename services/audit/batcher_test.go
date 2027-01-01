package audit

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/db/auditchrepo"
)

// insertCall is one BatchInsert call as the store saw it.
type insertCall struct {
	ids   []string
	token string
}

// fakeStore records BatchInsert calls. failures is how many leading calls
// fail; gate, when set, blocks every call until it is closed.
type fakeStore struct {
	mu       sync.Mutex
	calls    []insertCall
	failures int
	failWith error
	gate     chan struct{}
	entered  chan struct{}
}

func newFakeStore() *fakeStore { return &fakeStore{entered: make(chan struct{}, 64)} }

func (s *fakeStore) BatchInsert(ctx context.Context, events []auditchrepo.Event, token string) error {
	ids := make([]string, len(events))
	for i, e := range events {
		ids[i] = e.ID
	}
	s.mu.Lock()
	s.calls = append(s.calls, insertCall{ids: ids, token: token})
	n, gate, failWith := len(s.calls), s.gate, s.failWith
	failing := n <= s.failures
	s.mu.Unlock()
	s.entered <- struct{}{}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if failing {
		if failWith == nil {
			failWith = errors.New("clickhouse unavailable")
		}
		return failWith
	}
	return nil
}

func (s *fakeStore) snapshot() []insertCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]insertCall(nil), s.calls...)
}

func batchEvent(id string) auditchrepo.Event {
	return auditchrepo.Event{ID: id, ProjectID: "proj-1", OccurredAt: validationNow, RetentionClass: "90d"}
}

func batchEvents(ids ...string) []auditchrepo.Event {
	out := make([]auditchrepo.Event, len(ids))
	for i, id := range ids {
		out[i] = batchEvent(id)
	}
	return out
}

func fastBatcherConfig() BatcherConfig {
	return BatcherConfig{
		MaxBatchEvents: 1000,
		MaxWait:        5 * time.Millisecond,
		QueueSize:      16,
		MaxAttempts:    4,
		InitialBackoff: time.Millisecond,
		MaxBackoff:     5 * time.Millisecond,
		AttemptTimeout: 5 * time.Second,
	}
}

func newTestBatcher(t *testing.T, store EventStore, m Metrics, cfg BatcherConfig) *Batcher {
	t.Helper()
	b := NewBatcher(store, m, cfg)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = b.Close(ctx)
	})
	return b
}

func TestSubmitCommitsTheEventsAndReturnsNil(t *testing.T) {
	// Arrange
	store := newFakeStore()
	metrics := &fakeMetrics{}
	b := newTestBatcher(t, store, metrics, fastBatcherConfig())

	// Act
	err := b.Submit(context.Background(), batchEvents("A", "B"))

	// Assert
	if err != nil {
		t.Fatalf("Submit() = %v, want nil", err)
	}
	calls := store.snapshot()
	if len(calls) != 1 || len(calls[0].ids) != 2 {
		t.Fatalf("store calls = %+v, want one call with 2 events", calls)
	}
	if calls[0].token == "" {
		t.Error("dedup token is empty, want a token derived from the event IDs")
	}
	if n := metrics.batchesCommitted(); n != 1 {
		t.Errorf("batches committed metric = %d, want 1", n)
	}
}

func TestSubmitDoesNotReturnBeforeTheCommit(t *testing.T) {
	// Arrange: the group commit contract is "respond only after ClickHouse acked".
	store := newFakeStore()
	store.gate = make(chan struct{})
	b := newTestBatcher(t, store, nil, fastBatcherConfig())
	returned := make(chan error, 1)

	// Act
	go func() { returned <- b.Submit(context.Background(), batchEvents("A")) }()
	<-store.entered

	// Assert
	select {
	case err := <-returned:
		t.Fatalf("Submit() returned %v while the insert was still in flight", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(store.gate)
	if err := <-returned; err != nil {
		t.Fatalf("Submit() = %v after the commit, want nil", err)
	}
}

func TestSubmitsArrivingTogetherShareOneInsert(t *testing.T) {
	// Arrange
	store := newFakeStore()
	cfg := fastBatcherConfig()
	cfg.MaxWait = 300 * time.Millisecond
	b := newTestBatcher(t, store, nil, cfg)

	// Act
	var wg sync.WaitGroup
	for i := range 5 {
		wg.Go(func() {
			if err := b.Submit(context.Background(), batchEvents(fmt.Sprintf("E%d", i))); err != nil {
				t.Errorf("Submit(%d) = %v", i, err)
			}
		})
	}
	wg.Wait()

	// Assert
	calls := store.snapshot()
	if len(calls) != 1 || len(calls[0].ids) != 5 {
		t.Fatalf("store calls = %+v, want a single insert of all 5 events", calls)
	}
}

func TestReachingMaxBatchEventsFlushesWithoutWaiting(t *testing.T) {
	// Arrange
	store := newFakeStore()
	cfg := fastBatcherConfig()
	cfg.MaxBatchEvents = 3
	cfg.MaxWait = time.Hour
	b := newTestBatcher(t, store, nil, cfg)

	// Act
	done := make(chan error, 1)
	go func() { done <- b.Submit(context.Background(), batchEvents("A", "B", "C")) }()

	// Assert
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Submit() = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a full batch was not flushed; it waited for MaxWait")
	}
}

func TestAFailedInsertIsRetriedWithTheSameBatchAndToken(t *testing.T) {
	// Arrange
	store := newFakeStore()
	store.failures = 2
	b := newTestBatcher(t, store, nil, fastBatcherConfig())

	// Act
	err := b.Submit(context.Background(), batchEvents("A", "B"))

	// Assert
	if err != nil {
		t.Fatalf("Submit() = %v, want nil after the retries succeed", err)
	}
	calls := store.snapshot()
	if len(calls) != 3 {
		t.Fatalf("store calls = %d, want 3 (2 failures + 1 success)", len(calls))
	}
	for i, c := range calls[1:] {
		if c.token != calls[0].token || fmt.Sprint(c.ids) != fmt.Sprint(calls[0].ids) {
			t.Errorf("retry %d = %+v, want the same batch and token as the first attempt %+v", i+1, c, calls[0])
		}
	}
}

func TestSubmitReportsAnErrorOnceTheRetriesRunOut(t *testing.T) {
	// Arrange
	store := newFakeStore()
	store.failures = 1000
	metrics := &fakeMetrics{}
	b := newTestBatcher(t, store, metrics, fastBatcherConfig())

	// Act
	err := b.Submit(context.Background(), batchEvents("A", "B"))

	// Assert
	if !errors.Is(err, ErrCommitFailed) {
		t.Fatalf("Submit() = %v, want ErrCommitFailed", err)
	}
	if n := len(store.snapshot()); n != 4 {
		t.Errorf("store calls = %d, want MaxAttempts (4)", n)
	}
	if n := metrics.failedEventCount(); n != 2 {
		t.Errorf("failed events metric = %d, want 2", n)
	}
}

func TestAPermanentStoreErrorIsNotRetried(t *testing.T) {
	// Arrange
	store := newFakeStore()
	store.failures = 1000
	store.failWith = fmt.Errorf("%w: event 0: bad", auditchrepo.ErrInvalidEvent)
	b := newTestBatcher(t, store, nil, fastBatcherConfig())

	// Act
	err := b.Submit(context.Background(), batchEvents("A"))

	// Assert
	if !errors.Is(err, ErrCommitFailed) {
		t.Fatalf("Submit() = %v, want ErrCommitFailed", err)
	}
	if n := len(store.snapshot()); n != 1 {
		t.Errorf("store calls = %d, want 1: retrying cannot fix an invalid event", n)
	}
}

func TestDedupTokenIsDeterministicAndOrderIndependent(t *testing.T) {
	// Arrange
	a := dedupToken(batchEvents("A", "B", "C"))
	reordered := dedupToken(batchEvents("C", "A", "B"))
	withDuplicate := dedupToken(batchEvents("A", "B", "B", "C"))
	different := dedupToken(batchEvents("A", "B", "D"))
	subset := dedupToken(batchEvents("A", "B"))

	// Assert
	if a != reordered || a != withDuplicate {
		t.Errorf("tokens differ for the same event set: %q %q %q", a, reordered, withDuplicate)
	}
	if a == different || a == subset {
		t.Errorf("token %q collides with a different event set", a)
	}
}

func TestDuplicateEventIDsInOneBatchAreInsertedOnce(t *testing.T) {
	// Arrange: two requests carry the same event (a sender resend racing itself).
	store := newFakeStore()
	cfg := fastBatcherConfig()
	cfg.MaxWait = 200 * time.Millisecond
	b := newTestBatcher(t, store, nil, cfg)

	// Act
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if err := b.Submit(context.Background(), batchEvents("A", "B")); err != nil {
				t.Errorf("Submit() = %v", err)
			}
		})
	}
	wg.Wait()

	// Assert
	calls := store.snapshot()
	if len(calls) != 1 || len(calls[0].ids) != 2 {
		t.Fatalf("store calls = %+v, want one insert of 2 unique events", calls)
	}
}

func TestSubmitRejectsWhenTheQueueIsFull(t *testing.T) {
	// Arrange: one request stuck in the store, one filling the queue.
	store := newFakeStore()
	store.gate = make(chan struct{})
	cfg := fastBatcherConfig()
	cfg.QueueSize = 1
	b := newTestBatcher(t, store, nil, cfg)
	go func() { _ = b.Submit(context.Background(), batchEvents("A")) }()
	<-store.entered
	go func() { _ = b.Submit(context.Background(), batchEvents("B")) }()
	waitFor(t, func() bool { return b.queued() == 1 })

	// Act
	err := b.Submit(context.Background(), batchEvents("C"))

	// Assert
	if !errors.Is(err, ErrOverloaded) {
		t.Errorf("Submit() = %v, want ErrOverloaded", err)
	}
	close(store.gate)
}

func TestCloseCommitsQueuedEventsAndRefusesNewOnes(t *testing.T) {
	// Arrange
	store := newFakeStore()
	cfg := fastBatcherConfig()
	cfg.MaxWait = 200 * time.Millisecond
	b := NewBatcher(store, nil, cfg)
	result := make(chan error, 1)
	go func() { result <- b.Submit(context.Background(), batchEvents("A")) }()
	waitFor(t, func() bool { return b.queued() == 1 || len(store.snapshot()) > 0 })

	// Act
	closeErr := b.Close(context.Background())
	submitErr := <-result
	afterErr := b.Submit(context.Background(), batchEvents("B"))

	// Assert
	if closeErr != nil || submitErr != nil {
		t.Fatalf("Close() = %v, in-flight Submit() = %v, want both nil (the queued batch is drained)", closeErr, submitErr)
	}
	if n := len(store.snapshot()); n != 1 {
		t.Errorf("store calls = %d, want 1", n)
	}
	if !errors.Is(afterErr, ErrClosed) {
		t.Errorf("Submit() after Close = %v, want ErrClosed", afterErr)
	}
}

func TestCloseGivesUpWhenItsContextExpires(t *testing.T) {
	// Arrange: the store never answers.
	store := newFakeStore()
	store.gate = make(chan struct{})
	b := NewBatcher(store, nil, fastBatcherConfig())
	submitted := make(chan error, 1)
	go func() { submitted <- b.Submit(context.Background(), batchEvents("A")) }()
	<-store.entered

	// Act
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := b.Close(ctx)

	// Assert
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Close() = %v, want context.DeadlineExceeded", err)
	}
	if got := <-submitted; !errors.Is(got, ErrCommitFailed) {
		t.Errorf("in-flight Submit() = %v, want ErrCommitFailed once the drain is abandoned", got)
	}
}

func TestACancelledCallerStillLetsTheBatchCommit(t *testing.T) {
	// Arrange: the events were accepted into the queue; one caller giving up
	// must not take the other requests in the batch down with it.
	store := newFakeStore()
	store.gate = make(chan struct{})
	b := newTestBatcher(t, store, nil, fastBatcherConfig())
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- b.Submit(ctx, batchEvents("A")) }()
	<-store.entered

	// Act
	cancel()
	err := <-result
	close(store.gate)

	// Assert
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Submit() = %v, want context.Canceled", err)
	}
	waitFor(t, func() bool { return len(store.snapshot()) == 1 })
}

// waitFor polls cond for up to 2s.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met within 2s")
		}
		time.Sleep(time.Millisecond)
	}
}

// panicOnceStore panics on its first insert and delegates afterwards.
type panicOnceStore struct {
	inner *fakeStore
	mu    sync.Mutex
	done  bool
}

func (s *panicOnceStore) BatchInsert(ctx context.Context, events []auditchrepo.Event, token string) error {
	s.mu.Lock()
	first := !s.done
	s.done = true
	s.mu.Unlock()
	if first {
		panic("driver bug")
	}
	return s.inner.BatchInsert(ctx, events, token)
}

// A panic inside the store must not kill the flusher: every later Submit would
// wait forever for an answer that never comes.
func TestAPanickingStoreDoesNotKillTheFlusher(t *testing.T) {
	// Arrange
	store := &panicOnceStore{inner: newFakeStore()}
	b := newTestBatcher(t, store, nil, fastBatcherConfig())

	// Act
	first := b.Submit(context.Background(), batchEvents("A"))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	second := b.Submit(ctx, batchEvents("B"))

	// Assert
	if first != nil {
		t.Errorf("first Submit() = %v, want nil: the panic is treated as a failed attempt and retried", first)
	}
	if second != nil {
		t.Errorf("second Submit() = %v, want nil: the flusher must still be alive", second)
	}
}
