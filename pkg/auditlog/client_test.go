package auditlog

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"go.opentelemetry.io/otel/trace"
)

func background() context.Context { return context.Background() }

func isULID(s string) bool {
	_, err := ulid.ParseStrict(s)
	return err == nil
}

func flush(t *testing.T, c *Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(background(), 2*time.Second)
	defer cancel()
	if err := c.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}
}

func TestRecordDeliversTheEventToTheWriter(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeMetrics{})

	// Act
	c.Record(background(), Event{ProjectID: "p1", Action: "iam.rolebindings.create", Outcome: OutcomeSuccess})
	flush(t, c)

	// Assert
	calls := tr.snapshot()
	if len(calls) != 1 || len(calls[0].events) != 1 {
		t.Fatalf("calls = %+v, want one call with one event", calls)
	}
	if got := calls[0].events[0]; got.ProjectID != "p1" || got.Action != "iam.rolebindings.create" {
		t.Fatalf("delivered %+v, lost the caller's fields", got)
	}
}

func TestRecordFillsIDOccurredAtAndTraceIDWhenTheCallerLeavesThemOut(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeMetrics{})
	traceID := trace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	ctx := trace.ContextWithSpanContext(background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    traceID,
		SpanID:     trace.SpanID{1, 2, 3, 4, 5, 6, 7, 8},
		TraceFlags: trace.FlagsSampled,
	}))
	before := time.Now()

	// Act
	c.Record(ctx, Event{Outcome: OutcomeSuccess})
	c.Record(ctx, Event{Outcome: OutcomeSuccess})
	flush(t, c)

	// Assert
	got := tr.snapshot()[0].events
	if len(got) != 2 {
		t.Fatalf("delivered %d events, want 2", len(got))
	}
	if !isULID(got[0].ID) || !isULID(got[1].ID) || got[0].ID == got[1].ID {
		t.Errorf("IDs %q and %q, want two distinct ULIDs", got[0].ID, got[1].ID)
	}
	if got[0].OccurredAt.Before(before) || got[0].OccurredAt.After(time.Now()) {
		t.Errorf("OccurredAt = %v, want the time of the Record call", got[0].OccurredAt)
	}
	if got[0].TraceID != traceID.String() {
		t.Errorf("TraceID = %q, want %q from the context", got[0].TraceID, traceID)
	}
}

func TestRecordKeepsWhatTheCallerSet(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeMetrics{})
	occurred := time.Date(2026, 9, 21, 10, 0, 0, 0, time.UTC)
	ctx := trace.ContextWithSpanContext(background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: trace.TraceID{9}, SpanID: trace.SpanID{9}, TraceFlags: trace.FlagsSampled,
	}))

	// Act
	c.Record(ctx, Event{ID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", OccurredAt: occurred, TraceID: "caller-trace", Outcome: OutcomeError})
	flush(t, c)

	// Assert
	got := tr.snapshot()[0].events[0]
	if got.ID != "01ARZ3NDEKTSV4RRFFQ69G5FAV" || !got.OccurredAt.Equal(occurred) || got.TraceID != "caller-trace" {
		t.Fatalf("delivered %+v, the caller's ID, OccurredAt and TraceID must win", got)
	}
}

func TestRecordStillRecordsWhenTheCallersContextIsAlreadyCancelled(t *testing.T) {
	// Arrange: a denied or failed operation is audited even if its request was cancelled.
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeMetrics{})
	ctx, cancel := context.WithCancel(background())
	cancel()

	// Act
	c.Record(ctx, Event{ID: "e1", Outcome: OutcomeDenied})
	flush(t, c)

	// Assert
	if got := tr.deliveredIDs(); len(got) != 1 || got[0] != "e1" {
		t.Fatalf("delivered %v, want [e1]", got)
	}
}

func TestRecordSendsAFullBatchWithoutWaitingForTheFlushInterval(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeMetrics{}, func(cfg *Config) {
		cfg.BatchSize = 3
		cfg.FlushInterval = time.Hour
	})

	// Act
	for i := range 3 {
		c.Record(background(), evt(fmt.Sprintf("e%d", i), OutcomeSuccess))
	}

	// Assert
	eventually(t, "the full batch to be sent", func() bool { return tr.callCount() == 1 })
	if n := len(tr.snapshot()[0].events); n != 3 {
		t.Fatalf("batch size = %d, want 3", n)
	}
}

