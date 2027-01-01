package notification

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// OTelMeterName is the instrumentation scope of the ingest metrics.
const OTelMeterName = "github.com/lon9/minerva/services/notification"

// otelMetrics reports the ingest path through OpenTelemetry instruments.
type otelMetrics struct {
	accepted     metric.Int64Counter
	rejected     metric.Int64Counter
	authRejected metric.Int64Counter
	iamAdminCall metric.Int64Counter
	fanOutFailed metric.Int64Counter
}

// NewOTelMetrics creates the instruments on meter. Call it after
// observability.Init has installed the MeterProvider, and pass
// otel.Meter(OTelMeterName): the instruments bind to the provider that meter
// belongs to. It panics if an instrument cannot be created, which only
// happens on a programming error.
func NewOTelMetrics(meter metric.Meter) Metrics {
	counter := func(name, desc string) metric.Int64Counter {
		c, err := meter.Int64Counter(name, metric.WithDescription(desc))
		if err != nil {
			panic(fmt.Sprintf("notification: create %s counter: %v", name, err))
		}
		return c
	}
	return &otelMetrics{
		accepted:     counter("minerva.notification.ingest.events.accepted", "Events notification-worker committed, by source_service"),
		rejected:     counter("minerva.notification.ingest.events.rejected", "Events notification-worker refused in validation, by source_service and reason"),
		authRejected: counter("minerva.notification.ingest.auth.rejected", "Ingest calls refused by the auth interceptor, by reason"),
		iamAdminCall: counter("minerva.notification.fanout.iam_admin.calls", "Calls to IamAdminService during PROJECT-scope fan-out, by rpc"),
		fanOutFailed: counter("minerva.notification.fanout.failed", "Events the fan-out worker gave up on after a permanent error, by source_service"),
	}
}

func (m *otelMetrics) EventsAccepted(ctx context.Context, source string, n int) {
	m.accepted.Add(ctx, int64(n), metric.WithAttributes(attribute.String("source_service", source)))
}

func (m *otelMetrics) EventsRejected(ctx context.Context, source, reason string, n int) {
	m.rejected.Add(ctx, int64(n), metric.WithAttributes(
		attribute.String("source_service", source),
		attribute.String("reason", reason),
	))
}

func (m *otelMetrics) AuthRejected(ctx context.Context, reason string) {
	m.authRejected.Add(ctx, 1, metric.WithAttributes(attribute.String("reason", reason)))
}

func (m *otelMetrics) IAMAdminCall(ctx context.Context, rpc string) {
	m.iamAdminCall.Add(ctx, 1, metric.WithAttributes(attribute.String("rpc", rpc)))
}

func (m *otelMetrics) FanOutFailed(ctx context.Context, source string) {
	m.fanOutFailed.Add(ctx, 1, metric.WithAttributes(attribute.String("source_service", source)))
}
