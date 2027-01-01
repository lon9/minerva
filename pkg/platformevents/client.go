package platformevents

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/lon9/minerva/pkg/asyncbatch"
)

// Recorder is what a service depends on to publish events, so its tests can
// substitute a fake and so a publishing failure can never reach its logic.
type Recorder interface {
	Record(ctx context.Context, e Event)
}

// Discard is the Recorder a service uses when notifications are not
// configured: it drops every event without queueing or counting it.
var Discard Recorder = discardRecorder{}

type discardRecorder struct{}

func (discardRecorder) Record(context.Context, Event) {}

// ErrClosed is returned by Flush once the client has shut down.
var ErrClosed = errors.New("platformevents: client is shut down")

const (
	defaultQueueSize      = 10000
	defaultBatchSize      = 500
	defaultFlushInterval  = time.Second
	defaultRequestTimeout = 10 * time.Second
	defaultBackoffInitial = 200 * time.Millisecond
	defaultBackoffMax     = 30 * time.Second

	// maxBatchSize is the worker's cap on events per PublishEvents call. A
	// larger batch would be refused outright, so the client never builds one.
	maxBatchSize = 1000

	// maxBatchBytes bounds one request's estimated size, well under gRPC's
	// 4 MiB default message limit.
	maxBatchBytes = asyncbatch.MaxBatchBytes
	// maxEventBytes is the most one event may weigh, so an oversized event
	// cannot break the request for every event batched with it.
	maxEventBytes = 32 << 10
	// poisonThreshold is how many times in a row a batch may fail in a way
	// that might be the batch's own fault (suspectError) before it is split
	// to isolate the culprit.
	poisonThreshold = asyncbatch.PoisonThreshold
	// maxLoggedIDs bounds the event IDs listed in one log line.
	maxLoggedIDs = asyncbatch.MaxLoggedIDs

	// dropLogInterval throttles the "events dropped" log line.
	dropLogInterval = asyncbatch.DropLogInterval
)

// Config configures a Client. Zero values take the defaults noted per field.
type Config struct {
	// SourceService is the sender's name (for example "project"). Required.
	// It must match the identity notification-worker authenticates the
	// connection as.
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
	if c.Metrics == nil {
		c.Metrics = nopMetrics{}
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	return c
}

// Client queues notification events and sends them to notification-worker in
// the background. It is safe for concurrent use. The queueing, batching,
// retry and shutdown machinery live in pkg/asyncbatch, shared with
// pkg/auditlog (docs/todo/refactor-plan-todo.md Phase D); this package supplies
// notification-worker's own Event shape and its (simpler, no per-outcome
// priority) metrics accounting.
type Client struct {
	engine *asyncbatch.Client[Event]
	tr     transport

	unregisterGauge func()
}

var _ Recorder = (*Client)(nil)

func newClient(tr transport, cfg Config) (*Client, error) {
	if cfg.SourceService == "" {
		return nil, errors.New("platformevents: Config.SourceService is required")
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
		FIFO:            true,
		Logger:          cfg.Logger,
		ClosedErr:       ErrClosed,
	}, hooks(cfg))
	unregister := cfg.Metrics.ObserveQueueLength(cfg.SourceService, engine.QueueLen)
	return &Client{engine: engine, tr: tr, unregisterGauge: unregister}, nil
}

// hooks builds the asyncbatch.Hooks that let the shared engine send Events
// without knowing what an Event is. Unlike auditlog's, IsPriority always
// returns false: design doc 3.2節 rules out an outcome-based drop priority for
// notifications ("outcome優先度のような区別は不要"), so Config.FIFO above
// makes the queue a plain FIFO where any event may evict the oldest.
func hooks(cfg Config) asyncbatch.Hooks[Event] {
	return asyncbatch.Hooks[Event]{
		ApproxSize: Event.approxSize,
		IsPriority: func(Event) bool { return false },

		DropSingle: func(_ Event, reason string) {
			cfg.Metrics.Dropped(context.Background(), reason, 1)
		},
		LogDropSingleSummary: func(_ Event, reason string, n int) {
			cfg.Logger.Warn("notification events dropped", "events_since_last_log", n, "reason", reason)
		},

		DropBatch: func(batch []Event, reason string, cause error) {
			var loggedIDs []string
			for _, e := range batch {
				if len(loggedIDs) < maxLoggedIDs {
					loggedIDs = append(loggedIDs, e.ID)
				}
			}
			cfg.Metrics.Dropped(context.Background(), reason, len(batch))
			level := slog.LevelWarn
			if reason == DropRefused {
				level = slog.LevelError
			}
			cfg.Logger.Log(context.Background(), level, "notification events dropped", "reason", reason, "events", len(batch), "event_ids", loggedIDs, "error", cause)
		},

		Settled: func(batch []Event, results []asyncbatch.Result) {
			ctx := context.Background()
			sent := 0
			rejected := 0
			var rejectedIDs []string
			firstReason := ""
			for i, r := range results {
				if r.Accepted {
					sent++
					continue
				}
				rejected++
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
			if rejected > 0 {
				cfg.Metrics.Rejected(ctx, rejected)
				cfg.Logger.Warn("notification-worker rejected events", "rejected", rejected, "event_ids", rejectedIDs, "first_reason", firstReason)
			}
		},

		AnswerMismatchErr: func(got, want int) error {
			return fmt.Errorf("worker answered for %d of %d events", got, want)
		},
		RetryLogMsg: "sending notification events failed; will retry",
		SplitLogMsg: "splitting a notification batch that keeps failing",
	}
}

// Record queues e for sending and returns at once. It never blocks on the
// worker and reports no error: a full queue sheds the oldest queued event and
// counts it. ctx is not otherwise consulted; its cancellation does not stop
// the event from being recorded.
func (c *Client) Record(ctx context.Context, e Event) {
	_ = ctx
	e = e.sanitized()
	if e.ID == "" {
		e.ID = ulid.Make().String()
	}
	if e.OccurredAt.IsZero() {
		e.OccurredAt = time.Now()
	}
	c.engine.Enqueue(e)
}

// QueueLen is the number of events waiting to be sent, not counting a batch
// that is in flight.
func (c *Client) QueueLen() int { return c.engine.QueueLen() }

// Flush returns once notification-worker has answered for every event
// recorded before the call. While the worker is unreachable it keeps
// retrying until ctx ends, then returns ctx's error; the events stay queued
// and the sender keeps trying. It returns ErrClosed if the client has shut
// down.
func (c *Client) Flush(ctx context.Context) error { return c.engine.Flush(ctx) }

// Shutdown stops accepting events, sends what is queued and closes the
// connection. If ctx ends first (the worker is unreachable), it abandons the
// events still unsent, counts them as dropped and returns ctx's error.
func (c *Client) Shutdown(ctx context.Context) error {
	return c.engine.Shutdown(ctx, c.unregisterGauge)
}
