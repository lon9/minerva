package pubsub

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// OTelMeterName is the instrumentation scope of the pubsub metrics.
const OTelMeterName = "github.com/lon9/minerva/services/pubsub"

type otelMetrics struct {
	convergences metric.Int64Counter
	duration     metric.Float64Histogram
	drift        metric.Int64Counter
}

// NewOTelMetrics creates the instruments on meter. Call it after
// observability.Init has installed the MeterProvider, and pass
// otel.Meter(OTelMeterName): the instruments bind to the provider that meter
// belongs to. It panics if an instrument cannot be created, which only happens
// on a programming error (an invalid name or option).
func NewOTelMetrics(meter metric.Meter) Metrics {
	convergences, err := meter.Int64Counter("minerva.pubsub.convergences",
		metric.WithDescription("Convergence attempts of accounts, topics and subscriptions, by kind and result"))
	if err != nil {
		panic(fmt.Sprintf("pubsub: create convergences counter: %v", err))
	}
	duration, err := meter.Float64Histogram("minerva.pubsub.convergence.duration",
		metric.WithUnit("s"),
		metric.WithDescription("Time of one convergence attempt, by kind"))
	if err != nil {
		panic(fmt.Sprintf("pubsub: create convergence duration histogram: %v", err))
	}
	drift, err := meter.Int64Counter("minerva.pubsub.drift",
		metric.WithDescription("Active topics and subscriptions repaired in NATS after drifting, by kind"))
	if err != nil {
		panic(fmt.Sprintf("pubsub: create drift counter: %v", err))
	}
	return &otelMetrics{convergences: convergences, duration: duration, drift: drift}
}

func (m *otelMetrics) Convergence(ctx context.Context, kind, result string, elapsed time.Duration) {
	m.convergences.Add(ctx, 1, metric.WithAttributes(
		attribute.String("kind", kind), attribute.String("result", result)))
	m.duration.Record(ctx, elapsed.Seconds(), metric.WithAttributes(attribute.String("kind", kind)))
}

func (m *otelMetrics) Drift(ctx context.Context, kind string) {
	m.drift.Add(ctx, 1, metric.WithAttributes(attribute.String("kind", kind)))
}

// StateCounter counts the live rows of one kind per state. The repositories
// implement it.
type StateCounter interface {
	CountByState(ctx context.Context) (map[string]int, error)
}

// StateCountSources are the row sources behind the state gauge.
type StateCountSources struct {
	Account      StateCounter
	Topic        StateCounter
	Subscription StateCounter
}

// RegisterStateGauge registers the minerva.pubsub.rows gauge: live rows by kind
// and state, read from Postgres on every collection. A state with no rows is
// not reported, so read a missing series as zero. A source that fails is
// skipped for that collection (the other kinds still report).
func RegisterStateGauge(meter metric.Meter, src StateCountSources) error {
	_, err := meter.Int64ObservableGauge("minerva.pubsub.rows",
		metric.WithDescription("Live accounts, topics and subscriptions by kind and state"),
		metric.WithInt64Callback(func(ctx context.Context, o metric.Int64Observer) error {
			for kind, counter := range map[string]StateCounter{
				"account": src.Account, "topic": src.Topic, "subscription": src.Subscription,
			} {
				counts, err := counter.CountByState(ctx)
				if err != nil {
					slog.WarnContext(ctx, "pubsub: count rows by state for the state gauge", "kind", kind, "error", err)
					continue
				}
				for state, n := range counts {
					o.Observe(int64(n), metric.WithAttributes(
						attribute.String("kind", kind), attribute.String("state", state)))
				}
			}
			return nil
		}))
	if err != nil {
		return fmt.Errorf("pubsub: register state gauge: %w", err)
	}
	return nil
}

// RegisterCapacityGauge registers minerva.pubsub.nats.storage.reserved_ratio:
// per Tenant NATS server, the share of its JetStream file-storage budget that
// is already set aside (ServerStorage; reserved is not used: it is what decides
// whether the next Topic's Stream or Project's Account can be placed). It reads the cluster on every
// collection; a failure skips that collection, and a server that reports no
// budget is skipped. Alert well before 1.0 (docs/todo/scalability-implementation-todo.md 5): at
// 1.0 new Topics fail with "insufficient storage".
func RegisterCapacityGauge(meter metric.Meter, src CapacitySource) error {
	_, err := meter.Float64ObservableGauge("minerva.pubsub.nats.storage.reserved_ratio",
		metric.WithDescription("Share of each Tenant NATS server's JetStream storage budget that is reserved"),
		metric.WithFloat64Callback(func(ctx context.Context, o metric.Float64Observer) error {
			servers, err := src.StorageCapacity(ctx)
			if err != nil {
				slog.WarnContext(ctx, "pubsub: read nats storage capacity for the capacity gauge", "error", err)
				return nil
			}
			for _, s := range servers {
				if s.MaxBytes == 0 {
					continue
				}
				o.Observe(float64(s.ReservedBytes)/float64(s.MaxBytes), metric.WithAttributes(attribute.String("server", s.Server)))
			}
			return nil
		}))
	if err != nil {
		return fmt.Errorf("pubsub: register capacity gauge: %w", err)
	}
	return nil
}