func TestRecordHoldsAPartialBatchUntilTheIntervalOrAFlush(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeMetrics{}, func(cfg *Config) {
		cfg.BatchSize = 3
		cfg.FlushInterval = time.Hour
	})
	for i := range 3 {
		c.Record(background(), evt(fmt.Sprintf("a%d", i), OutcomeSuccess))
	}
	eventually(t, "the first batch", func() bool { return tr.callCount() == 1 })

	// Act
	c.Record(background(), evt("b0", OutcomeSuccess))
	c.Record(background(), evt("b1", OutcomeSuccess))
	time.Sleep(30 * time.Millisecond)

	// Assert: nothing goes out early, then Flush sends the remainder.
	if tr.callCount() != 1 {
		t.Fatalf("calls = %d, a partial batch must wait for the interval or a flush", tr.callCount())
	}
	flush(t, c)
	if calls := tr.snapshot(); len(calls) != 2 || len(calls[1].events) != 2 {
		t.Fatalf("calls = %+v, want a second call with the two remaining events", calls)
	}
}

func TestRecordSendsAPartialBatchOnceTheFlushIntervalElapses(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeMetrics{}, func(cfg *Config) {
		cfg.BatchSize = 100
		cfg.FlushInterval = 20 * time.Millisecond
	})

	// Act
	c.Record(background(), evt("e1", OutcomeSuccess))

	// Assert
	eventually(t, "the interval flush", func() bool { return tr.callCount() == 1 })
}

func TestFlushReturnsOnceTheWriterHasAnsweredForEveryQueuedEvent(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	m := &fakeMetrics{}
	c := newTestClient(t, tr, m, func(cfg *Config) {
		cfg.BatchSize = 4
		cfg.FlushInterval = time.Hour
	})
	for i := range 10 {
		c.Record(background(), evt(fmt.Sprintf("e%02d", i), OutcomeSuccess))
	}

	// Act
	flush(t, c)

	// Assert
	if got := len(tr.deliveredIDs()); got != 10 {
		t.Fatalf("delivered %d events, want 10", got)
	}
	if m.sentCount() != 10 || c.QueueLen() != 0 {
		t.Fatalf("sent = %d, queue = %d; want 10 and 0", m.sentCount(), c.QueueLen())
	}
}

func TestFlushGivesUpAtTheDeadlineWhileTheWriterIsDownAndKeepsTheEvents(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	tr.setDown(errWriterDown)
	c := newTestClient(t, tr, &fakeMetrics{})
	c.Record(background(), evt("e1", OutcomeDenied))
	ctx, cancel := context.WithTimeout(background(), 40*time.Millisecond)
	defer cancel()

	// Act
	err := c.Flush(ctx)

	// Assert
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Flush err = %v, want DeadlineExceeded", err)
	}
	tr.setDown(nil)
	flush(t, c)
	if got := tr.deliveredIDs(); len(got) != 1 || got[0] != "e1" {
		t.Fatalf("delivered %v, want [e1] once the writer came back", got)
	}
}

func TestShutdownSendsTheRemainingEventsThenClosesTheTransport(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeMetrics{}, func(cfg *Config) { cfg.FlushInterval = time.Hour })
	c.Record(background(), evt("e1", OutcomeSuccess))
	c.Record(background(), evt("e2", OutcomeDenied))
	ctx, cancel := context.WithTimeout(background(), 2*time.Second)
	defer cancel()

	// Act
	err := c.Shutdown(ctx)

	// Assert
	if err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if got := tr.deliveredIDs(); len(got) != 2 {
		t.Fatalf("delivered %v, want both events", got)
	}
	if !tr.isClosed() {
		t.Fatal("Shutdown must close the transport")
	}
}

func TestShutdownIsSafeToCallTwice(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeMetrics{})
	ctx, cancel := context.WithTimeout(background(), 2*time.Second)
	defer cancel()
	if err := c.Shutdown(ctx); err != nil {
		t.Fatalf("first Shutdown: %v", err)
	}

	// Act
	err := c.Shutdown(ctx)

	// Assert
	if err != nil {
		t.Fatalf("second Shutdown: %v", err)
	}
}

func TestRecordAfterShutdownDropsTheEventAndCountsIt(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	m := &fakeMetrics{}
	c := newTestClient(t, tr, m)
	ctx, cancel := context.WithTimeout(background(), 2*time.Second)
	defer cancel()
	if err := c.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	// Act
	c.Record(background(), evt("late", OutcomeDenied))

	// Assert
	if m.droppedCount(OutcomeDenied, DropShutdown) != 1 {
		t.Fatalf("dropped = %v, want the late denied event counted as shutdown", m.dropped)
	}
	if len(tr.deliveredIDs()) != 0 {
		t.Fatal("nothing may be sent after Shutdown")
	}
}

