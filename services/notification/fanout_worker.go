package notification

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/db/notificationrepo"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// Defaults for FanOutWorkerConfig fields left at zero.
const (
	defaultFanOutBatchSize   = 50
	defaultFanOutLease       = 2 * time.Minute
	defaultFanOutInterval    = time.Second
	defaultFanOutConcurrency = 4
	// defaultFanOutGiveUpAfter is how long recipients may stay denied. A
	// RoleBinding that is merely late arrives well within it.
	defaultFanOutGiveUpAfter = 24 * time.Hour
)

// fanOutQueue is the subset of *notificationrepo.EventRepository the worker
// needs: events stored by PublishEvents whose recipients are not resolved yet.
type fanOutQueue interface {
	ClaimFanOut(ctx context.Context, limit int, lease time.Duration) ([]notificationrepo.Event, error)
	MarkFanOutDone(ctx context.Context, eventID string) error
	MarkFanOutFailed(ctx context.Context, eventID, reason string) error
}

// FanOutWorkerConfig tunes FanOutWorker. A zero field takes its default.
type FanOutWorkerConfig struct {
	// BatchSize is how many events one claim takes.
	BatchSize int
	// Lease is how long a claimed event is held before another claim may take
	// it again - it bounds how long a crashed worker's events wait. It must
	// outlast resolving the largest Project's recipients.
	Lease time.Duration
	// Interval is the wait between claims once the queue is not full.
	Interval time.Duration
	// Concurrency bounds how many events of one batch are resolved at once.
	Concurrency int
	// GiveUpAfter is how long after it was stored an event whose recipients
	// IAM still denies is given up on.
	GiveUpAfter time.Duration
	// Metrics counts the events given up on. Nil discards them.
	Metrics Metrics
}

// FanOutWorker drains the fan-out queue: PublishEvents only stores a
// PROJECT/OPERATOR scope event and marks it pending, because resolving a large
// Project's recipients (IAM round trips plus one row per recipient) takes
// seconds and would otherwise hold the sender's call open (docs/architecture/scalability-design.md
// 5章, "大規模 Project の FanOut"). This worker resolves them afterwards.
//
// Delivery is at-least-once: an event stays pending until its fan-out
// succeeds, a failure only lets its lease run out so it is retried, and
// RecipientRepository.AddRecipients is idempotent so a retry converges. The
// exceptions, which take the event out of the queue, are a permanent failure
// (isPermanentFanOutError) and recipients still denied after GiveUpAfter
// (isOverdueFanOutError). Several
// workers (the chart runs two replicas) can run side by side - ClaimFanOut
// hands each event to one of them at a time.
type FanOutWorker struct {
	queue  fanOutQueue
	fanOut RecipientFanOut
	cfg    FanOutWorkerConfig
	logger *slog.Logger
}

// NewFanOutWorker wires a FanOutWorker. logger defaults to slog.Default().
func NewFanOutWorker(queue fanOutQueue, fanOut RecipientFanOut, cfg FanOutWorkerConfig, logger *slog.Logger) *FanOutWorker {
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = defaultFanOutBatchSize
	}
	if cfg.Lease <= 0 {
		cfg.Lease = defaultFanOutLease
	}
	if cfg.Interval <= 0 {
		cfg.Interval = defaultFanOutInterval
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = defaultFanOutConcurrency
	}
	if cfg.GiveUpAfter <= 0 {
		cfg.GiveUpAfter = defaultFanOutGiveUpAfter
	}
	if cfg.Metrics == nil {
		cfg.Metrics = nopMetrics{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &FanOutWorker{queue: queue, fanOut: fanOut, cfg: cfg, logger: logger}
}

// Run claims and processes events until ctx is cancelled (returning nil). A
// full batch means more is probably waiting, so it claims again at once;
// otherwise, and after a claim error, it waits Interval first.
func (w *FanOutWorker) Run(ctx context.Context) error {
	for {
		claimed, err := w.RunOnce(ctx)
		if err != nil && ctx.Err() == nil {
			w.logger.ErrorContext(ctx, "notification-worker: claiming events for fan-out failed", "error", err)
		}
		if err == nil && claimed >= w.cfg.BatchSize {
			if ctx.Err() != nil {
				return nil
			}
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(w.cfg.Interval):
		}
	}
}

// RunOnce claims one batch and fans each event out, at most Concurrency at a
// time. It returns how many events it claimed. An event whose fan-out fails is
// logged and left pending (not an error): its lease expires and a later claim
// retries it, while the rest of the batch is unaffected. A permanent failure is
// recorded instead and not retried.
func (w *FanOutWorker) RunOnce(ctx context.Context) (int, error) {
	events, err := w.queue.ClaimFanOut(ctx, w.cfg.BatchSize, w.cfg.Lease)
	if err != nil {
		return 0, fmt.Errorf("notification: claim events for fan-out: %w", err)
	}
	ctx = withResolutionMemo(ctx)
	var wg sync.WaitGroup
	slots := make(chan struct{}, w.cfg.Concurrency)
	for _, e := range events {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			w.process(ctx, e)
		}()
	}
	wg.Wait()
	return len(events), nil
}

