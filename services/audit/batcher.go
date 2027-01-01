package audit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/lon9/minerva/db/auditchrepo"
)

const (
	defaultMaxBatchEvents = 5000
	defaultMaxWait        = 50 * time.Millisecond
	defaultQueueSize      = 1024
	defaultMaxAttempts    = 5
	defaultInitialBackoff = 100 * time.Millisecond
	defaultMaxBackoff     = 2 * time.Second
	defaultAttemptTimeout = 30 * time.Second
)

var (
	// ErrOverloaded is returned by Submit when the queue is full. The handler
	// maps it to RESOURCE_EXHAUSTED so the sender backs off (6章).
	ErrOverloaded = errors.New("audit: ingest queue is full")
	// ErrClosed is returned by Submit after Close began: the writer is shutting
	// down and the sender should retry against another replica.
	ErrClosed = errors.New("audit: batcher is closed")
	// ErrCommitFailed wraps the last store error once the retries ran out (or
	// none were attempted, for a permanent error per isPermanent). Nothing
	// from the batch was acknowledged. The handler (submitStatus in server.go)
	// checks the wrapped error before deciding whether the sender should
	// resend: a transient failure maps to Unavailable, but a permanent one
	// (auditchrepo.ErrInvalidEvent / ErrDedupTokenRequired) maps to Internal so
	// the sender isolates the poison event instead of retrying it forever.
	ErrCommitFailed = errors.New("audit: could not commit the batch to ClickHouse")
)

// EventStore is the ClickHouse write path. *auditchrepo.EventRepository
// satisfies it.
type EventStore interface {
	BatchInsert(ctx context.Context, events []auditchrepo.Event, dedupToken string) error
}

// BatcherConfig tunes the group commit. Zero values take the defaults.
type BatcherConfig struct {
	// MaxBatchEvents flushes a batch as soon as it holds this many events. The
	// Phase 2 benchmark showed 100 events per insert cannot reach 10k events/s
	// while 1,000+ can (audit-log-design.md 6章), so batching is what makes the
	// throughput target reachable.
	MaxBatchEvents int
	// MaxWait is the longest a partial batch waits for more requests: the
	// latency floor every request pays for group commit.
	MaxWait time.Duration
	// QueueSize bounds the requests waiting for the flusher; beyond it Submit
	// fails fast with ErrOverloaded rather than piling up memory.
	QueueSize int
	// MaxAttempts is the number of ClickHouse insert attempts per batch.
	MaxAttempts    int
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
	// AttemptTimeout bounds one insert attempt.
	AttemptTimeout time.Duration
	// Logger receives one line per failed attempt; slog.Default when nil.
	Logger *slog.Logger
}

// pending is one Submit call waiting for its batch to commit.
type pending struct {
	events []auditchrepo.Event
	done   chan error // buffered: the flusher never blocks on a caller that left
}

// Batcher is the group commit: it gathers events from concurrent requests into
// one ClickHouse insert, retries a failed insert with the same batch and dedup
// token, and answers every request only after the insert succeeded or was
// abandoned (audit-log-design.md 6章, ADR-0048).
type Batcher struct {
	store   EventStore
	metrics Metrics
	cfg     BatcherConfig
	log     *slog.Logger

	// mu orders Submit's send against Close closing the channel.
	mu     sync.RWMutex
	closed bool
	in     chan *pending

	baseCtx    context.Context
	cancelBase context.CancelFunc
	done       chan struct{}
}

