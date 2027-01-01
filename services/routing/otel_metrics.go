package routing

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// OTelMeterName is the instrumentation scope of the routing metrics.
const OTelMeterName = "github.com/lon9/minerva/services/routing"

// allStates lists every State, so the per-state gauge reports 0 for a state
// with no rows instead of dropping the series.
var allStates = []State{
	StatePendingDNS, StateProvisioning, StateActive, StateDNSMisconfigured,
	StateFailed, StateExpired, StateReleased, StateDeleting,
}

type otelMetrics struct {
	verifications metric.Int64Counter
	duration      metric.Float64Histogram
}

// NewOTelMetrics creates the instruments on meter. Call it after
// observability.Init has installed the MeterProvider, and pass
// otel.Meter(OTelMeterName): the instruments bind to the provider that meter
// belongs to. It panics if an instrument cannot be created, which only happens
// on a programming error (an invalid name or option).
func NewOTelMetrics(meter metric.Meter) Metrics {
	verifications, err := meter.Int64Counter("minerva.routing.verifications",
		metric.WithDescription("Custom domain DNS verifications, by result"))
	if err != nil {
		panic(fmt.Sprintf("routing: create verifications counter: %v", err))
	}
	duration, err := meter.Float64Histogram("minerva.routing.verification.duration",
		metric.WithUnit("s"),
		metric.WithDescription("DNS lookup time of one custom domain verification"))
	if err != nil {
		panic(fmt.Sprintf("routing: create verification duration histogram: %v", err))
	}
	return &otelMetrics{verifications: verifications, duration: duration}
}

func (m *otelMetrics) Verification(ctx context.Context, result string, elapsed time.Duration) {
	m.verifications.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
	m.duration.Record(ctx, elapsed.Seconds())
}

// StateCounter counts domains per state.
type StateCounter interface {
	CountByState(ctx context.Context) (map[string]int, error)
}

// gaugeQueryTimeout bounds the count run on each metrics scrape.
const gaugeQueryTimeout = 5 * time.Second

// RegisterDomainStateGauge registers minerva.routing.domains, the number of
// custom domains per state, read from the store whenever metrics are
// collected. When the count fails nothing is reported for that collection:
// zeros would read as "no domains".
func RegisterDomainStateGauge(meter metric.Meter, counter StateCounter) error {
	_, err := meter.Int64ObservableGauge("minerva.routing.domains",
		metric.WithDescription("Custom domains by state"),
		metric.WithInt64Callback(func(ctx context.Context, o metric.Int64Observer) error {
			ctx, cancel := context.WithTimeout(ctx, gaugeQueryTimeout)
			defer cancel()
			counts, err := counter.CountByState(ctx)
			if err != nil {
				slog.WarnContext(ctx, "routing: count custom domains by state", "error", err)
				return nil
			}
			for _, s := range allStates {
				o.Observe(int64(counts[string(s)]), metric.WithAttributes(attribute.String("state", string(s))))
			}
			return nil
		}))
	if err != nil {
		return fmt.Errorf("routing: register domains gauge: %w", err)
	}
	return nil
}
