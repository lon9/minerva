package auditlog

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// fakeTransport stands in for the writer. It records every call, can be taken
// down and brought back, can reject chosen events, and can hang until released.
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
	events []Event
	ok     bool
}

func (f *fakeTransport) Send(ctx context.Context, events []Event) ([]result, error) {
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
		if err := f.poison[e.ID]; err != nil && fail == nil {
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
	results := make([]result, len(events))
	for i, e := range events {
		results[i] = result{Accepted: !f.rejectIDs[e.ID]}
		if !results[i].Accepted {
			results[i].Reason = "rejected by the fake writer"
		}
	}
	if f.short {
		results = results[:len(results)-1]
	}
	return results, nil
}

func (f *fakeTransport) record(events []Event, ok bool) {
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

// deliveredIDs are the IDs of events the writer answered for, in call order.
func (f *fakeTransport) deliveredIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		if !c.ok {
			continue
		}
		out = append(out, ids(c.events)...)
	}
	return out
}

func (f *fakeTransport) isClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

// fakeMetrics records what the client reports.
type fakeMetrics struct {
	mu       sync.Mutex
	sent     int
	rejected map[Outcome]int
	dropped  map[string]int // "outcome/reason" -> events
	queueLen func() int
	source   string
	unreg    bool
}

func (m *fakeMetrics) Sent(_ context.Context, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent += n
}

func (m *fakeMetrics) Rejected(_ context.Context, outcome Outcome, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rejected == nil {
		m.rejected = map[Outcome]int{}
	}
	m.rejected[outcome] += n
}

func (m *fakeMetrics) Dropped(_ context.Context, outcome Outcome, reason string, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dropped == nil {
		m.dropped = map[string]int{}
	}
	m.dropped[fmt.Sprintf("%s/%s", outcome, reason)] += n
}

func (m *fakeMetrics) ObserveQueueLength(source string, length func() int) (unregister func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queueLen = length
	m.source = source
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.unreg = true
	}
}

func (m *fakeMetrics) unregistered() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.unreg
}

func (m *fakeMetrics) sentCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sent
}

func (m *fakeMetrics) droppedCount(outcome Outcome, reason string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.dropped[fmt.Sprintf("%s/%s", outcome, reason)]
}

func (m *fakeMetrics) rejectedCount(outcome Outcome) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rejected[outcome]
}

// newTestClient builds a Client on tr with short timings so the tests run fast.
func newTestClient(t *testing.T, tr transport, metrics Metrics, mutate ...func(*Config)) *Client {
	t.Helper()
	cfg := Config{
		SourceService:  "iam-admin",
		QueueSize:      100,
		BatchSize:      10,
		FlushInterval:  5 * time.Millisecond,
		RequestTimeout: time.Second,
		BackoffInitial: 5 * time.Millisecond,
		BackoffMax:     40 * time.Millisecond,
		Metrics:        metrics,
		DeniedWindow:   -1, // tests that record repeated denied events opt in
	}
	for _, m := range mutate {
		m(&cfg)
	}
	c, err := newClient(tr, cfg)
	if err != nil {
		t.Fatalf("newClient: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = c.Shutdown(ctx)
	})
	return c
}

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

var errWriterDown = errors.New("writer is down")
