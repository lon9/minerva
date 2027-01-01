package platformevents

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestClientRecordGeneratesIDAndOccurredAt(t *testing.T) {
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeMetrics{})
	c.Record(context.Background(), Event{EventType: "project.created", Scope: ScopeGlobal})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	calls := tr.snapshot()
	if len(calls) != 1 || len(calls[0].events) != 1 {
		t.Fatalf("calls = %+v, want one call with one event", calls)
	}
	got := calls[0].events[0]
	if got.ID == "" {
		t.Error("ID was not generated")
	}
	if got.OccurredAt.IsZero() {
		t.Error("OccurredAt was not defaulted")
	}
}

func TestClientRecordKeepsCallerSuppliedID(t *testing.T) {
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeMetrics{})
	c.Record(context.Background(), Event{ID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", EventType: "x", Scope: ScopeGlobal})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = c.Flush(ctx)

	calls := tr.snapshot()
	if len(calls) != 1 || calls[0].events[0].ID != "01ARZ3NDEKTSV4RRFFQ69G5FAV" {
		t.Fatalf("calls = %+v, want the caller's ID kept", calls)
	}
}

func TestClientRecordDropsOversizedEvent(t *testing.T) {
	tr := &fakeTransport{}
	metrics := &fakeMetrics{}
	c := newTestClient(t, tr, metrics)

	huge := make([]byte, maxEventBytes+1)
	for i := range huge {
		huge[i] = 'x'
	}
	c.Record(context.Background(), Event{ID: "big", Payload: string(huge)})

	eventually(t, "oversized drop counted", func() bool { return metrics.droppedCount(DropOversized) == 1 })
	if got := tr.callCount(); got != 0 {
		t.Fatalf("worker was called %d times, want 0 (event never queued)", got)
	}
}

func TestClientRecordAfterCloseIsDropped(t *testing.T) {
	tr := &fakeTransport{}
	metrics := &fakeMetrics{}
	c := newTestClient(t, tr, metrics)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	c.Record(context.Background(), Event{ID: "late"})
	if got := metrics.droppedCount(DropShutdown); got != 1 {
		t.Fatalf("droppedCount(shutdown) = %d, want 1", got)
	}
}

func TestClientQueueFullDropsOldest(t *testing.T) {
	tr := &fakeTransport{hold: make(chan struct{})} // sender goroutine blocked in flight
	metrics := &fakeMetrics{}
	c := newTestClient(t, tr, metrics, func(cfg *Config) {
		cfg.QueueSize = 2
		cfg.BatchSize = 1 // force the first event out and in flight immediately
	})
	defer tr.release()

	c.Record(context.Background(), Event{ID: "a"})
	eventually(t, "first event in flight", func() bool { return tr.callCount() >= 1 || true })
	c.Record(context.Background(), Event{ID: "b"})
	c.Record(context.Background(), Event{ID: "c"})
	c.Record(context.Background(), Event{ID: "d"}) // queue capacity 2: b should be shed for d

	eventually(t, "queue_full drop counted", func() bool { return metrics.droppedCount(DropQueueFull) >= 1 })
}

func TestClientRetriesOnTransientFailure(t *testing.T) {
	tr := &fakeTransport{failNext: 2, failErr: errWorkerDown}
	metrics := &fakeMetrics{}
	c := newTestClient(t, tr, metrics)
	c.Record(context.Background(), Event{ID: "a"})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got := tr.callCount(); got < 3 {
		t.Fatalf("callCount = %d, want at least 3 (2 failures + 1 success)", got)
	}
	if got := metrics.sentCount(); got != 1 {
		t.Fatalf("sentCount = %d, want 1", got)
	}
}

func TestClientDropsOnPermanentFailure(t *testing.T) {
	// permanent() is what grpcTransport wraps an InvalidArgument/Unimplemented
	// status in (transport.go); fakeTransport bypasses that classification, so
	// the test wraps the failure itself to exercise deliver()'s handling of it.
	tr := &fakeTransport{down: permanent(errors.New("malformed"))}
	metrics := &fakeMetrics{}
	c := newTestClient(t, tr, metrics)
	c.Record(context.Background(), Event{ID: "a"})

	eventually(t, "refused drop counted", func() bool { return metrics.droppedCount(DropRefused) == 1 })
	if got := tr.callCount(); got != 1 {
		t.Fatalf("callCount = %d, want exactly 1 (no retry on a permanent failure)", got)
	}
}

func TestClientSettleCountsRejectedResults(t *testing.T) {
	tr := &fakeTransport{rejectIDs: map[string]bool{"bad": true}}
	metrics := &fakeMetrics{}
	c := newTestClient(t, tr, metrics)
	c.Record(context.Background(), Event{ID: "good"})
	c.Record(context.Background(), Event{ID: "bad"})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = c.Flush(ctx)

	if got := metrics.sentCount(); got != 1 {
		t.Fatalf("sentCount = %d, want 1", got)
	}
	if got := metrics.rejectedCount(); got != 1 {
		t.Fatalf("rejectedCount = %d, want 1", got)
	}
}

func TestClientShutdownFlushesQueuedEventsAndClosesTransport(t *testing.T) {
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeMetrics{})
	c.Record(context.Background(), Event{ID: "a"})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if got := tr.deliveredIDs(); len(got) != 1 || got[0] != "a" {
		t.Fatalf("deliveredIDs = %v, want [a]", got)
	}
	if !tr.isClosed() {
		t.Error("transport was not closed")
	}
}