func TestShutdownWithTheWriterDownReturnsAtTheDeadlineAndCountsWhatItLost(t *testing.T) {
	// Arrange: one batch is in flight (retrying) and one event is still queued.
	tr := &fakeTransport{}
	tr.setDown(errWriterDown)
	m := &fakeMetrics{}
	c := newTestClient(t, tr, m, func(cfg *Config) { cfg.BatchSize = 2 })
	c.Record(background(), evt("s1", OutcomeSuccess))
	c.Record(background(), evt("d1", OutcomeDenied))
	eventually(t, "the batch to be tried", func() bool { return tr.callCount() >= 1 })
	c.Record(background(), evt("s2", OutcomeSuccess))
	ctx, cancel := context.WithTimeout(background(), 50*time.Millisecond)
	defer cancel()

	// Act
	err := c.Shutdown(ctx)

	// Assert
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown err = %v, want DeadlineExceeded", err)
	}
	if got := m.droppedCount(OutcomeSuccess, DropShutdown); got != 2 {
		t.Errorf("dropped success = %d, want 2 (in flight + queued)", got)
	}
	if got := m.droppedCount(OutcomeDenied, DropShutdown); got != 1 {
		t.Errorf("dropped denied = %d, want 1 (in flight)", got)
	}
	if !tr.isClosed() {
		t.Error("the transport must be closed even when Shutdown times out")
	}
}

func TestClientKeepsTheBatchAndResendsItAfterTheWriterRecovers(t *testing.T) {
	// Arrange
	tr := &fakeTransport{failNext: 3, failErr: errWriterDown}
	m := &fakeMetrics{}
	c := newTestClient(t, tr, m)
	c.Record(background(), evt("e1", OutcomeSuccess))
	c.Record(background(), evt("e2", OutcomeDenied))

	// Act
	flush(t, c)

	// Assert: the same two events were offered every time, and delivered once.
	calls := tr.snapshot()
	if len(calls) != 4 {
		t.Fatalf("calls = %d, want 3 failures + 1 success", len(calls))
	}
	for i, call := range calls {
		assertIDs(t, call.events, "e1", "e2")
		if want := i == 3; call.ok != want {
			t.Errorf("call %d ok = %v, want %v", i, call.ok, want)
		}
	}
	if m.sentCount() != 2 {
		t.Errorf("sent = %d, want 2", m.sentCount())
	}
}

func TestClientBacksOffExponentiallyBetweenRetries(t *testing.T) {
	// Arrange
	tr := &fakeTransport{failNext: 4, failErr: errWriterDown}
	c := newTestClient(t, tr, &fakeMetrics{}, func(cfg *Config) {
		cfg.BackoffInitial = 10 * time.Millisecond
		cfg.BackoffMax = 40 * time.Millisecond
	})

	// Act
	c.Record(background(), evt("e1", OutcomeSuccess))
	flush(t, c)

	// Assert: the wait before retry k is at least half of min(initial*2^k, max),
	// which is the low end of the jitter.
	calls := tr.snapshot()
	if len(calls) != 5 {
		t.Fatalf("calls = %d, want 5", len(calls))
	}
	floors := []time.Duration{5 * time.Millisecond, 10 * time.Millisecond, 20 * time.Millisecond, 20 * time.Millisecond}
	for k, floor := range floors {
		if gap := calls[k+1].at.Sub(calls[k].at); gap < floor {
			t.Errorf("gap before retry %d = %v, want at least %v", k+1, gap, floor)
		}
	}
}

func TestClientDropsABatchTheWriterRefusesForGoodAndKeepsWorking(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	tr.setDown(permanent(errors.New("invalid argument")))
	m := &fakeMetrics{}
	c := newTestClient(t, tr, m)
	c.Record(background(), evt("s1", OutcomeSuccess))
	c.Record(background(), evt("d1", OutcomeDenied))
	eventually(t, "the batch to be dropped", func() bool {
		return m.droppedCount(OutcomeSuccess, DropRefused) == 1 && m.droppedCount(OutcomeDenied, DropRefused) == 1
	})
	time.Sleep(30 * time.Millisecond)

	// Act
	tr.setDown(nil)
	c.Record(background(), evt("next", OutcomeSuccess))
	flush(t, c)

	// Assert
	if tr.callCount() != 2 {
		t.Fatalf("calls = %d, want the refused batch tried once plus the next one", tr.callCount())
	}
	if got := tr.deliveredIDs(); len(got) != 1 || got[0] != "next" {
		t.Fatalf("delivered %v, want [next]", got)
	}
}

