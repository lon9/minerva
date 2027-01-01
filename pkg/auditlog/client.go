// Package auditlog is the sending side of the Audit Log Service
// (audit-log-design.md 6章, ADR-0048). A service records audit events with
// Client.Record; the client buffers them in a bounded in-process queue and a
// background goroutine sends them in batches to audit-writer, resending each
// batch with exponential backoff until the writer answers for it. The queue,
// batching, retry and shutdown machinery live in pkg/asyncbatch, shared with
// pkg/platformevents (docs/todo/refactor-plan-todo.md Phase D); this package
// supplies audit-writer's own Event shape, its per-Outcome drop/reject
// accounting, and the trace ID pkg/asyncbatch has no reason to know about.
//
// Record never blocks on the writer and never fails the caller: a denied or
// failed operation is audited independently of whether the business
// transaction committed. The price is an accepted loss window (queue overflow,
// a crash with events queued, an outage longer than the queue can absorb),
// which is counted in the drop metrics rather than hidden.
package auditlog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/oklog/ulid/v2"
	"go.opentelemetry.io/otel/trace"

	"github.com/lon9/minerva/pkg/asyncbatch"
)

// Recorder is what a service depends on to record events, so its tests can
// substitute a fake and so a recording failure can never reach its logic.
type Recorder interface {
	Record(ctx context.Context, e Event)
}

// Discard is the Recorder a service uses when audit is not configured: it drops
// every event without queueing or counting it.
var Discard Recorder = discardRecorder{}

type discardRecorder struct{}

func (discardRecorder) Record(context.Context, Event) {}

// ErrClosed is returned by Flush once the client has shut down.
var ErrClosed = errors.New("auditlog: client is shut down")

const (
	defaultQueueSize      = 10000
	defaultBatchSize      = 500
	defaultFlushInterval  = time.Second
	defaultRequestTimeout = 10 * time.Second
	defaultBackoffInitial = 200 * time.Millisecond
	defaultBackoffMax     = 30 * time.Second

	// maxBatchSize is the writer's cap on events per RecordEvents call
	// (services/audit DefaultMaxEventsPerRequest). A larger batch would be refused
	// outright, so the client never builds one.
	maxBatchSize = 1000

	// maxBatchBytes bounds one request's estimated size, well under gRPC's 4 MiB
	// default message limit. A batch of 1000 events with 16 KiB of metadata each
	// (all valid for the writer) would otherwise be refused as too large, forever.
	maxBatchBytes = asyncbatch.MaxBatchBytes
	// maxEventBytes is the most one event may weigh. The writer rejects metadata
	// over 16 KiB anyway; dropping a huge event here keeps it from breaking the
	// request for every event batched with it.
	maxEventBytes = 128 << 10
	// poisonThreshold is how many times in a row a batch may fail in a way that
	// might be the batch's own fault (suspectError) before it is split to isolate
	// the culprit.
	poisonThreshold = asyncbatch.PoisonThreshold
	// maxLoggedIDs bounds the event IDs listed in one log line.
	maxLoggedIDs = asyncbatch.MaxLoggedIDs

	// dropLogInterval throttles the "events dropped" log line: a flood of denied
	// events during an outage must not become a flood of log lines.
	dropLogInterval = asyncbatch.DropLogInterval
)

// Config configures a Client. Zero values take the defaults noted per field.
type Config struct {
	// SourceService is the sender's name (for example "iam-admin"). Required. It
	// must match the identity the writer authenticates the connection as.
	SourceService string
	// QueueSize bounds the events held in memory while waiting to be sent
	// (default 10000). One more batch can be in flight while the queue is full.
	QueueSize int
	// BatchSize is the most events sent in one call (default 500, at most 1000).
	BatchSize int
	// FlushInterval is how long a partial batch waits before it is sent
	// (default 1s).
	FlushInterval time.Duration
	// RequestTimeout bounds one send attempt (default 10s).
	RequestTimeout time.Duration
	// BackoffInitial and BackoffMax bound the wait between resends of a batch
	// (defaults 200ms and 30s). The wait doubles each attempt and is jittered.
	BackoffInitial time.Duration
	BackoffMax     time.Duration
	// DeniedWindow folds repeated denied events (same scope, actor and action)
	// into the first one within this window (default 1 minute; negative
	// disables). Suppressed events are counted as dropped with DropAggregated.
	DeniedWindow time.Duration
	// MaxDeniedKeys bounds the distinct (scope, actor, action) windows tracked
	// at once (default 10000). Beyond it, denied events pass through unfolded.
	MaxDeniedKeys int
	// Metrics receives the client's counters (default: discarded).
	Metrics Metrics
	// Logger receives rejections, drops and send failures (default slog.Default).
	Logger *slog.Logger
}

