package asyncbatch

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
)

func background() context.Context { return context.Background() }

func flush(t *testing.T, c *Client[testEvent]) {
	t.Helper()
	ctx, cancel := context.WithTimeout(background(), 2*time.Second)
	defer cancel()
	if err := c.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}
}

func TestEnqueueDeliversTheEventToThePeer(t *testing.T) {
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeRecorder{})

	c.Enqueue(tev("e1"))
	flush(t, c)

	calls := tr.snapshot()
	if len(calls) != 1 || len(calls[0].events) != 1 || calls[0].events[0].id != "e1" {
		t.Fatalf("calls = %+v, want one call with event e1", calls)
	}
}

func TestEnqueueSendsAFullBatchWithoutWaitingForTheFlushInterval(t *testing.T) {
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeRecorder{}, func(cfg *Config, _ *Hooks[testEvent]) {
		cfg.BatchSize = 3
		cfg.FlushInterval = time.Hour
	})

	for i := range 3 {
		c.Enqueue(tev(fmt.Sprintf("e%d", i)))
	}

	eventually(t, "the full batch to be sent", func() bool { return tr.callCount() == 1 })
	if n := len(tr.snapshot()[0].events); n != 3 {
		t.Fatalf("batch size = %d, want 3", n)
	}
}

func TestEnqueueHoldsAPartialBatchUntilTheIntervalOrAFlush(t *testing.T) {
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeRecorder{}, func(cfg *Config, _ *Hooks[testEvent]) {
		cfg.BatchSize = 3
		cfg.FlushInterval = time.Hour
	})
	for i := range 3 {
		c.Enqueue(tev(fmt.Sprintf("a%d", i)))
	}
	eventually(t, "the first batch", func() bool { return tr.callCount() == 1 })

	c.Enqueue(tev("b0"))
	c.Enqueue(tev("b1"))
	time.Sleep(30 * time.Millisecond)

	if tr.callCount() != 1 {
		t.Fatalf("calls = %d, a partial batch must wait for the interval or a flush", tr.callCount())
	}
	flush(t, c)
	if calls := tr.snapshot(); len(calls) != 2 || len(calls[1].events) != 2 {
		t.Fatalf("calls = %+v, want a second call with the two remaining events", calls)
	}
}

func TestEnqueueSendsAPartialBatchOnceTheFlushIntervalElapses(t *testing.T) {
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeRecorder{}, func(cfg *Config, _ *Hooks[testEvent]) {
		cfg.BatchSize = 100
		cfg.FlushInterval = 20 * time.Millisecond
	})

	c.Enqueue(tev("e1"))

	eventually(t, "the interval flush", func() bool { return tr.callCount() == 1 })
}

func TestFlushReturnsOnceThePeerHasAnsweredForEveryQueuedEvent(t *testing.T) {
	tr := &fakeTransport{}
	rec := &fakeRecorder{}
	c := newTestClient(t, tr, rec, func(cfg *Config, _ *Hooks[testEvent]) {
		cfg.BatchSize = 4
		cfg.FlushInterval = time.Hour
	})
	for i := range 10 {
		c.Enqueue(tev(fmt.Sprintf("e%02d", i)))
	}

	flush(t, c)

	if got := len(tr.deliveredIDs()); got != 10 {
		t.Fatalf("delivered %d events, want 10", got)
	}
	if rec.sentCount() != 10 || c.QueueLen() != 0 {
		t.Fatalf("sent = %d, queue = %d; want 10 and 0", rec.sentCount(), c.QueueLen())
	}
}

func TestFlushGivesUpAtTheDeadlineWhileThePeerIsDownAndKeepsTheEvents(t *testing.T) {
	tr := &fakeTransport{}
	tr.setDown(errPeerDown)
	c := newTestClient(t, tr, &fakeRecorder{})
	c.Enqueue(tevp("e1"))
	ctx, cancel := context.WithTimeout(background(), 40*time.Millisecond)
	defer cancel()

	err := c.Flush(ctx)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Flush err = %v, want DeadlineExceeded", err)
	}
	tr.setDown(nil)
	flush(t, c)
	if got := tr.deliveredIDs(); len(got) != 1 || got[0] != "e1" {
		t.Fatalf("delivered %v, want [e1] once the peer came back", got)
	}
}

