package audit

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// OTelMeterName is the instrumentation scope of the ingest metrics.
const OTelMeterName = "github.com/lon9/minerva/services/audit"

// otelMetrics reports the ingest path through OpenTelemetry instruments
// (observability-design.md; audit-log-design.md 8章). Attribute values are
// closed sets: source_service is a validated service name or "unknown", and
// reason is one of the reason* constants.
type otelMetrics struct {
	accepted    metric.Int64Counter
	rejected    metric.Int64Counter
	rateLimited metric.Int64Counter
	authFailed  metric.Int64Counter
	fallback    metric.Int64Counter
	failed      metric.Int64Counter
	duration    metric.Float64Histogram
	batchSize   metric.Int64Histogram
}

// NewOTelMetrics creates the instruments on meter. Call it after
// observability.Init has installed the MeterProvider, and pass
// otel.Meter(OTelMeterName): the instruments bind to the provider that meter
// belongs to. It panics if an instrument cannot be created, which only happens
// on a programming error (an invalid name or option).
func NewOTelMetrics(meter metric.Meter) Metrics {
	counter := func(name, desc string) metric.Int64Counter {
		c, err := meter.Int64Counter(name, metric.WithDescription(desc))
		if err != nil {
			panic(fmt.Sprintf("audit: create %s counter: %v", name, err))
		}
		return c
	}
	duration, err := meter.Float64Histogram("minerva.audit.insert.duration",
		metric.WithUnit("s"),
		metric.WithDescription("ClickHouse batch insert latency, retries included"))
	if err != nil {
		panic(fmt.Sprintf("audit: create insert duration histogram: %v", err))
	}
	batchSize, err := meter.Int64Histogram("minerva.audit.insert.batch_size",
		metric.WithDescription("Events per committed ClickHouse batch"))
	if err != nil {
		panic(fmt.Sprintf("audit: create batch size histogram: %v", err))
	}
	return &otelMetrics{
		accepted:    counter("minerva.audit.ingest.events.accepted", "Events committed to ClickHouse, by source_service"),
		rejected:    counter("minerva.audit.ingest.events.rejected", "Events refused by validation, by source_service and reason"),
		rateLimited: counter("minerva.audit.ingest.events.rate_limited", "Events in requests refused by the per-source_service rate limit"),
		authFailed:  counter("minerva.audit.ingest.auth.rejected", "Ingest calls refused by the auth interceptor, by reason"),
		fallback:    counter("minerva.audit.retention.fallback", "retention_class resolutions that fell back to the default because the policy store was unreadable"),
		failed:      counter("minerva.audit.insert.failed_events", "Events in batches abandoned after the ClickHouse retries ran out"),
		duration:    duration,
		batchSize:   batchSize,
	}
}

func sourceAttr(source string) metric.MeasurementOption {
	return metric.WithAttributes(attribute.String("source_service", source))
}

func (m *otelMetrics) EventsAccepted(ctx context.Context, source string, n int) {
	m.accepted.Add(ctx, int64(n), sourceAttr(source))
}

func (m *otelMetrics) EventsRejected(ctx context.Context, source, reason string, n int) {
	m.rejected.Add(ctx, int64(n), metric.WithAttributes(
		attribute.String("source_service", source),
		attribute.String("reason", reason),
	))
}

func (m *otelMetrics) RateLimited(ctx context.Context, source string, n int) {
	m.rateLimited.Add(ctx, int64(n), sourceAttr(source))
}

func (m *otelMetrics) AuthRejected(ctx context.Context, reason string) {
	m.authFailed.Add(ctx, 1, metric.WithAttributes(attribute.String("reason", reason)))
}

func (m *otelMetrics) RetentionFallback(ctx context.Context) {
	m.fallback.Add(ctx, 1)
}

func (m *otelMetrics) BatchCommitted(ctx context.Context, events int, elapsed time.Duration) {
	m.duration.Record(ctx, elapsed.Seconds())
	m.batchSize.Record(ctx, int64(events))
}

func (m *otelMetrics) BatchFailed(ctx context.Context, events int) {
	m.failed.Add(ctx, int64(events))
}
