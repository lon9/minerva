package metering

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/lon9/minerva/db/meteringrepo"
)

// OTelMeterName is the instrumentation scope of the metering metrics.
const OTelMeterName = "github.com/lon9/minerva/services/metering"

// gaugeQueryTimeout bounds the collector_runs read run on each metrics scrape.
const gaugeQueryTimeout = 5 * time.Second

// RunLister is what the collection gauges read from collector_runs.
type RunLister interface {
	ListSince(ctx context.Context, since time.Time) ([]meteringrepo.CollectorRun, error)
}

// RegisterCollectionGauges registers the collection health gauges, one series per source
// (`<source>/cluster:<id>` for a per-cluster collector, `rollup:daily` for the rollup), derived
// from the last collectorStatusWindow of collector_runs whenever metrics are collected:
//
//   - minerva.metering.collection.lag: seconds since the end of the newest ok period. Left out
//     for a source with no ok period in the window, because 0 would read as "caught up".
//   - minerva.metering.collection.failed_periods: periods currently failed (capped at
//     maxFailedPeriodsShown, as in GetCollectorStatus).
//   - minerva.metering.collection.gap_periods: periods closed as a gap (data lost for good).
//
// When the read fails nothing is reported for that collection: zeros would read as healthy.
func RegisterCollectionGauges(meter metric.Meter, runs RunLister, now func() time.Time) error {
	lag, err := meter.Int64ObservableGauge("minerva.metering.collection.lag",
		metric.WithUnit("s"),
		metric.WithDescription("Seconds since the end of the newest collected period, by source"))
	if err != nil {
		return fmt.Errorf("metering: register lag gauge: %w", err)
	}
	failed, err := meter.Int64ObservableGauge("minerva.metering.collection.failed_periods",
		metric.WithDescription("Periods whose collection is currently failed in the last 7 days, by source"))
	if err != nil {
		return fmt.Errorf("metering: register failed periods gauge: %w", err)
	}
	gaps, err := meter.Int64ObservableGauge("minerva.metering.collection.gap_periods",
		metric.WithDescription("Periods closed as a gap (never collected) in the last 7 days, by source"))
	if err != nil {
		return fmt.Errorf("metering: register gap periods gauge: %w", err)
	}
	_, err = meter.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		ctx, cancel := context.WithTimeout(ctx, gaugeQueryTimeout)
		defer cancel()
		at := now().UTC()
		rows, err := runs.ListSince(ctx, at.Add(-collectorStatusWindow).Truncate(time.Hour))
		if err != nil {
			slog.WarnContext(ctx, "metering: read collector runs for metrics", "error", err)
			return nil
		}
		for _, st := range collectorStatuses(rows, at) {
			attrs := metric.WithAttributes(attribute.String("source", st.Source))
			if st.LagSeconds != nil {
				o.ObserveInt64(lag, *st.LagSeconds, attrs)
			}
			o.ObserveInt64(failed, int64(len(st.FailedPeriodStartTimes)), attrs)
			o.ObserveInt64(gaps, int64(st.GapPeriods), attrs)
		}
		return nil
	}, lag, failed, gaps)
	if err != nil {
		return fmt.Errorf("metering: register collection callback: %w", err)
	}
	return nil
}