func (w *FanOutWorker) process(ctx context.Context, e notificationrepo.Event) {
	if err := w.fanOut.FanOut(ctx, e.ID, protoEvent(e), e.SourceService); err != nil {
		if isPermanentFanOutError(err) || w.isOverdueFanOutError(err, e) {
			w.giveUp(ctx, e, err)
			return
		}
		w.logger.WarnContext(ctx, "notification-worker: fan-out failed, the event stays pending and is retried after its lease", "event_id", e.ID, "error", err)
		return
	}
	if err := w.queue.MarkFanOutDone(ctx, e.ID); err != nil {
		// The recipients are persisted; the event is simply fanned out again
		// after its lease (AddRecipients is idempotent).
		w.logger.WarnContext(ctx, "notification-worker: marking fan-out done failed, the event is fanned out again after its lease", "event_id", e.ID, "error", err)
	}
}

// isPermanentFanOutError reports a failure that retrying cannot fix: IAM
// refused the request itself (InvalidArgument), for example a permission key no
// service declares. Every other code can clear up on its own - PermissionDenied
// too, while a fan-out RoleBinding is not there yet - and is retried.
func isPermanentFanOutError(err error) bool {
	return status.Code(err) == codes.InvalidArgument
}

// isOverdueFanOutError reports recipients that IAM has denied for too long. A
// deleted Project, or one that never existed (clusters verify's test Project),
// is denied for ever. Only PermissionDenied counts: an outage is retried however
// long it lasts, so it loses no notification.
func (w *FanOutWorker) isOverdueFanOutError(err error, e notificationrepo.Event) bool {
	return status.Code(err) == codes.PermissionDenied && e.QueuedFor > w.cfg.GiveUpAfter
}

// giveUp records cause on the event and takes it out of the queue. If that
// fails, the event stays pending and is tried again after its lease.
func (w *FanOutWorker) giveUp(ctx context.Context, e notificationrepo.Event, cause error) {
	if err := w.queue.MarkFanOutFailed(ctx, e.ID, cause.Error()); err != nil {
		w.logger.WarnContext(ctx, "notification-worker: recording a permanent fan-out failure failed, the event is retried after its lease", "event_id", e.ID, "source_service", e.SourceService, "error", err)
		return
	}
	w.cfg.Metrics.FanOutFailed(ctx, e.SourceService)
	w.logger.ErrorContext(ctx, "notification-worker: fan-out cannot succeed, gave up on the event: nobody receives it", "event_id", e.ID, "source_service", e.SourceService, "error", cause)
}

// protoEvent rebuilds the part of the wire event FanOutService reads (scope and
// project) from a stored row.
func protoEvent(e notificationrepo.Event) *notificationv1.NotificationEvent {
	out := &notificationv1.NotificationEvent{NotificationEventId: e.ID, Scope: scopeFromName(e.Scope)}
	if e.ProjectID != nil {
		out.ProjectId = *e.ProjectID
	}
	return out
}
