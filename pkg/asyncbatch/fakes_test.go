package asyncbatch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"
)

// fakeTransport stands in for the peer. It records every call, can be taken
// down and brought back, can reject chosen events, and can hang until
// released.
type fakeTransport struct {
	mu        sync.Mutex
	calls     []fakeCall
	down      error // non-nil: every send fails with it
	failNext  int   // the next N sends fail with failErr, then it recovers
	failErr   error
	rejectIDs map[string]bool
	short     bool // answer with one result too few
	hold      chan struct{}
	closed    bool
	latency   time.Duration    // each send takes this long to answer
	poison    map[string]error // a batch holding one of these event IDs fails with the error
}

type fakeCall struct {
	at     time.Time
	events []testEvent
	ok     bool
}

func (f *fakeTransport) Send(ctx context.Context, events []testEvent) ([]Result, error) {
	f.mu.Lock()
	hold := f.hold
	f.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			f.record(events, false)
			return nil, ctx.Err()
		}
	}

	f.mu.Lock()
	latency := f.latency
	f.mu.Unlock()
	if latency > 0 {
		select {
		case <-time.After(latency):
		case <-ctx.Done():
			f.record(events, false)
			return nil, ctx.Err()
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	fail := f.down
	for _, e := range events {
		if err := f.poison[e.id]; err != nil && fail == nil {
			fail = err
		}
	}
	if fail == nil && f.failNext > 0 {
		f.failNext--
		fail = f.failErr
	}
	if fail != nil {
		f.calls = append(f.calls, fakeCall{at: time.Now(), events: events})
		return nil, fail
	}
	// A short answer is not an answer for the batch, so it does not count as delivered.
	f.calls = append(f.calls, fakeCall{at: time.Now(), events: events, ok: !f.short})
	results := make([]Result, len(events))
	for i, e := range events {
		results[i] = Result{Accepted: !f.rejectIDs[e.id]}
		if !results[i].Accepted {
			results[i].Reason = "rejected by the fake peer"
		}
	}
	if f.short {
		results = results[:len(results)-1]
	}
	return results, nil
}

func (f *fakeTransport) record(events []testEvent, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fakeCall{at: time.Now(), events: events, ok: ok})
}

func (f *fakeTransport) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func (f *fakeTransport) setDown(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = err
}

func (f *fakeTransport) release() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hold != nil {
		close(f.hold)
		f.hold = nil
	}
}

func (f *fakeTransport) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeTransport) snapshot() []fakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeCall(nil), f.calls...)
}

// deliveredIDs are the IDs of events the peer answered for, in call order.
func (f *fakeTransport) deliveredIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		if !c.ok {
			continue
		}
		out = append(out, testIDs(c.events)...)
	}
	return out
}

func (f *fakeTransport) isClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

func flattenOK(calls []fakeCall) []testEvent {
	var out []testEvent
	for _, c := range calls {
		if c.ok {
			out = append(out, c.events...)
		}
	}
	return out
}

// fakeRecorder is what the test-only Hooks report to: sent/rejected/dropped
// counts and the settle/drop log lines, generic over testEvent so a single
// fake exercises both an auditlog-shaped (priority-aware) and a
// platformevents-shaped (plain) caller.
type fakeRecorder struct {
	mu       sync.Mutex
	sent     int
	rejected int
	dropped  map[string]int // reason -> events
}

func (r *fakeRecorder) countSent(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent += n
}

func (r *fakeRecorder) countRejected(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rejected += n
}

func (r *fakeRecorder) countDropped(reason string, n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.dropped == nil {
		r.dropped = map[string]int{}
	}
	r.dropped[reason] += n
}

func (r *fakeRecorder) sentCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sent
}

func (r *fakeRecorder) rejectedCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.rejected
}

func (r *fakeRecorder) droppedCount(reason string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.dropped[reason]
}

// testHooks builds the Hooks[testEvent] a test client runs with. isPriority
// lets a test choose auditlog's (priority-lane) or platformevents' (plain
// FIFO) queue shape.
func testHooks(rec *fakeRecorder, isPriority func(testEvent) bool) Hooks[testEvent] {
	return Hooks[testEvent]{
		ApproxSize: testApproxSize,
		IsPriority: isPriority,

		DropSingle: func(_ testEvent, reason string) {
			rec.countDropped(reason, 1)
		},
		LogDropSingleSummary: func(testEvent, string, int) {},

		DropBatch: func(batch []testEvent, reason string, _ error) {
			rec.countDropped(reason, len(batch))
		},
		Settled: func(batch []testEvent, results []Result) {
			sent, rejected := 0, 0
			for _, r := range results {
				if r.Accepted {
					sent++
				} else {
					rejected++
				}
			}
			if sent > 0 {
				rec.countSent(sent)
			}
			if rejected > 0 {
				rec.countRejected(rejected)
			}
		},

		AnswerMismatchErr: func(got, want int) error {
			return fmt.Errorf("peer answered for %d of %d events", got, want)
		},
		RetryLogMsg: "sending test events failed; will retry",
		SplitLogMsg: "splitting a test batch that keeps failing",
	}
}

// newTestClient builds a Client[testEvent] on tr with short timings so the
// tests run fast. isPriority defaults to auditlog's shape (see testHooks);
// pass a mutate func to swap in a plain-FIFO client.
func newTestClient(t *testing.T, tr Transport[testEvent], rec *fakeRecorder, mutate ...func(*Config, *Hooks[testEvent])) *Client[testEvent] {
	t.Helper()
	cfg := Config{
		QueueSize:       100,
		BatchSize:       10,
		FlushInterval:   5 * time.Millisecond,
		RequestTimeout:  time.Second,
		BackoffInitial:  5 * time.Millisecond,
		BackoffMax:      40 * time.Millisecond,
		MaxEventBytes:   1 << 20,
		MaxBatchBytes:   MaxBatchBytes,
		PoisonThreshold: PoisonThreshold,
		DropLogInterval: time.Hour, // tests assert counts, not the throttled log line
		Logger:          slog.New(slog.DiscardHandler),
		ClosedErr:       errClosedForTest,
	}
	hooks := testHooks(rec, testIsPriority)
	for _, m := range mutate {
		m(&cfg, &hooks)
	}
	c := New[testEvent](tr, cfg, hooks)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = c.Shutdown(ctx, nil)
	})
	return c
}

var errClosedForTest = errors.New("asyncbatch: client is shut down")
var errPeerDown = errors.New("peer is down")

// eventually polls cond until it holds or the deadline passes.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