func TestShutdownSendsTheRemainingEventsThenClosesTheTransport(t *testing.T) {
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeRecorder{}, func(cfg *Config, _ *Hooks[testEvent]) { cfg.FlushInterval = time.Hour })
	c.Enqueue(tev("e1"))
	c.Enqueue(tevp("e2"))
	ctx, cancel := context.WithTimeout(background(), 2*time.Second)
	defer cancel()

	err := c.Shutdown(ctx, nil)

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
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeRecorder{})
	ctx, cancel := context.WithTimeout(background(), 2*time.Second)
	defer cancel()
	if err := c.Shutdown(ctx, nil); err != nil {
		t.Fatalf("first Shutdown: %v", err)
	}

	err := c.Shutdown(ctx, nil)

	if err != nil {
		t.Fatalf("second Shutdown: %v", err)
	}
}

func TestShutdownRunsOnOwnerCleanupExactlyOnceBeforeClosingTheTransport(t *testing.T) {
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeRecorder{})
	ctx, cancel := context.WithTimeout(background(), 2*time.Second)
	defer cancel()
	var calls int
	cleanup := func() {
		calls++
		if tr.isClosed() {
			t.Error("onOwnerCleanup ran after the transport was closed, want before")
		}
	}

	if err := c.Shutdown(ctx, cleanup); err != nil {
		t.Fatalf("first Shutdown: %v", err)
	}
	if err := c.Shutdown(ctx, cleanup); err != nil {
		t.Fatalf("second Shutdown: %v", err)
	}

	if calls != 1 {
		t.Fatalf("onOwnerCleanup ran %d times, want exactly 1 (only the owner)", calls)
	}
}

func TestEnqueueAfterShutdownDropsTheEventAndCountsIt(t *testing.T) {
	tr := &fakeTransport{}
	rec := &fakeRecorder{}
	c := newTestClient(t, tr, rec)
	ctx, cancel := context.WithTimeout(background(), 2*time.Second)
	defer cancel()
	if err := c.Shutdown(ctx, nil); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	c.Enqueue(tevp("late"))

	if rec.droppedCount(DropShutdown) != 1 {
		t.Fatalf("dropped = %v, want the late event counted as shutdown", rec.dropped)
	}
	if len(tr.deliveredIDs()) != 0 {
		t.Fatal("nothing may be sent after Shutdown")
	}
}

func TestShutdownWithThePeerDownReturnsAtTheDeadlineAndCountsWhatItLost(t *testing.T) {
	tr := &fakeTransport{}
	tr.setDown(errPeerDown)
	rec := &fakeRecorder{}
	c := newTestClient(t, tr, rec, func(cfg *Config, _ *Hooks[testEvent]) { cfg.BatchSize = 2 })
	c.Enqueue(tev("s1"))
	c.Enqueue(tevp("d1"))
	eventually(t, "the batch to be tried", func() bool { return tr.callCount() >= 1 })
	c.Enqueue(tev("s2"))
	ctx, cancel := context.WithTimeout(background(), 50*time.Millisecond)
	defer cancel()

	err := c.Shutdown(ctx, nil)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown err = %v, want DeadlineExceeded", err)
	}
	if got := rec.droppedCount(DropShutdown); got != 3 {
		t.Errorf("dropped = %d, want 3 (in flight + queued)", got)
	}
	if !tr.isClosed() {
		t.Error("the transport must be closed even when Shutdown times out")
	}
}

func TestClientKeepsTheBatchAndResendsItAfterThePeerRecovers(t *testing.T) {
	tr := &fakeTransport{failNext: 3, failErr: errPeerDown}
	rec := &fakeRecorder{}
	c := newTestClient(t, tr, rec)
	c.Enqueue(tev("e1"))
	c.Enqueue(tevp("e2"))

	flush(t, c)

	calls := tr.snapshot()
	if len(calls) != 4 {
		t.Fatalf("calls = %d, want 3 failures + 1 success", len(calls))
	}
	for i, call := range calls {
		assertTestIDs(t, call.events, "e1", "e2")
		if want := i == 3; call.ok != want {
			t.Errorf("call %d ok = %v, want %v", i, call.ok, want)
		}
	}
	if rec.sentCount() != 2 {
		t.Errorf("sent = %d, want 2", rec.sentCount())
	}
}