// NewBatcher starts the flusher goroutine. Call Close to stop it.
func NewBatcher(store EventStore, metrics Metrics, cfg BatcherConfig) *Batcher {
	if cfg.MaxBatchEvents <= 0 {
		cfg.MaxBatchEvents = defaultMaxBatchEvents
	}
	if cfg.MaxWait <= 0 {
		cfg.MaxWait = defaultMaxWait
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = defaultQueueSize
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = defaultMaxAttempts
	}
	if cfg.InitialBackoff <= 0 {
		cfg.InitialBackoff = defaultInitialBackoff
	}
	if cfg.MaxBackoff <= 0 {
		cfg.MaxBackoff = defaultMaxBackoff
	}
	if cfg.AttemptTimeout <= 0 {
		cfg.AttemptTimeout = defaultAttemptTimeout
	}
	if metrics == nil {
		metrics = nopMetrics{}
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	baseCtx, cancel := context.WithCancel(context.Background())
	b := &Batcher{
		store:      store,
		metrics:    metrics,
		cfg:        cfg,
		log:        logger,
		in:         make(chan *pending, cfg.QueueSize),
		baseCtx:    baseCtx,
		cancelBase: cancel,
		done:       make(chan struct{}),
	}
	go b.run()
	return b
}

// Submit queues events and blocks until the batch containing them is committed
// to ClickHouse (nil), abandoned (ErrCommitFailed), or ctx ends. A caller that
// leaves early does not cancel the commit: other requests share the batch.
func (b *Batcher) Submit(ctx context.Context, events []auditchrepo.Event) error {
	if len(events) == 0 {
		return nil
	}
	p := &pending{events: events, done: make(chan error, 1)}

	b.mu.RLock()
	if b.closed {
		b.mu.RUnlock()
		return ErrClosed
	}
	select {
	case b.in <- p:
		b.mu.RUnlock()
	default:
		b.mu.RUnlock()
		return ErrOverloaded
	}

	select {
	case err := <-p.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close stops accepting requests, commits what is already queued, and waits for
// the flusher. If ctx ends first it abandons the in-flight retries (their
// requests get ErrCommitFailed) and returns ctx's error.
func (b *Batcher) Close(ctx context.Context) error {
	b.mu.Lock()
	if !b.closed {
		b.closed = true
		close(b.in)
	}
	b.mu.Unlock()

	select {
	case <-b.done:
		b.cancelBase()
		return nil
	case <-ctx.Done():
		b.cancelBase()
		<-b.done
		return ctx.Err()
	}
}

// queued is the number of requests waiting for the flusher.
func (b *Batcher) queued() int { return len(b.in) }

func (b *Batcher) run() {
	defer close(b.done)
	for {
		first, ok := <-b.in
		if !ok {
			return
		}
		batch := []*pending{first}
		count := len(first.events)

		timer := time.NewTimer(b.cfg.MaxWait)
	collect:
		for count < b.cfg.MaxBatchEvents {
			select {
			case p, ok := <-b.in:
				if !ok {
					break collect
				}
				batch = append(batch, p)
				count += len(p.events)
			case <-timer.C:
				break collect
			}
		}
		timer.Stop()

		b.flush(batch)
	}
}

// flush inserts the batch and answers every request in it.
func (b *Batcher) flush(batch []*pending) {
	var all []auditchrepo.Event
	for _, p := range batch {
		all = append(all, p.events...)
	}
	events := uniqueByID(all)
	token := dedupToken(events)

	start := time.Now()
	err := b.insertWithRetry(events, token)
	if err != nil {
		b.metrics.BatchFailed(b.baseCtx, len(events))
		err = fmt.Errorf("%w: %v", ErrCommitFailed, err)
	} else {
		b.metrics.BatchCommitted(b.baseCtx, len(events), time.Since(start))
	}
	for _, p := range batch {
		p.done <- err
	}
}

// insertWithRetry inserts events under one dedup token, retrying the identical
// batch with backoff. Reusing the same token is what makes a retry after an
// unacknowledged-but-committed insert land once (ADR-0044 冪等性(a)).
func (b *Batcher) insertWithRetry(events []auditchrepo.Event, token string) error {
	backoff := b.cfg.InitialBackoff
	var err error
	for attempt := 1; ; attempt++ {
		ctx, cancel := context.WithTimeout(b.baseCtx, b.cfg.AttemptTimeout)
		err = b.attempt(ctx, events, token)
		cancel()
		if err == nil {
			return nil
		}
		b.log.Warn("audit-writer: batch insert failed",
			"attempt", attempt, "max_attempts", b.cfg.MaxAttempts, "events", len(events), "error", err)
		if isPermanent(err) || attempt >= b.cfg.MaxAttempts || b.baseCtx.Err() != nil {
			return err
		}
		select {
		case <-time.After(jitter(backoff)):
		case <-b.baseCtx.Done():
			return err
		}
		backoff = min(backoff*2, b.cfg.MaxBackoff)
	}
}

// attempt runs one insert. A panic in the store or driver becomes an error, so it
// is retried like any failed attempt instead of killing the flusher goroutine,
// which would leave every later Submit waiting for an answer that never comes.
func (b *Batcher) attempt(ctx context.Context, events []auditchrepo.Event, token string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("store panicked: %v", r)
		}
	}()
	return b.store.BatchInsert(ctx, events, token)
}

// isPermanent reports errors a retry cannot fix.
func isPermanent(err error) bool {
	return errors.Is(err, auditchrepo.ErrInvalidEvent) || errors.Is(err, auditchrepo.ErrDedupTokenRequired)
}

// jitter spreads retries of concurrent writers by up to +50%.
func jitter(d time.Duration) time.Duration {
	return d + rand.N(d/2+1)
}

// uniqueByID drops repeated event IDs, keeping the first. The same event can
// reach one batch through two requests (a sender resending while its first
// attempt is still queued).
func uniqueByID(events []auditchrepo.Event) []auditchrepo.Event {
	seen := make(map[string]struct{}, len(events))
	out := make([]auditchrepo.Event, 0, len(events))
	for _, e := range events {
		if _, dup := seen[e.ID]; dup {
			continue
		}
		seen[e.ID] = struct{}{}
		out = append(out, e)
	}
	return out
}

// dedupToken derives the ClickHouse insert_deduplication_token from the set of
// event IDs: the same events always give the same token, whatever order they
// arrived in. ClickHouse trusts the token, not the rows, so it must never be a
// constant or reused for a different batch (ADR-0044, ADR-0048).
func dedupToken(events []auditchrepo.Event) string {
	ids := make([]string, 0, len(events))
	for _, e := range events {
		ids = append(ids, e.ID)
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)

	h := sha256.New()
	for _, id := range ids {
		h.Write([]byte(id))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}
