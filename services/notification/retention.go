package notification

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

const (
	// DefaultEventRetention is how long a notification is kept (CF-37).
	DefaultEventRetention = 90 * 24 * time.Hour

	pruneBatchSize = 1000
	pruneEvery     = time.Hour
)

// expiredEvents is the subset of *notificationrepo.EventRepository the pruner needs.
type expiredEvents interface {
	DeleteStoredBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error)
}

// EventPruner deletes notifications older than the retention, read or not.
// Several replicas can run it: each batch is one statement.
type EventPruner struct {
	events    expiredEvents
	retention time.Duration
	logger    *slog.Logger
	now       func() time.Time
}

// NewEventPruner wires an EventPruner. logger may be nil.
func NewEventPruner(events expiredEvents, retention time.Duration, logger *slog.Logger) *EventPruner {
	if events == nil || retention <= 0 {
		panic("notification: NewEventPruner requires a store and a positive retention")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &EventPruner{events: events, retention: retention, logger: logger, now: time.Now}
}

// PruneOnce deletes every expired notification, a batch at a time, and returns
// how many it removed.
func (p *EventPruner) PruneOnce(ctx context.Context) (int64, error) {
	cutoff := p.now().Add(-p.retention)
	var total int64
	for {
		n, err := p.events.DeleteStoredBefore(ctx, cutoff, pruneBatchSize)
		if err != nil {
			return total, fmt.Errorf("notification: prune events: %w", err)
		}
		total += n
		if n < pruneBatchSize {
			return total, nil
		}
	}
}

// Run prunes now and then every hour until ctx is cancelled (returning nil).
// A failure is logged and retried on the next tick.
func (p *EventPruner) Run(ctx context.Context) error {
	ticker := time.NewTicker(pruneEvery)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if _, err := p.PruneOnce(ctx); err != nil && ctx.Err() == nil {
			p.logger.WarnContext(ctx, "notification-worker: deleting expired notifications failed", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	return nil
}
