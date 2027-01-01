// Package asyncbatch is the shared sending engine behind pkg/auditlog and
// pkg/platformevents (docs/todo/refactor-plan-todo.md Phase D): both packages queue
// events in-process and send them to a peer (audit-writer,
// notification-worker) in batches from a background goroutine, resending each
// batch with exponential backoff until the peer answers for it.
//
// Client[E] owns everything about that delivery loop that does not depend on
// what an event looks like or what the peer's Metrics interface can express:
// the bounded queue, batching, retry/backoff, poison-batch splitting, Flush's
// wait-for-settled semantics and Shutdown's drain-or-abandon race. Where the
// two callers differ (auditlog buckets by Outcome and reads a trace ID off
// ctx; platformevents does neither), the difference is a Hooks[E] function
// value the caller supplies, never a branch here.
package asyncbatch

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"
)

// Reasons an event was dropped without reaching the peer. Both callers expose
// these under their own package-local names (auditlog.DropQueueFull etc.);
// the values must stay stable, since they label a production metric.
const (
	DropQueueFull = "queue_full"
	DropShutdown  = "shutdown"
	DropRefused   = "refused"
	DropOversized = "oversized"
)

// Implementation constants both callers happened to agree on. A caller that
// ever needs a different value should take it as a Config field instead of
// relying on these staying the same for both.
const (
	// MaxBatchBytes bounds one request's estimated size, well under gRPC's
	// 4 MiB default message limit.
	MaxBatchBytes = 2 << 20
	// PoisonThreshold is how many times in a row a batch may fail in a way
	// that might be the batch's own fault (a SuspectError) before it is split
	// to isolate the culprit.
	PoisonThreshold = 5
	// MaxLoggedIDs bounds the event IDs a caller's drop/settle hook should
	// list in one log line.
	MaxLoggedIDs = 10
	// DropLogInterval throttles Client's own "events dropped" summary line: a
	// flood of drops during an outage must not become a flood of log lines.
	DropLogInterval = 5 * time.Second
)

// Config configures a Client. Every field is required (the callers compute
// their own defaults, and clamp BatchSize to their peer's limits, before
// filling this in); Client applies none of its own.
type Config struct {
	QueueSize      int
	BatchSize      int
	FlushInterval  time.Duration
	RequestTimeout time.Duration
	BackoffInitial time.Duration
	BackoffMax     time.Duration

	// MaxEventBytes is the most one event may weigh; Enqueue drops a larger
	// one as DropOversized rather than let it break every request batched
	// with it. The two callers use different limits, so unlike MaxBatchBytes
	// below this is not one of the shared constants.
	MaxEventBytes   int
	MaxBatchBytes   int
	PoisonThreshold int
	DropLogInterval time.Duration

	// FIFO relaxes the queue's default eviction rule (an incoming event
	// Hooks.IsPriority marks true may evict the oldest one it marks false; an
	// incoming false event never evicts and is refused once nothing false is
	// left) so that any incoming event may evict the oldest false one.
	// Combined with a Hooks.IsPriority that always returns false, that makes
	// the queue a plain FIFO with no priority tier — platformevents' shape.
	// auditlog leaves this false: a new low-priority event never displaces an
	// older one of the same standing.
	FIFO bool

	Logger *slog.Logger
	// ClosedErr is what Flush and a losing Shutdown call return once the
	// client has shut down. Each caller passes its own sentinel (auditlog.
	// ErrClosed, platformevents.ErrClosed) so errors.Is keeps working for it.
	ClosedErr error
}