func TestClientDoesNotResendEventsTheWriterRejected(t *testing.T) {
	// Arrange
	tr := &fakeTransport{rejectIDs: map[string]bool{"bad": true}}
	m := &fakeMetrics{}
	c := newTestClient(t, tr, m)
	c.Record(background(), evt("ok1", OutcomeSuccess))
	c.Record(background(), evt("bad", OutcomeDenied))
	c.Record(background(), evt("ok2", OutcomeError))

	// Act
	flush(t, c)
	time.Sleep(30 * time.Millisecond)

	// Assert
	if tr.callCount() != 1 {
		t.Fatalf("calls = %d, a rejected event must not trigger a resend", tr.callCount())
	}
	if m.sentCount() != 2 || m.rejectedCount(OutcomeDenied) != 1 {
		t.Fatalf("sent = %d, rejected(denied) = %d; want 2 and 1", m.sentCount(), m.rejectedCount(OutcomeDenied))
	}
}

func TestClientRetriesWhenTheWriterAnswersForFewerEventsThanItWasSent(t *testing.T) {
	// Arrange
	tr := &fakeTransport{short: true}
	c := newTestClient(t, tr, &fakeMetrics{})
	c.Record(background(), evt("e1", OutcomeSuccess))
	c.Record(background(), evt("e2", OutcomeSuccess))
	eventually(t, "a retry", func() bool { return tr.callCount() >= 2 })

	// Act
	tr.mu.Lock()
	tr.short = false
	tr.mu.Unlock()
	flush(t, c)

	// Assert
	if got := tr.deliveredIDs(); len(got) != 2 {
		t.Fatalf("delivered %v, want both events after the writer answered in full", got)
	}
}

func TestQueueShedsSuccessBeforeDeniedAndErrorWhileTheWriterIsDown(t *testing.T) {
	// Arrange: s1 is in flight, then the queue (capacity 3) fills with successes.
	tr := &fakeTransport{}
	tr.setDown(errWriterDown)
	m := &fakeMetrics{}
	c := newTestClient(t, tr, m, func(cfg *Config) {
		cfg.QueueSize = 3
		cfg.BatchSize = 1
	})
	c.Record(background(), evt("s1", OutcomeSuccess))
	eventually(t, "s1 to be in flight", func() bool { return tr.callCount() >= 1 })
	for _, id := range []string{"s2", "s3", "s4"} {
		c.Record(background(), evt(id, OutcomeSuccess))
	}

	// Act
	c.Record(background(), evt("d1", OutcomeDenied))
	c.Record(background(), evt("d2", OutcomeError))
	c.Record(background(), evt("d3", OutcomeDenied))
	c.Record(background(), evt("d4", OutcomeDenied))

	// Assert: three successes made room for three denied/error events, and the
	// fourth denied event found only denied/error events queued, so it was dropped.
	if got := m.droppedCount(OutcomeSuccess, DropQueueFull); got != 3 {
		t.Errorf("dropped success = %d, want 3", got)
	}
	if got := m.droppedCount(OutcomeDenied, DropQueueFull); got != 1 {
		t.Errorf("dropped denied = %d, want 1", got)
	}
	tr.setDown(nil)
	flush(t, c)
	assertIDs(t, flattenOK(tr.snapshot()), "s1", "d1", "d2", "d3")
}

func flattenOK(calls []fakeCall) []Event {
	var out []Event
	for _, c := range calls {
		if c.ok {
			out = append(out, c.events...)
		}
	}
	return out
}

func TestRecordNeverBlocksWhileTheWriterHangs(t *testing.T) {
	// Arrange
	tr := &fakeTransport{hold: make(chan struct{})}
	defer tr.release()
	c := newTestClient(t, tr, &fakeMetrics{}, func(cfg *Config) {
		cfg.QueueSize = 5
		cfg.BatchSize = 1
	})

	// Act
	start := time.Now()
	for i := range 2000 {
		c.Record(background(), evt(fmt.Sprintf("e%d", i), OutcomeSuccess))
	}

	// Assert
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("2000 Record calls took %v; Record must not wait for the writer", elapsed)
	}
	if c.QueueLen() > 5 {
		t.Fatalf("queue length = %d, exceeds the bound of 5", c.QueueLen())
	}
}

