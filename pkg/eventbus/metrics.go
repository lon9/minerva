package eventbus

import (
	"context"
	"fmt"

	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// OTelMeterName is the instrumentation scope of the consumer metrics. Pass
// otel.Meter(OTelMeterName) to WithMeter after observability.Init has
// installed the MeterProvider.
const OTelMeterName = "github.com/lon9/minerva/pkg/eventbus"

// consumerGauges are the per-consumer instruments of a Bus. IAM decides
// authorization from events (ADR-0090), so a stalled or lagging consumer
// leaves stale permissions in place; these gauges are what an alert watches.
type consumerGauges struct {
	meter       metric.Meter
	pending     metric.Int64ObservableGauge
	ackPending  metric.Int64ObservableGauge
	redelivered metric.Int64ObservableGauge
	lastAck     metric.Int64ObservableGauge
}

func newConsumerGauges(meter metric.Meter) (*consumerGauges, error) {
	gauge := func(name, desc string, opts ...metric.Int64ObservableGaugeOption) (metric.Int64ObservableGauge, error) {
		g, err := meter.Int64ObservableGauge(name, append(opts, metric.WithDescription(desc))...)
		if err != nil {
			return nil, fmt.Errorf("eventbus: create %s gauge: %w", name, err)
		}
		return g, nil
	}
	pending, err := gauge("minerva.eventbus.consumer.pending",
		"Messages in the stream the consumer has not been delivered yet")
	if err != nil {
		return nil, err
	}
	ackPending, err := gauge("minerva.eventbus.consumer.ack_pending",
		"Messages delivered to the consumer and not yet acknowledged")
	if err != nil {
		return nil, err
	}
	redelivered, err := gauge("minerva.eventbus.consumer.redelivered",
		"Messages the consumer has been redelivered after a failed handler or an ack timeout")
	if err != nil {
		return nil, err
	}
	lastAck, err := gauge("minerva.eventbus.consumer.last_ack_timestamp",
		"Unix time of the last acknowledgement; absent until the consumer has acknowledged a message",
		metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	return &consumerGauges{meter: meter, pending: pending, ackPending: ackPending, redelivered: redelivered, lastAck: lastAck}, nil
}

// observe reports the consumer's state on every collection until the returned
// unregister is called. A failed Info lookup reports nothing, so the series
// goes absent and an alert on absence fires; a stale zero would hide the stall.
func (g *consumerGauges) observe(stream, durable string, consumer jetstream.Consumer) (unregister func(), err error) {
	attrs := metric.WithAttributes(attribute.String("stream", stream), attribute.String("consumer", durable))
	reg, err := g.meter.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		infoCtx, cancel := context.WithTimeout(ctx, defaultRequestTimeout)
		defer cancel()
		info, err := consumer.Info(infoCtx)
		if err != nil {
			return nil
		}
		o.ObserveInt64(g.pending, int64(info.NumPending), attrs)
		o.ObserveInt64(g.ackPending, int64(info.NumAckPending), attrs)
		o.ObserveInt64(g.redelivered, int64(info.NumRedelivered), attrs)
		if last := info.AckFloor.Last; last != nil {
			o.ObserveInt64(g.lastAck, last.Unix(), attrs)
		}
		return nil
	}, g.pending, g.ackPending, g.redelivered, g.lastAck)
	if err != nil {
		return nil, fmt.Errorf("eventbus: register consumer metrics for %s: %w", durable, err)
	}
	return func() { _ = reg.Unregister() }, nil
}

// exhaustedCounter counts messages whose last allowed delivery failed. The zero
// value (no meter configured) counts nothing.
type exhaustedCounter struct {
	counter metric.Int64Counter
}

func newExhaustedCounter(meter metric.Meter) (exhaustedCounter, error) {
	c, err := meter.Int64Counter("minerva.eventbus.consumer.delivery_exhausted",
		metric.WithDescription("Messages whose last allowed delivery failed; the consumer will not see the event again until it is republished"))
	if err != nil {
		return exhaustedCounter{}, fmt.Errorf("eventbus: create delivery_exhausted counter: %w", err)
	}
	return exhaustedCounter{counter: c}, nil
}

// add counts n lost messages. Adding 0 when a consumer attaches creates the
// series, so that increase() sees the first loss.
func (e exhaustedCounter) add(ctx context.Context, stream, durable string, n int64) {
	if e.counter == nil {
		return
	}
	e.counter.Add(ctx, n, metric.WithAttributes(attribute.String("stream", stream), attribute.String("consumer", durable)))
}