func TestClientBacksOffExponentiallyBetweenRetries(t *testing.T) {
	tr := &fakeTransport{failNext: 4, failErr: errPeerDown}
	c := newTestClient(t, tr, &fakeRecorder{}, func(cfg *Config, _ *Hooks[testEvent]) {
		cfg.BackoffInitial = 10 * time.Millisecond
		cfg.BackoffMax = 40 * time.Millisecond
	})

	c.Enqueue(tev("e1"))
	flush(t, c)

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

func TestClientDropsABatchThePeerRefusesForGoodAndKeepsWorking(t *testing.T) {
	tr := &fakeTransport{}
	tr.setDown(Permanent(errors.New("invalid argument")))
	rec := &fakeRecorder{}
	c := newTestClient(t, tr, rec)
	c.Enqueue(tev("s1"))
	c.Enqueue(tevp("d1"))
	eventually(t, "the batch to be dropped", func() bool { return rec.droppedCount(DropRefused) == 2 })
	time.Sleep(30 * time.Millisecond)

	tr.setDown(nil)
	c.Enqueue(tev("next"))
	flush(t, c)

	if tr.callCount() != 2 {
		t.Fatalf("calls = %d, want the refused batch tried once plus the next one", tr.callCount())
	}
	if got := tr.deliveredIDs(); len(got) != 1 || got[0] != "next" {
		t.Fatalf("delivered %v, want [next]", got)
	}
}

func TestClientDoesNotResendEventsThePeerRejected(t *testing.T) {
	tr := &fakeTransport{rejectIDs: map[string]bool{"bad": true}}
	rec := &fakeRecorder{}
	c := newTestClient(t, tr, rec)
	c.Enqueue(tev("ok1"))
	c.Enqueue(tevp("bad"))
	c.Enqueue(tev("ok2"))

	flush(t, c)
	time.Sleep(30 * time.Millisecond)

	if tr.callCount() != 1 {
		t.Fatalf("calls = %d, a rejected event must not trigger a resend", tr.callCount())
	}
	if rec.sentCount() != 2 || rec.rejectedCount() != 1 {
		t.Fatalf("sent = %d, rejected = %d; want 2 and 1", rec.sentCount(), rec.rejectedCount())
	}
}

func TestClientRetriesWhenThePeerAnswersForFewerEventsThanItWasSent(t *testing.T) {
	tr := &fakeTransport{short: true}
	c := newTestClient(t, tr, &fakeRecorder{})
	c.Enqueue(tev("e1"))
	c.Enqueue(tev("e2"))
	eventually(t, "a retry", func() bool { return tr.callCount() >= 2 })

	tr.mu.Lock()
	tr.short = false
	tr.mu.Unlock()
	flush(t, c)

	if got := tr.deliveredIDs(); len(got) != 2 {
		t.Fatalf("delivered %v, want both events after the peer answered in full", got)
	}
}

func TestQueueShedsSheddableBeforePriorityWhileThePeerIsDown(t *testing.T) {
	tr := &fakeTransport{}
	tr.setDown(errPeerDown)
	rec := &fakeRecorder{}
	c := newTestClient(t, tr, rec, func(cfg *Config, _ *Hooks[testEvent]) {
		cfg.QueueSize = 3
		cfg.BatchSize = 1
	})
	c.Enqueue(tev("s1"))
	eventually(t, "s1 to be in flight", func() bool { return tr.callCount() >= 1 })
	for _, id := range []string{"s2", "s3", "s4"} {
		c.Enqueue(tev(id))
	}

	c.Enqueue(tevp("d1"))
	c.Enqueue(tevp("d2"))
	c.Enqueue(tevp("d3"))
	c.Enqueue(tevp("d4"))

	if got := rec.droppedCount(DropQueueFull); got != 4 {
		t.Errorf("dropped = %d, want 4 (3 sheddable + 1 priority newcomer)", got)
	}
	tr.setDown(nil)
	flush(t, c)
	assertTestIDs(t, flattenOK(tr.snapshot()), "s1", "d1", "d2", "d3")
}

func TestEnqueueNeverBlocksWhileThePeerHangs(t *testing.T) {
	tr := &fakeTransport{hold: make(chan struct{})}
	defer tr.release()
	c := newTestClient(t, tr, &fakeRecorder{}, func(cfg *Config, _ *Hooks[testEvent]) {
		cfg.QueueSize = 5
		cfg.BatchSize = 1
	})

	start := time.Now()
	for i := range 2000 {
		c.Enqueue(tev(fmt.Sprintf("e%d", i)))
	}

	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("2000 Enqueue calls took %v; Enqueue must not wait for the peer", elapsed)
	}
	if c.QueueLen() > 5 {
		t.Fatalf("queue length = %d, exceeds the bound of 5", c.QueueLen())
	}
}