// Hooks absorbs everything about E that Client itself cannot express: sizing
// and queue priority, and the metrics/log wording for a drop or a settled
// batch, which differ between auditlog (buckets by Outcome) and
// platformevents (does not).
type Hooks[E any] struct {
	// ApproxSize estimates e's size on the wire, for MaxEventBytes and
	// MaxBatchBytes.
	ApproxSize func(e E) int
	// IsPriority reports whether e belongs in the queue's non-sheddable lane
	// (audit-log-design.md 6章: denied/error survive a full queue before
	// success does). A hook that always returns false gives a plain FIFO
	// queue, which is platformevents' shape.
	IsPriority func(e E) bool

	// DropSingle reports one event dropped by Enqueue (oversized, shutdown,
	// queue-full) to the caller's Metrics. Called for every drop.
	DropSingle func(e E, reason string)
	// LogDropSingleSummary logs a burst of DropSingle drops, throttled to at
	// most once per Config.DropLogInterval. n is how many were dropped since
	// the last log line (which may span more than one reason or event shape).
	LogDropSingleSummary func(e E, reason string, n int)

	// DropBatch reports a non-empty batch dropped by deliver (refused for
	// good, or abandoned at shutdown) to the caller's Metrics and Logger.
	DropBatch func(batch []E, reason string, cause error)
	// Settled reports a batch the peer answered for: which were accepted
	// (Metrics.Sent) and which were rejected in validation (Metrics.Rejected
	// plus a log line), to the caller's Metrics and Logger.
	Settled func(batch []E, results []Result)

	// AnswerMismatchErr builds the error deliver treats as a failed attempt
	// when the peer's response covers fewer events than were sent.
	AnswerMismatchErr func(got, want int) error
	// RetryLogMsg and SplitLogMsg are the caller's wording ("sending audit
	// events failed; will retry" / "splitting an audit batch that keeps
	// failing") for deliver's two log lines.
	RetryLogMsg string
	SplitLogMsg string
}

// waiter is a Flush call: done is closed once every event with a sequence
// number below target has been answered for or discarded.
type waiter struct {
	target uint64
	done   chan struct{}
}

// Client queues events of type E and sends them to a peer in the background.
// It is safe for concurrent use.
type Client[E any] struct {
	cfg   Config
	tr    Transport[E]
	hooks Hooks[E]

	mu           sync.Mutex
	q            *queue[E]
	closed       bool
	waiters      []waiter
	inflight     bool
	inflightFrom uint64

	logMu       sync.Mutex
	unloggedDrp int
	lastDropLog time.Time

	wake   chan struct{} // capacity 1: something changed for the sender
	ctx    context.Context
	cancel context.CancelFunc
	exited chan struct{}

	shutdownStarted atomic.Bool
	abandoned       atomic.Int64 // events given up on because Shutdown's deadline passed
	closeErr        error
}

// New constructs a Client and starts its sender goroutine. The caller has
// already validated cfg (New assumes every field is set).
func New[E any](tr Transport[E], cfg Config, hooks Hooks[E]) *Client[E] {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Client[E]{
		cfg:    cfg,
		tr:     tr,
		hooks:  hooks,
		q:      newQueue[E](cfg.QueueSize, hooks.IsPriority, hooks.ApproxSize, cfg.FIFO),
		wake:   make(chan struct{}, 1),
		ctx:    ctx,
		cancel: cancel,
		exited: make(chan struct{}),
	}
	go c.run()
	return c
}

// Enqueue queues e for sending and returns at once: it never blocks on the
// peer. An oversized event, or one recorded after Shutdown, is dropped and
// counted through Hooks.DropSingle; a full queue sheds an event the same way,
// per Hooks.IsPriority.
func (c *Client[E]) Enqueue(e E) {
	if c.hooks.ApproxSize(e) > c.cfg.MaxEventBytes {
		c.noteDrop(e, DropOversized)
		return
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		c.noteDrop(e, DropShutdown)
		return
	}
	dropped := c.q.push(e)
	full := c.q.len() >= c.cfg.BatchSize
	c.mu.Unlock()

	if dropped != nil {
		c.noteDrop(*dropped, DropQueueFull)
	}
	if full {
		c.signal()
	}
}

// QueueLen is the number of events waiting to be sent, not counting a batch
// that is in flight.
func (c *Client[E]) QueueLen() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.q.len()
}

// PendingWaiters is the number of Flush calls still waiting for their events
// to be answered for. Exposed for tests: a leaked waiter would never wake.
func (c *Client[E]) PendingWaiters() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.waiters)
}

// Closed reports whether Shutdown has been called (no more events are
// accepted), even if the drain has not finished yet. Exposed for tests.
func (c *Client[E]) Closed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// Flush returns once the peer has answered for every event enqueued before
// the call (events enqueued meanwhile need not have been sent). While the
// peer is unreachable it keeps retrying until ctx ends, then returns ctx's
// error; the events stay queued and the sender keeps trying. It returns
// Config.ClosedErr if the client has shut down.
func (c *Client[E]) Flush(ctx context.Context) error {
	c.mu.Lock()
	select {
	case <-c.exited:
		c.mu.Unlock()
		return c.cfg.ClosedErr
	default:
	}
	target := c.q.nextSeq
	if target <= c.lowestUnsettledLocked() {
		c.mu.Unlock()
		return nil
	}
	w := waiter{target: target, done: make(chan struct{})}
	c.waiters = append(c.waiters, w)
	c.mu.Unlock()
	c.signal()

	select {
	case <-w.done:
		return nil
	case <-c.exited:
		return c.abandonWaiter(w, c.cfg.ClosedErr)
	case <-ctx.Done():
		return c.abandonWaiter(w, ctx.Err())
	}
}

