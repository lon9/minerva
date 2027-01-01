package platformevents

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// OTelMeterName is the instrumentation scope of the client metrics.
const OTelMeterName = "github.com/lon9/minerva/pkg/platformevents"

// otelMetrics reports the client through OpenTelemetry instruments.
type otelMetrics struct {
	meter    metric.Meter
	sent     metric.Int64Counter
	rejected metric.Int64Counter
	dropped  metric.Int64Counter
	queueLen metric.Int64ObservableGauge
}

// NewOTelMetrics creates the instruments on meter. Call it after
// observability.Init has installed the MeterProvider, and pass
// otel.Meter(OTelMeterName): the instruments bind to the provider that meter
// belongs to. It panics if an instrument cannot be created, which only
// happens on a programming error (an invalid name or option).
func NewOTelMetrics(meter metric.Meter) Metrics {
	counter := func(name, desc string) metric.Int64Counter {
		c, err := meter.Int64Counter(name, metric.WithDescription(desc))
		if err != nil {
			panic(fmt.Sprintf("platformevents: create %s counter: %v", name, err))
		}
		return c
	}
	queueLen, err := meter.Int64ObservableGauge("minerva.notification.client.queue.length",
		metric.WithDescription("Events waiting in a client's queue to be sent, by source_service"))
	if err != nil {
		panic(fmt.Sprintf("platformevents: create queue length gauge: %v", err))
	}
	return &otelMetrics{
		meter:    meter,
		queueLen: queueLen,
		sent:     counter("minerva.notification.client.events.sent", "Events notification-worker committed"),
		rejected: counter("minerva.notification.client.events.rejected", "Events notification-worker refused in validation"),
		dropped:  counter("minerva.notification.client.events.dropped", "Events lost before notification-worker answered for them, by reason"),
	}
}

func (m *otelMetrics) Sent(ctx context.Context, n int) {
	m.sent.Add(ctx, int64(n))
}

func (m *otelMetrics) Rejected(ctx context.Context, n int) {
	m.rejected.Add(ctx, int64(n))
}

func (m *otelMetrics) Dropped(ctx context.Context, reason string, n int) {
	m.dropped.Add(ctx, int64(n), metric.WithAttributes(attribute.String("reason", reason)))
}

func (m *otelMetrics) ObserveQueueLength(source string, length func() int) (unregister func()) {
	reg, err := m.meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		o.ObserveInt64(m.queueLen, int64(length()), metric.WithAttributes(attribute.String("source_service", source)))
		return nil
	}, m.queueLen)
	if err != nil {
		panic(fmt.Sprintf("platformevents: register queue length callback: %v", err))
	}
	return func() { _ = reg.Unregister() }
}