func TestRecordIsSafeForConcurrentUse(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	m := &fakeMetrics{}
	c := newTestClient(t, tr, m, func(cfg *Config) { cfg.QueueSize = 10000 })

	// Act
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 200 {
				c.Record(background(), Event{Outcome: OutcomeSuccess})
			}
		})
	}
	wg.Wait()
	flush(t, c)

	// Assert
	seen := map[string]bool{}
	for _, id := range tr.deliveredIDs() {
		seen[id] = true
	}
	if len(seen) != 1600 || m.sentCount() != 1600 {
		t.Fatalf("delivered %d distinct events, sent = %d; want 1600 each", len(seen), m.sentCount())
	}
}

func TestClientReportsItsQueueLengthToTheMetrics(t *testing.T) {
	// Arrange
	m := &fakeMetrics{}
	c := newTestClient(t, &fakeTransport{}, m, func(cfg *Config) {
		cfg.BatchSize = 100
		cfg.FlushInterval = time.Hour
	})

	// Act
	c.Record(background(), evt("e1", OutcomeSuccess))
	c.Record(background(), evt("e2", OutcomeSuccess))

	// Assert
	if m.queueLen == nil {
		t.Fatal("the client must register its queue length with the metrics")
	}
	if got := m.queueLen(); got != 2 {
		t.Fatalf("queue length reported = %d, want 2", got)
	}
}

func TestNewClientRequiresASourceService(t *testing.T) {
	// Act
	_, err := newClient(&fakeTransport{}, Config{})

	// Assert
	if err == nil {
		t.Fatal("newClient without SourceService must fail")
	}
}

func TestConfigDefaultsKeepTheBatchWithinTheWritersRequestLimit(t *testing.T) {
	// Act
	cfg := Config{SourceService: "iam-admin"}.withDefaults()

	// Assert
	if cfg.QueueSize <= 0 || cfg.BatchSize <= 0 || cfg.FlushInterval <= 0 || cfg.RequestTimeout <= 0 {
		t.Fatalf("defaults left a zero value: %+v", cfg)
	}
	if cfg.BackoffInitial <= 0 || cfg.BackoffMax < cfg.BackoffInitial {
		t.Fatalf("backoff defaults invalid: %+v", cfg)
	}
	if cfg.BatchSize > maxBatchSize {
		t.Fatalf("BatchSize = %d exceeds the writer's %d events per request", cfg.BatchSize, maxBatchSize)
	}
	if cfg.Metrics == nil || cfg.Logger == nil {
		t.Fatal("Metrics and Logger must default to usable values")
	}
}

func TestConfigClampsABatchSizeAboveTheWritersLimit(t *testing.T) {
	// Act
	cfg := Config{SourceService: "iam-admin", BatchSize: 50000}.withDefaults()

	// Assert
	if cfg.BatchSize != maxBatchSize {
		t.Fatalf("BatchSize = %d, want it clamped to %d", cfg.BatchSize, maxBatchSize)
	}
}

func TestFlushCompletesEvenWhileRecordKeepsTheQueueNonEmpty(t *testing.T) {
	// Arrange: producers outpace the writer, so the queue is never observed empty.
	tr := &fakeTransport{latency: 3 * time.Millisecond} // drains about 3k events/s
	c := newTestClient(t, tr, &fakeMetrics{}, func(cfg *Config) {
		cfg.QueueSize = 3000
		cfg.BatchSize = 10
	})
	for i := range 5 {
		c.Record(background(), evt(fmt.Sprintf("early%d", i), OutcomeSuccess))
	}
	stop := make(chan struct{})
	var producers sync.WaitGroup
	producers.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				c.Record(background(), Event{Outcome: OutcomeSuccess})
				time.Sleep(50 * time.Microsecond)
			}
		}
	})
	defer func() { close(stop); producers.Wait() }()
	ctx, cancel := context.WithTimeout(background(), time.Second)
	defer cancel()

	// Act
	err := c.Flush(ctx)

	// Assert: what was recorded before Flush is delivered; later events need not be.
	if err != nil {
		t.Fatalf("Flush = %v, want nil once the events recorded before it were delivered", err)
	}
	delivered := map[string]bool{}
	for _, id := range tr.deliveredIDs() {
		delivered[id] = true
	}
	for i := range 5 {
		if !delivered[fmt.Sprintf("early%d", i)] {
			t.Errorf("early%d was not delivered when Flush returned", i)
		}
	}
}