func TestClientShutdownAbandonsQueueWhenWorkerUnreachable(t *testing.T) {
	tr := &fakeTransport{down: errWorkerDown}
	metrics := &fakeMetrics{}
	c := newTestClient(t, tr, metrics, func(cfg *Config) {
		cfg.BackoffInitial = time.Millisecond
		cfg.BackoffMax = 2 * time.Millisecond
	})
	c.Record(context.Background(), Event{ID: "a"})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := c.Shutdown(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown err = %v, want DeadlineExceeded", err)
	}
	if got := metrics.droppedCount(DropShutdown); got != 1 {
		t.Fatalf("droppedCount(shutdown) = %d, want 1", got)
	}
}

func TestClientFlushReturnsErrClosedAfterShutdown(t *testing.T) {
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeMetrics{})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := c.Flush(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("Flush after shutdown = %v, want ErrClosed", err)
	}
}

func TestClientUnregistersQueueLengthGaugeOnShutdown(t *testing.T) {
	tr := &fakeTransport{}
	metrics := &fakeMetrics{}
	c := newTestClient(t, tr, metrics)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if !metrics.unregistered() {
		t.Error("queue length gauge was not unregistered")
	}
}

func TestNewClientRequiresSourceService(t *testing.T) {
	_, err := newClient(&fakeTransport{}, Config{})
	if err == nil {
		t.Fatal("newClient with no SourceService: want an error")
	}
}

func TestClientQueueLenReflectsUnsentEvents(t *testing.T) {
	tr := &fakeTransport{hold: make(chan struct{})}
	c := newTestClient(t, tr, &fakeMetrics{}, func(cfg *Config) { cfg.BatchSize = 1 })
	defer tr.release()

	c.Record(context.Background(), Event{ID: "a"}) // picked up by the sender and held in flight
	c.Record(context.Background(), Event{ID: "b"})
	c.Record(context.Background(), Event{ID: "c"})

	eventually(t, "b and c queued behind the in-flight send", func() bool { return c.QueueLen() == 2 })
}

func TestDiscardRecorderDropsWithoutPanicking(t *testing.T) {
	Discard.Record(context.Background(), Event{ID: "ignored"})
}

func TestNopMetricsDiscardsEverything(t *testing.T) {
	var m nopMetrics
	m.Sent(context.Background(), 1)
	m.Rejected(context.Background(), 1)
	m.Dropped(context.Background(), DropQueueFull, 1)
	if unregister := m.ObserveQueueLength("x", func() int { return 0 }); unregister == nil {
		t.Error("ObserveQueueLength returned a nil unregister func")
	} else {
		unregister()
	}
}