func TestEnqueueIsSafeForConcurrentUse(t *testing.T) {
	tr := &fakeTransport{}
	rec := &fakeRecorder{}
	c := newTestClient(t, tr, rec, func(cfg *Config, _ *Hooks[testEvent]) { cfg.QueueSize = 10000 })

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := range 200 {
				c.Enqueue(tev(fmt.Sprintf("g%d-%d", g, i)))
			}
		}(g)
	}
	wg.Wait()
	flush(t, c)

	seen := map[string]bool{}
	for _, id := range tr.deliveredIDs() {
		seen[id] = true
	}
	if len(seen) != 1600 || rec.sentCount() != 1600 {
		t.Fatalf("delivered %d distinct events, sent = %d; want 1600 each", len(seen), rec.sentCount())
	}
}

func TestFlushCompletesEvenWhileEnqueueKeepsTheQueueNonEmpty(t *testing.T) {
	tr := &fakeTransport{latency: 3 * time.Millisecond} // drains about 3k events/s
	c := newTestClient(t, tr, &fakeRecorder{}, func(cfg *Config, _ *Hooks[testEvent]) {
		cfg.QueueSize = 3000
		cfg.BatchSize = 10
	})
	for i := range 5 {
		c.Enqueue(tev(fmt.Sprintf("early%d", i)))
	}
	stop := make(chan struct{})
	var producers sync.WaitGroup
	producers.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				c.Enqueue(tev("x"))
				time.Sleep(50 * time.Microsecond)
			}
		}
	})
	defer func() { close(stop); producers.Wait() }()
	ctx, cancel := context.WithTimeout(background(), time.Second)
	defer cancel()

	err := c.Flush(ctx)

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

func TestFlushAfterShutdownReturnsClosedErrAndLeavesNoWaiter(t *testing.T) {
	c := newTestClient(t, &fakeTransport{}, &fakeRecorder{})
	ctx, cancel := context.WithTimeout(background(), 2*time.Second)
	defer cancel()
	if err := c.Shutdown(ctx, nil); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	var errs []error
	for range 50 {
		errs = append(errs, c.Flush(ctx))
	}

	for _, err := range errs {
		if !errors.Is(err, errClosedForTest) {
			t.Fatalf("Flush after Shutdown = %v, want ClosedErr", err)
		}
	}
	if n := c.PendingWaiters(); n != 0 {
		t.Fatalf("%d waiters left behind by Flush calls after Shutdown", n)
	}
}

func TestFlushThatGivesUpRemovesItsWaiter(t *testing.T) {
	tr := &fakeTransport{}
	tr.setDown(errPeerDown)
	c := newTestClient(t, tr, &fakeRecorder{})
	c.Enqueue(tev("e1"))
	ctx, cancel := context.WithTimeout(background(), 20*time.Millisecond)
	defer cancel()

	err := c.Flush(ctx)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Flush = %v, want DeadlineExceeded", err)
	}
	if n := c.PendingWaiters(); n != 0 {
		t.Fatalf("%d waiters left behind by a Flush that gave up", n)
	}
}

func TestShutdownOfAnIdleClientSucceedsEvenWithAnExpiredContext(t *testing.T) {
	for i := range 50 {
		tr := &fakeTransport{}
		c := newTestClient(t, tr, &fakeRecorder{})
		ctx, cancel := context.WithCancel(background())
		cancel()

		err := c.Shutdown(ctx, nil)

		if err != nil {
			t.Fatalf("run %d: Shutdown of an idle client with a cancelled ctx = %v, want nil", i, err)
		}
	}
}