func TestFlushAfterShutdownReturnsErrClosedAndLeavesNoWaiter(t *testing.T) {
	// Arrange
	c := newTestClient(t, &fakeTransport{}, &fakeMetrics{})
	ctx, cancel := context.WithTimeout(background(), 2*time.Second)
	defer cancel()
	if err := c.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	// Act
	var errs []error
	for range 50 {
		errs = append(errs, c.Flush(ctx))
	}

	// Assert
	for _, err := range errs {
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("Flush after Shutdown = %v, want ErrClosed", err)
		}
	}
	if n := c.engine.PendingWaiters(); n != 0 {
		t.Fatalf("%d waiters left behind by Flush calls after Shutdown", n)
	}
}

func TestFlushThatGivesUpRemovesItsWaiter(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	tr.setDown(errWriterDown)
	c := newTestClient(t, tr, &fakeMetrics{})
	c.Record(background(), evt("e1", OutcomeSuccess))
	ctx, cancel := context.WithTimeout(background(), 20*time.Millisecond)
	defer cancel()

	// Act
	err := c.Flush(ctx)

	// Assert
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Flush = %v, want DeadlineExceeded", err)
	}
	if n := c.engine.PendingWaiters(); n != 0 {
		t.Fatalf("%d waiters left behind by a Flush that gave up", n)
	}
}

func TestShutdownOfAnIdleClientSucceedsEvenWithAnExpiredContext(t *testing.T) {
	// Arrange: nothing is queued, so there is nothing a deadline could cut short.
	for i := range 50 {
		tr := &fakeTransport{}
		c := newTestClient(t, tr, &fakeMetrics{})
		ctx, cancel := context.WithCancel(background())
		cancel()

		// Act
		err := c.Shutdown(ctx)

		// Assert
		if err != nil {
			t.Fatalf("run %d: Shutdown of an idle client with a cancelled ctx = %v, want nil", i, err)
		}
	}
}

func TestASecondShutdownWithAShortDeadlineDoesNotCutTheFirstOnesDrainShort(t *testing.T) {
	// Arrange: the first Shutdown has time to wait for the writer to come back.
	tr := &fakeTransport{}
	tr.setDown(errWriterDown)
	c := newTestClient(t, tr, &fakeMetrics{})
	c.Record(background(), evt("e1", OutcomeDenied))
	eventually(t, "the batch to be tried", func() bool { return tr.callCount() >= 1 })

	longCtx, cancelLong := context.WithTimeout(background(), 3*time.Second)
	defer cancelLong()
	first := make(chan error, 1)
	go func() { first <- c.Shutdown(longCtx) }()
	eventually(t, "the first Shutdown to start", c.engine.Closed)

	shortCtx, cancelShort := context.WithTimeout(background(), 30*time.Millisecond)
	defer cancelShort()

	// Act
	secondErr := c.Shutdown(shortCtx)
	tr.setDown(nil)

	// Assert
	if !errors.Is(secondErr, context.DeadlineExceeded) {
		t.Fatalf("second Shutdown = %v, want DeadlineExceeded", secondErr)
	}
	select {
	case err := <-first:
		if err != nil {
			t.Fatalf("first Shutdown = %v, want nil: the second call must not abort its drain", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("first Shutdown did not return")
	}
	if got := tr.deliveredIDs(); len(got) != 1 || got[0] != "e1" {
		t.Fatalf("delivered %v, want [e1]", got)
	}
}

func TestShutdownUnregistersTheQueueGauge(t *testing.T) {
	// Arrange
	m := &fakeMetrics{}
	c := newTestClient(t, &fakeTransport{}, m)
	if m.source != "iam-admin" {
		t.Fatalf("gauge registered for source %q, want iam-admin", m.source)
	}
	ctx, cancel := context.WithTimeout(background(), 2*time.Second)
	defer cancel()

	// Act
	err := c.Shutdown(ctx)

	// Assert
	if err != nil || !m.unregistered() {
		t.Fatalf("Shutdown = %v, unregistered = %v; want nil and true", err, m.unregistered())
	}
}

func TestRecordReplacesInvalidUTF8SoOneBadByteCannotPoisonTheBatch(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeMetrics{})

	// Act
	c.Record(background(), Event{ID: "e1", Outcome: OutcomeDenied, ActorID: "bad\xffutf8", Metadata: "{\"n\":\"\xc3\"}"})
	flush(t, c)

	// Assert
	got := tr.snapshot()[0].events[0]
	if got.ActorID != "bad\uFFFDutf8" || got.Metadata != "{\"n\":\"\uFFFD\"}" {
		t.Fatalf("ActorID = %q, Metadata = %q; invalid bytes must be replaced with U+FFFD", got.ActorID, got.Metadata)
	}
}

func TestRecordDropsAnEventTooLargeToSendAndKeepsTheRest(t *testing.T) {
	// Arrange: the writer rejects metadata over 16 KiB anyway; an enormous event would only
	// break the request for the events batched with it.
	tr := &fakeTransport{}
	m := &fakeMetrics{}
	c := newTestClient(t, tr, m)

	// Act
	c.Record(background(), Event{ID: "huge", Outcome: OutcomeDenied, Metadata: strings.Repeat("x", maxEventBytes+1)})
	c.Record(background(), evt("ok", OutcomeSuccess))
	flush(t, c)

	// Assert
	if m.droppedCount(OutcomeDenied, DropOversized) != 1 {
		t.Fatalf("dropped = %v, want the huge denied event counted as oversized", m.dropped)
	}
	if got := tr.deliveredIDs(); len(got) != 1 || got[0] != "ok" {
		t.Fatalf("delivered %v, want [ok]", got)
	}
}

func TestClientCapsABatchByItsEncodedSizeNotOnlyByItsEventCount(t *testing.T) {
	// Arrange: 30 events of 100 KiB would be a 3 MiB request, close to gRPC's 4 MiB default cap.
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeMetrics{}, func(cfg *Config) {
		cfg.BatchSize = 30
		cfg.FlushInterval = time.Hour
	})
	for i := range 30 {
		c.Record(background(), Event{ID: fmt.Sprintf("e%02d", i), Outcome: OutcomeSuccess, Metadata: strings.Repeat("x", 100*1024)})
	}

	// Act
	flush(t, c)

	// Assert
	calls := tr.snapshot()
	if len(calls) < 2 {
		t.Fatalf("calls = %d, want the events split over several requests", len(calls))
	}
	for i, call := range calls {
		total := 0
		for _, e := range call.events {
			total += e.approxSize()
		}
		if total > maxBatchBytes+maxEventBytes {
			t.Errorf("call %d carries about %d bytes, over the %d budget", i, total, maxBatchBytes)
		}
	}
	if got := len(tr.deliveredIDs()); got != 30 {
		t.Fatalf("delivered %d events, want 30", got)
	}
}

