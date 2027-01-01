package metering

import (
	"context"
	"log/slog"
	"sort"
	"time"
)

// DefaultMinRetention is the shortest Prometheus retention Metering accepts:
// the late window plus a few days of outage to backfill from (Phase 0 M6).
const DefaultMinRetention = 3 * 24 * time.Hour

// RetentionObserver is told the Prometheus retention of each cluster a source
// reported with an answer.
type RetentionObserver interface {
	Observe(ctx context.Context, source string, retentions map[string]time.Duration) []string
}

// RetentionWarner logs a warning for every cluster whose retention is below
// the minimum. Collection runs hourly, so the warning repeats hourly until the
// retention is raised.
type RetentionWarner struct {
	min    time.Duration
	logger *slog.Logger
}

var _ RetentionObserver = (*RetentionWarner)(nil)

// NewRetentionWarner warns below min (zero means DefaultMinRetention).
func NewRetentionWarner(min time.Duration, logger *slog.Logger) *RetentionWarner {
	if min <= 0 {
		min = DefaultMinRetention
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &RetentionWarner{min: min, logger: logger}
}

// Observe warns about the clusters below the minimum and returns their ids in
// order.
func (w *RetentionWarner) Observe(ctx context.Context, source string, retentions map[string]time.Duration) []string {
	var short []string
	for cluster, retention := range retentions {
		if retention < w.min {
			short = append(short, cluster)
		}
	}
	sort.Strings(short)
	for _, cluster := range short {
		w.logger.WarnContext(ctx, "metering: prometheus retention is shorter than the minimum; usage lost during an outage cannot be backfilled",
			"source", source, "cluster", cluster, "retention", retentions[cluster].String(), "minimum", w.min.String())
	}
	return short
}