// abandonWaiter removes w and returns err, unless w completed in the
// meantime, in which case its events were delivered and the caller should
// hear success.
func (c *Client[E]) abandonWaiter(w waiter, err error) error {
	select {
	case <-w.done:
		return nil
	default:
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, x := range c.waiters {
		if x.done == w.done {
			c.waiters = append(c.waiters[:i], c.waiters[i+1:]...)
			break
		}
	}
	return err
}

// Shutdown stops accepting events, sends what is queued and closes the
// transport. If ctx ends first (the peer is unreachable), it abandons the
// events still unsent, counts them as dropped and returns ctx's error.
//
// The first call owns the shutdown: only it may cut the drain short, and only
// when its own ctx ends. A later call (a deferred cleanup racing a signal
// handler) just waits for the first to finish, or for its own ctx.
//
// onOwnerCleanup, if not nil, runs once — only for the owning call, only
// after the drain finishes and before the transport is closed — so a caller
// can unregister a queue-length gauge at the same point the original,
// single-package client did.
func (c *Client[E]) Shutdown(ctx context.Context, onOwnerCleanup func()) error {
	owner := c.shutdownStarted.CompareAndSwap(false, true)
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.signal()

	if !owner {
		select {
		case <-c.exited:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	var err error
	select {
	case <-c.exited:
	case <-ctx.Done():
		c.cancel()
		<-c.exited
		// A deadline that found nothing left to send is not a failure.
		if c.abandoned.Load() > 0 {
			err = ctx.Err()
		}
	}
	if onOwnerCleanup != nil {
		onOwnerCleanup()
	}
	c.closeErr = c.tr.Close()
	if err != nil {
		return err
	}
	return c.closeErr
}

func (c *Client[E]) signal() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// lowestUnsettledLocked is the sequence number below which every event has
// been answered for or discarded. Events leave the queue in arrival order, so
// it is the batch in flight's first event, else the queue's head, else the
// next number.
func (c *Client[E]) lowestUnsettledLocked() uint64 {
	if c.inflight {
		return c.inflightFrom
	}
	if seq, ok := c.q.oldestSeq(); ok {
		return seq
	}
	return c.q.nextSeq
}

func (c *Client[E]) completeWaitersLocked() {
	lowest := c.lowestUnsettledLocked()
	kept := c.waiters[:0]
	for _, w := range c.waiters {
		if w.target <= lowest {
			close(w.done)
			continue
		}
		kept = append(kept, w)
	}
	c.waiters = kept
}

// run is the sender goroutine: it turns the queue into batches, on a full
// batch, on the flush interval, or when a Flush or Shutdown asks for
// everything.
func (c *Client[E]) run() {
	defer close(c.exited)
	ticker := time.NewTicker(c.cfg.FlushInterval)
	defer ticker.Stop()
	for {
		force := false
		select {
		case <-c.ctx.Done():
			c.abandonQueue()
			return
		case <-ticker.C:
			force = true
		case <-c.wake:
		}
		for {
			batch := c.next(force)
			if batch == nil {
				break
			}
			if !c.deliver(batch) {
				c.abandonQueue()
				return
			}
		}
		if c.drainedAfterClose() {
			return
		}
	}
}

// drainedAfterClose reports whether Shutdown has been called and nothing is
// left to send, so the sender can stop.
func (c *Client[E]) drainedAfterClose() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed && c.q.len() == 0
}

// next takes the next batch to send, or nil if none is due. The batch the
// previous call returned has been settled by now, so it first completes the
// Flush calls that were waiting only for events up to there.
func (c *Client[E]) next(force bool) []E {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.inflight = false
	c.completeWaitersLocked()
	n := c.q.len()
	if n == 0 {
		return nil
	}
	if n < c.cfg.BatchSize && !force && len(c.waiters) == 0 && !c.closed {
		return nil
	}
	events, first := c.q.popBytes(c.cfg.BatchSize, c.cfg.MaxBatchBytes)
	c.inflight, c.inflightFrom = true, first
	return events
}

// deliver sends batch until the peer answers for it, resending the very same
// batch after each failure. A batch that keeps failing in a way that may be
// its own fault is split in half so one bad event cannot hold up the rest. It
// returns false only when the client was told to stop, in which case the
// batch has been counted as dropped.
func (c *Client[E]) deliver(batch []E) bool {
	delay := c.cfg.BackoffInitial
	suspectFailures := 0
	for {
		ctx, cancel := context.WithTimeout(c.ctx, c.cfg.RequestTimeout)
		results, err := c.tr.Send(ctx, batch)
		cancel()
		if err == nil && len(results) != len(batch) {
			err = c.hooks.AnswerMismatchErr(len(results), len(batch))
		}
		if err == nil {
			c.hooks.Settled(batch, results)
			return true
		}
		if IsPermanent(err) {
			c.dropBatch(batch, DropRefused, err)
			return true
		}
		if c.ctx.Err() != nil {
			c.dropBatch(batch, DropShutdown, nil)
			return false
		}
		if s, ok := errors.AsType[*SuspectError](err); ok {
			suspectFailures++
			if suspectFailures >= c.cfg.PoisonThreshold {
				if len(batch) > 1 {
					return c.deliverHalves(batch)
				}
				if s.DropSingle {
					c.dropBatch(batch, DropRefused, err)
					return true
				}
			}
		} else {
			suspectFailures = 0
		}
		c.cfg.Logger.Warn(c.hooks.RetryLogMsg, "events", len(batch), "retry_in_at_most", delay, "error", err)
		if !c.sleep(jittered(delay)) {
			c.dropBatch(batch, DropShutdown, nil)
			return false
		}
		delay = nextDelay(delay, c.cfg.BackoffMax)
	}
}

// deliverHalves sends the two halves of batch separately, in order, so a
// poison event ends up alone (and dropped) while the others go through.
func (c *Client[E]) deliverHalves(batch []E) bool {
	mid := len(batch) / 2
	c.cfg.Logger.Warn(c.hooks.SplitLogMsg, "events", len(batch))
	if !c.deliver(batch[:mid]) {
		c.dropBatch(batch[mid:], DropShutdown, nil)
		return false
	}
	return c.deliver(batch[mid:])
}

// dropBatch counts batch as dropped for reason, via Hooks.DropBatch, unless
// it is empty. cause, if any, is the failure that made the client give up.
func (c *Client[E]) dropBatch(batch []E, reason string, cause error) {
	if len(batch) == 0 {
		return
	}
	if reason == DropShutdown {
		c.abandoned.Add(int64(len(batch)))
	}
	c.hooks.DropBatch(batch, reason, cause)
}

// abandonQueue counts what is still queued as dropped when the sender stops.
func (c *Client[E]) abandonQueue() {
	c.mu.Lock()
	rest := c.q.pop(c.q.len())
	c.mu.Unlock()
	c.dropBatch(rest, DropShutdown, nil)
}

// noteDrop reports one dropped event via Hooks.DropSingle and, at most once
// per Config.DropLogInterval, calls Hooks.LogDropSingleSummary with how many
// were dropped since the last such call.
func (c *Client[E]) noteDrop(e E, reason string) {
	c.hooks.DropSingle(e, reason)

	c.logMu.Lock()
	c.unloggedDrp++
	now := time.Now()
	if now.Sub(c.lastDropLog) < c.cfg.DropLogInterval {
		c.logMu.Unlock()
		return
	}
	n := c.unloggedDrp
	c.unloggedDrp = 0
	c.lastDropLog = now
	c.logMu.Unlock()
	c.hooks.LogDropSingleSummary(e, reason, n)
}

// sleep waits d, returning false if the client is told to stop first.
func (c *Client[E]) sleep(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-c.ctx.Done():
		return false
	}
}

// jittered spreads d over [d/2, d] so many senders that lost the peer at the
// same moment do not retry in lockstep.
func jittered(d time.Duration) time.Duration {
	half := d / 2
	return half + rand.N(half+1)
}

// nextDelay doubles d, capped at limit, without overflowing for a huge limit.
func nextDelay(d, limit time.Duration) time.Duration {
	if d >= limit/2 {
		return limit
	}
	return d * 2
}