func TestClientSplitsABatchThatKeepsFailingAndDropsTheEventThatPoisonsIt(t *testing.T) {
	// Arrange: one event makes every request that holds it fail with Internal.
	tr := &fakeTransport{poison: map[string]error{"poison": suspect(errors.New("internal"), true)}}
	m := &fakeMetrics{}
	c := newTestClient(t, tr, m, func(cfg *Config) {
		cfg.BatchSize = 4
		cfg.FlushInterval = time.Hour
	})

	// Act
	c.Record(background(), evt("a", OutcomeSuccess))
	c.Record(background(), evt("b", OutcomeSuccess))
	c.Record(background(), evt("poison", OutcomeDenied))
	c.Record(background(), evt("d", OutcomeSuccess))
	flush(t, c)

	// Assert
	assertIDs(t, flattenOK(tr.snapshot()), "a", "b", "d")
	if m.droppedCount(OutcomeDenied, DropRefused) != 1 {
		t.Fatalf("dropped = %v, want the poison event counted as refused", m.dropped)
	}
}

func TestClientNeverDropsASingleEventThatOnlyFailsWithResourceExhausted(t *testing.T) {
	// Arrange: ResourceExhausted is also the writer's rate-limit answer, so a lone event keeps trying.
	tr := &fakeTransport{poison: map[string]error{"e1": suspect(errors.New("resource exhausted"), false)}}
	m := &fakeMetrics{}
	c := newTestClient(t, tr, m)
	c.Record(background(), evt("e1", OutcomeDenied))
	eventually(t, "well past the poison threshold", func() bool { return tr.callCount() >= poisonThreshold+3 })

	// Act
	tr.mu.Lock()
	tr.poison = nil
	tr.mu.Unlock()
	flush(t, c)

	// Assert
	if m.droppedCount(OutcomeDenied, DropRefused) != 0 {
		t.Fatalf("dropped = %v, a rate-limited event must not be discarded", m.dropped)
	}
	if got := tr.deliveredIDs(); len(got) != 1 || got[0] != "e1" {
		t.Fatalf("delivered %v, want [e1]", got)
	}
}

func TestConfigClampsTheBatchSizeToTheQueueSize(t *testing.T) {
	// Act
	cfg := Config{SourceService: "iam-admin", QueueSize: 5, BatchSize: 10}.withDefaults()

	// Assert: a batch larger than the queue could never fill, so nothing would go out early.
	if cfg.BatchSize != 5 {
		t.Fatalf("BatchSize = %d, want 5", cfg.BatchSize)
	}
}

