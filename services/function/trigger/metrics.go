package trigger

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// OTelMeterName is the instrumentation scope of the dispatcher metrics.
const OTelMeterName = "github.com/lon9/minerva/services/function/trigger"

// Results reported by Metrics.Delivery. They are a closed set so they are safe
// metric attribute values. The attributes deliberately omit the Function and
// Subscription: the number of triggers is unbounded.
const (
	// ResultDelivered: the Function answered 2xx and the message was acked.
	ResultDelivered = "delivered"
	// ResultNak: the call failed (error, timeout, redirect or non-2xx) and the
	// message was nak'd for redelivery.
	ResultNak = "nak"
	// ResultAckFailed: the Function answered 2xx but the ack did not go
	// through, so the message will be delivered again after ack_wait.
	ResultAckFailed = "ack_failed"
)

// Metrics is what the Runner reports for every message it handles. The
// production implementation is OTel-backed (NewOTelMetrics); tests use a fake.
type Metrics interface {
	// Delivery records one delivery attempt: its result and how long the call
	// to the Function took.
	Delivery(ctx context.Context, result string, elapsed time.Duration)
}

// nopMetrics discards everything. It is the default when no Metrics is given.
type nopMetrics struct{}

func (nopMetrics) Delivery(context.Context, string, time.Duration) {}

type otelMetrics struct {
	deliveries metric.Int64Counter
	duration   metric.Float64Histogram
}

// NewOTelMetrics creates the instruments on meter. Call it after
// observability.Start has installed the MeterProvider, and pass
// otel.Meter(OTelMeterName). It panics if an instrument cannot be created,
// which only happens on a programming error (an invalid name or option).
func NewOTelMetrics(meter metric.Meter) Metrics {
	deliveries, err := meter.Int64Counter("minerva.function.trigger.deliveries",
		metric.WithDescription("PubSub messages delivered to Functions, by result"))
	if err != nil {
		panic(fmt.Sprintf("trigger: create deliveries counter: %v", err))
	}
	duration, err := meter.Float64Histogram("minerva.function.trigger.delivery.duration",
		metric.WithUnit("s"),
		metric.WithDescription("Time the Function took to answer one delivery"))
	if err != nil {
		panic(fmt.Sprintf("trigger: create delivery duration histogram: %v", err))
	}
	return &otelMetrics{deliveries: deliveries, duration: duration}
}

func (m *otelMetrics) Delivery(ctx context.Context, result string, elapsed time.Duration) {
	m.deliveries.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
	m.duration.Record(ctx, elapsed.Seconds())
}