func (c Config) withDefaults() Config {
	if c.QueueSize <= 0 {
		c.QueueSize = defaultQueueSize
	}
	if c.BatchSize <= 0 {
		c.BatchSize = defaultBatchSize
	}
	// A batch larger than the queue could never fill, so nothing would go out
	// before the flush interval.
	c.BatchSize = min(c.BatchSize, maxBatchSize, c.QueueSize)
	if c.FlushInterval <= 0 {
		c.FlushInterval = defaultFlushInterval
	}
	if c.RequestTimeout <= 0 {
		c.RequestTimeout = defaultRequestTimeout
	}
	if c.BackoffInitial <= 0 {
		c.BackoffInitial = defaultBackoffInitial
	}
	if c.BackoffMax < c.BackoffInitial {
		c.BackoffMax = max(defaultBackoffMax, c.BackoffInitial)
	}
	if c.DeniedWindow == 0 {
		c.DeniedWindow = defaultDeniedWindow
	}
	if c.Metrics == nil {
		c.Metrics = nopMetrics{}
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	return c
}

// Client queues audit events and sends them to audit-writer in the background.
// It is safe for concurrent use.
type Client struct {
	engine *asyncbatch.Client[Event]
	tr     transport
	denied *deniedLimiter
	cfg    Config

	unregisterGauge func()
}

var _ Recorder = (*Client)(nil)

func newClient(tr transport, cfg Config) (*Client, error) {
	if cfg.SourceService == "" {
		return nil, errors.New("auditlog: Config.SourceService is required")
	}
	cfg = cfg.withDefaults()
	engine := asyncbatch.New[Event](tr, asyncbatch.Config{
		QueueSize:       cfg.QueueSize,
		BatchSize:       cfg.BatchSize,
		FlushInterval:   cfg.FlushInterval,
		RequestTimeout:  cfg.RequestTimeout,
		BackoffInitial:  cfg.BackoffInitial,
		BackoffMax:      cfg.BackoffMax,
		MaxEventBytes:   maxEventBytes,
		MaxBatchBytes:   maxBatchBytes,
		PoisonThreshold: poisonThreshold,
		DropLogInterval: dropLogInterval,
		Logger:          cfg.Logger,
		ClosedErr:       ErrClosed,
	}, hooks(cfg))
	unregister := cfg.Metrics.ObserveQueueLength(cfg.SourceService, engine.QueueLen)
	denied := newDeniedLimiter(cfg.DeniedWindow, cfg.MaxDeniedKeys, time.Now)
	return &Client{engine: engine, tr: tr, denied: denied, cfg: cfg, unregisterGauge: unregister}, nil
}

// hooks builds the asyncbatch.Hooks that let the shared engine send Events
// without knowing what an Event or an Outcome is.
func hooks(cfg Config) asyncbatch.Hooks[Event] {
	return asyncbatch.Hooks[Event]{
		ApproxSize: Event.approxSize,
		IsPriority: func(e Event) bool { return isPriority(e.Outcome) },

		DropSingle: func(e Event, reason string) {
			cfg.Metrics.Dropped(context.Background(), e.Outcome, reason, 1)
		},
		LogDropSingleSummary: func(e Event, reason string, n int) {
			cfg.Logger.Warn("audit events dropped", "events_since_last_log", n, "reason", reason, "outcome", string(e.Outcome))
		},

		DropBatch: func(batch []Event, reason string, cause error) {
			counts := map[Outcome]int{}
			var loggedIDs []string
			for _, e := range batch {
				counts[e.Outcome]++
				if len(loggedIDs) < maxLoggedIDs {
					loggedIDs = append(loggedIDs, e.ID)
				}
			}
			for outcome, n := range counts {
				cfg.Metrics.Dropped(context.Background(), outcome, reason, n)
			}
			level := slog.LevelWarn
			if reason == DropRefused {
				level = slog.LevelError
			}
			cfg.Logger.Log(context.Background(), level, "audit events dropped", "reason", reason, "events", len(batch), "event_ids", loggedIDs, "error", cause)
		},

		Settled: func(batch []Event, results []asyncbatch.Result) {
			ctx := context.Background()
			sent := 0
			rejected := map[Outcome]int{}
			var rejectedIDs []string
			firstReason := ""
			for i, r := range results {
				if r.Accepted {
					sent++
					continue
				}
				rejected[batch[i].Outcome]++
				if len(rejectedIDs) < maxLoggedIDs {
					rejectedIDs = append(rejectedIDs, batch[i].ID)
				}
				if firstReason == "" {
					firstReason = r.Reason
				}
			}
			if sent > 0 {
				cfg.Metrics.Sent(ctx, sent)
			}
			total := 0
			for outcome, n := range rejected {
				cfg.Metrics.Rejected(ctx, outcome, n)
				total += n
			}
			if total > 0 {
				cfg.Logger.Warn("audit-writer rejected events", "rejected", total, "event_ids", rejectedIDs, "first_reason", firstReason)
			}
		},

		AnswerMismatchErr: func(got, want int) error {
			return fmt.Errorf("writer answered for %d of %d events", got, want)
		},
		RetryLogMsg: "sending audit events failed; will retry",
		SplitLogMsg: "splitting an audit batch that keeps failing",
	}
}

// isPriority reports whether an event with this outcome belongs in the
// queue's non-sheddable lane: denied and error events survive a full queue
// before success does (audit-log-design.md 6章). An unknown or empty outcome
// (a caller bug) is treated like success, so it can never displace a real
// denied or error event.
func isPriority(o Outcome) bool { return o == OutcomeDenied || o == OutcomeError }

// Record queues e for sending and returns at once. It never blocks on the
// writer and reports no error: a full queue sheds an event (a success before a
// denied or error event) and counts it. ctx is read only for the trace ID; its
// cancellation does not stop the event from being recorded, because an
// operation that was denied or failed must be audited whatever became of its
// request.
func (c *Client) Record(ctx context.Context, e Event) {
	e = e.sanitized()
	if !c.denied.allow(e) {
		c.cfg.Metrics.Dropped(context.Background(), e.Outcome, DropAggregated, 1)
		return
	}
	if e.ID == "" {
		e.ID = ulid.Make().String()
	}
	if e.OccurredAt.IsZero() {
		e.OccurredAt = time.Now()
	}
	if sc := trace.SpanContextFromContext(ctx); e.TraceID == "" && sc.HasTraceID() {
		e.TraceID = sc.TraceID().String()
	}
	c.engine.Enqueue(e)
}

// QueueLen is the number of events waiting to be sent, not counting a batch
// that is in flight.
func (c *Client) QueueLen() int { return c.engine.QueueLen() }

// Flush returns once the writer has answered for every event recorded before
// the call (events recorded meanwhile need not have been sent). While the writer
// is unreachable it keeps retrying until ctx ends, then returns ctx's error; the
// events stay queued and the sender keeps trying. It returns ErrClosed if the
// client has shut down.
func (c *Client) Flush(ctx context.Context) error { return c.engine.Flush(ctx) }

// Shutdown stops accepting events, sends what is queued and closes the
// connection. If ctx ends first (the writer is unreachable), it abandons the
// events still unsent, counts them as dropped and returns ctx's error.
//
// The first call owns the shutdown: only it may cut the drain short, and only
// when its own ctx ends. A later call (a deferred cleanup racing a signal
// handler) just waits for the first to finish, or for its own ctx.
func (c *Client) Shutdown(ctx context.Context) error {
	return c.engine.Shutdown(ctx, c.unregisterGauge)
}
