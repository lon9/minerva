package application

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// OrphanGauge exports the latest counts as paas_orphan_resources{kind}. It
// holds the last successful report only; a failed run leaves it untouched.
type OrphanGauge struct {
	mu     sync.RWMutex
	counts OrphanCounts
}

// NewOrphanGauge registers the gauge on meter. Nothing is exported until the
// first successful Set.
func NewOrphanGauge(meter metric.Meter) (*OrphanGauge, error) {
	g := &OrphanGauge{}
	_, err := meter.Int64ObservableGauge("paas_orphan_resources",
		metric.WithDescription("CRDs whose Project or Environment is missing from Project Service, by kind"),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			g.mu.RLock()
			defer g.mu.RUnlock()
			for kind, n := range g.counts {
				o.Observe(int64(n), metric.WithAttributes(attribute.String("kind", kind)))
			}
			return nil
		}))
	if err != nil {
		return nil, fmt.Errorf("application: register orphan gauge: %w", err)
	}
	return g, nil
}

func (g *OrphanGauge) Set(counts OrphanCounts) {
	copied := make(OrphanCounts, len(counts))
	maps.Copy(copied, counts)
	g.mu.Lock()
	g.counts = copied
	g.mu.Unlock()
}

// RunOrphanReport reports once immediately and then every interval until ctx
// ends. Counts above zero are logged as a warning, the operator-facing report.
func RunOrphanReport(ctx context.Context, reporter *OrphanReporter, gauge *OrphanGauge, interval time.Duration, logger *slog.Logger) {
	run := func() {
		// A hung Project Service or API server must not block later ticks.
		runCtx, cancel := context.WithTimeout(ctx, min(interval, orphanReportTimeout))
		defer cancel()
		counts, err := reporter.Report(runCtx)
		if err != nil {
			if ctx.Err() == nil {
				logger.ErrorContext(ctx, "application: orphan report failed; metric left at previous value", "error", err)
			}
			return
		}
		gauge.Set(counts)
		for _, kind := range orphanKinds {
			if counts[kind] > 0 {
				logger.WarnContext(ctx, "application: orphaned resources found (not deleted automatically)", "kind", kind, "count", counts[kind])
			}
		}
	}
	run()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}