func TestASecondShutdownWithAShortDeadlineDoesNotCutTheFirstOnesDrainShort(t *testing.T) {
	tr := &fakeTransport{}
	tr.setDown(errPeerDown)
	c := newTestClient(t, tr, &fakeRecorder{})
	c.Enqueue(tevp("e1"))
	eventually(t, "the batch to be tried", func() bool { return tr.callCount() >= 1 })

	longCtx, cancelLong := context.WithTimeout(background(), 3*time.Second)
	defer cancelLong()
	first := make(chan error, 1)
	go func() { first <- c.Shutdown(longCtx, nil) }()
	eventually(t, "the first Shutdown to start", c.Closed)

	shortCtx, cancelShort := context.WithTimeout(background(), 30*time.Millisecond)
	defer cancelShort()

	secondErr := c.Shutdown(shortCtx, nil)
	tr.setDown(nil)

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

func TestEnqueueDropsAnEventTooLargeToSendAndKeepsTheRest(t *testing.T) {
	tr := &fakeTransport{}
	rec := &fakeRecorder{}
	c := newTestClient(t, tr, rec, func(cfg *Config, _ *Hooks[testEvent]) { cfg.MaxEventBytes = 10 })

	c.Enqueue(testEvent{id: "huge", priority: true, payload: strings.Repeat("x", 100)})
	c.Enqueue(tev("ok"))
	flush(t, c)

	if rec.droppedCount(DropOversized) != 1 {
		t.Fatalf("dropped = %v, want the huge event counted as oversized", rec.dropped)
	}
	if got := tr.deliveredIDs(); len(got) != 1 || got[0] != "ok" {
		t.Fatalf("delivered %v, want [ok]", got)
	}
}

func TestClientCapsABatchByItsEncodedSizeNotOnlyByItsEventCount(t *testing.T) {
	tr := &fakeTransport{}
	c := newTestClient(t, tr, &fakeRecorder{}, func(cfg *Config, _ *Hooks[testEvent]) {
		cfg.BatchSize = 30
		cfg.FlushInterval = time.Hour
		cfg.MaxBatchBytes = 100 * 30 // room for well under 30 full-size events
	})
	for i := range 30 {
		c.Enqueue(testEvent{id: fmt.Sprintf("e%02d", i), payload: strings.Repeat("x", 100)})
	}

	flush(t, c)

	calls := tr.snapshot()
	if len(calls) < 2 {
		t.Fatalf("calls = %d, want the events split over several requests", len(calls))
	}
	if got := len(tr.deliveredIDs()); got != 30 {
		t.Fatalf("delivered %d events, want 30", got)
	}
}

func TestClientSplitsABatchThatKeepsFailingAndDropsTheEventThatPoisonsIt(t *testing.T) {
	tr := &fakeTransport{poison: map[string]error{"poison": Suspect(errors.New("internal"), true)}}
	rec := &fakeRecorder{}
	c := newTestClient(t, tr, rec, func(cfg *Config, _ *Hooks[testEvent]) {
		cfg.BatchSize = 4
		cfg.FlushInterval = time.Hour
	})

	c.Enqueue(tev("a"))
	c.Enqueue(tev("b"))
	c.Enqueue(tevp("poison"))
	c.Enqueue(tev("d"))
	flush(t, c)

	assertTestIDs(t, flattenOK(tr.snapshot()), "a", "b", "d")
	if rec.droppedCount(DropRefused) != 1 {
		t.Fatalf("dropped = %v, want the poison event counted as refused", rec.dropped)
	}
}

func TestClientNeverDropsASingleEventThatOnlyFailsWithADropSingleFalseSuspectError(t *testing.T) {
	tr := &fakeTransport{poison: map[string]error{"e1": Suspect(errors.New("resource exhausted"), false)}}
	rec := &fakeRecorder{}
	c := newTestClient(t, tr, rec)
	c.Enqueue(tevp("e1"))
	eventually(t, "well past the poison threshold", func() bool { return tr.callCount() >= PoisonThreshold+3 })

	tr.mu.Lock()
	tr.poison = nil
	tr.mu.Unlock()
	flush(t, c)

	if rec.droppedCount(DropRefused) != 0 {
		t.Fatalf("dropped = %v, a rate-limited event must not be discarded", rec.dropped)
	}
	if got := tr.deliveredIDs(); len(got) != 1 || got[0] != "e1" {
		t.Fatalf("delivered %v, want [e1]", got)
	}
}

func TestNextDelayDoublesUpToTheCapWithoutOverflowing(t *testing.T) {
	cases := []struct{ d, limit, want time.Duration }{
		{10 * time.Millisecond, 40 * time.Millisecond, 20 * time.Millisecond},
		{20 * time.Millisecond, 40 * time.Millisecond, 40 * time.Millisecond},
		{40 * time.Millisecond, 40 * time.Millisecond, 40 * time.Millisecond},
		{time.Duration(math.MaxInt64/2 + 1), time.Duration(math.MaxInt64), time.Duration(math.MaxInt64)},
	}
	for _, tc := range cases {
		if got := nextDelay(tc.d, tc.limit); got != tc.want {
			t.Errorf("nextDelay(%v, %v) = %v, want %v", tc.d, tc.limit, got, tc.want)
		}
	}
}

func TestJitteredStaysWithinHalfToFullOfTheDelay(t *testing.T) {
	d := 100 * time.Millisecond
	for range 1000 {
		if got := jittered(d); got < d/2 || got > d {
			t.Fatalf("jittered(%v) = %v, want within [%v, %v]", d, got, d/2, d)
		}
	}
}