// nextDelay and jittered moved into pkg/asyncbatch with the rest of the
// retry/backoff engine (docs/todo/refactor-plan-todo.md Phase D); they are tested
// there now (TestNextDelayDoublesUpToTheCapWithoutOverflowing,
// TestJitteredStaysWithinHalfToFullOfTheDelay).

func deniedEvent(project, actor, action string) Event {
	return Event{ProjectID: project, ActorType: ActorUser, ActorID: actor, Action: action, Outcome: OutcomeDenied}
}

func TestRecordFoldsRepeatedDeniedEventsFromOneActorIntoOnePerWindow(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	m := &fakeMetrics{}
	c := newTestClient(t, tr, m, func(cfg *Config) { cfg.DeniedWindow = time.Hour })

	// Act
	for range 50 {
		c.Record(background(), deniedEvent("p1", "u1", "project.delete"))
	}
	flush(t, c)

	// Assert
	if got := countEvents(tr.snapshot()); got != 1 {
		t.Fatalf("delivered %d events, want 1", got)
	}
	if got := m.droppedCount(OutcomeDenied, DropAggregated); got != 49 {
		t.Fatalf("aggregated = %d, want 49", got)
	}
}

func TestRecordKeepsDeniedEventsApartWhenActorActionOrScopeDiffer(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeMetrics{}, func(cfg *Config) { cfg.DeniedWindow = time.Hour })

	// Act
	c.Record(background(), deniedEvent("p1", "u1", "project.delete"))
	c.Record(background(), deniedEvent("p1", "u2", "project.delete"))
	c.Record(background(), deniedEvent("p1", "u1", "project.update"))
	c.Record(background(), deniedEvent("p2", "u1", "project.delete"))
	flush(t, c)

	// Assert
	if got := countEvents(tr.snapshot()); got != 4 {
		t.Fatalf("delivered %d events, want 4", got)
	}
}

func TestRecordNeverFoldsSuccessOrErrorEvents(t *testing.T) {
	// Arrange
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeMetrics{}, func(cfg *Config) { cfg.DeniedWindow = time.Hour })

	// Act
	for _, o := range []Outcome{OutcomeSuccess, OutcomeSuccess, OutcomeError, OutcomeError} {
		c.Record(background(), Event{ProjectID: "p1", ActorType: ActorUser, ActorID: "u1", Action: "a", Outcome: o})
	}
	flush(t, c)

	// Assert
	if got := countEvents(tr.snapshot()); got != 4 {
		t.Fatalf("delivered %d events, want 4", got)
	}
}

func TestDeniedLimiterRecordsAgainOnceTheWindowHasPassed(t *testing.T) {
	// Arrange
	now := time.Unix(1000, 0)
	l := newDeniedLimiter(time.Minute, 10, func() time.Time { return now })
	e := deniedEvent("p1", "u1", "a")

	// Act / Assert
	if !l.allow(e) || l.allow(e) {
		t.Fatal("first must pass, second inside the window must fold")
	}
	now = now.Add(time.Minute)
	if !l.allow(e) {
		t.Fatal("an event after the window must be recorded again")
	}
}

func TestDeniedLimiterStaysBoundedAndPassesEventsThroughWhenFull(t *testing.T) {
	// Arrange
	now := time.Unix(1000, 0)
	l := newDeniedLimiter(time.Hour, 2, func() time.Time { return now })

	// Act
	l.allow(deniedEvent("p", "u1", "a"))
	l.allow(deniedEvent("p", "u2", "a"))
	passed := l.allow(deniedEvent("p", "u3", "a"))
	if passed {
		passed = l.allow(deniedEvent("p", "u3", "a"))
	}

	// Assert
	if !passed {
		t.Fatal("when full, new keys must pass through unfolded")
	}
	if len(l.until) != 2 {
		t.Fatalf("tracked %d keys, want it capped at 2", len(l.until))
	}
	now = now.Add(2 * time.Hour)
	l.allow(deniedEvent("p", "u4", "a"))
	if len(l.until) > 2 {
		t.Fatalf("expired windows must be evicted, have %d", len(l.until))
	}
}

func TestNegativeDeniedWindowDisablesFolding(t *testing.T) {
	if newDeniedLimiter(-1, 10, time.Now) != nil {
		t.Fatal("a negative window must disable the limiter")
	}
}

func countEvents(calls []fakeCall) int {
	n := 0
	for _, c := range calls {
		if c.ok {
			n += len(c.events)
		}
	}
	return n
}
