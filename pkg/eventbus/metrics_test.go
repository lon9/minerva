package eventbus_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/lon9/minerva/pkg/eventbus"
)

const (
	metricPending           = "minerva.eventbus.consumer.pending"
	metricAckPending        = "minerva.eventbus.consumer.ack_pending"
	metricRedelivered       = "minerva.eventbus.consumer.redelivered"
	metricLastAckTimeTS     = "minerva.eventbus.consumer.last_ack_timestamp"
	metricDeliveryExhausted = "minerva.eventbus.consumer.delivery_exhausted"
)

// collectGauges reads every int64 gauge value for the consumer, keyed by metric name.
func collectGauges(t *testing.T, reader *sdkmetric.ManualReader, stream, consumer string) map[string]int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	want := attribute.NewSet(attribute.String("stream", stream), attribute.String("consumer", consumer))
	out := map[string]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			g, ok := m.Data.(metricdata.Gauge[int64])
			if !ok {
				continue
			}
			for _, dp := range g.DataPoints {
				if dp.Attributes.Equals(&want) {
					out[m.Name] = dp.Value
				}
			}
		}
	}
	return out
}

// eventually polls cond until it holds or testWait elapses.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(testWait)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func newMeteredBus(t *testing.T) (*eventbus.Bus, *sdkmetric.ManualReader) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	return newBus(t, eventbus.WithMeter(provider.Meter("test"))), reader
}

func TestBus_ReportsUnackedMessagesAsAckPendingWhileTheHandlerIsBlocked(t *testing.T) {
	// Arrange: the handler blocks, so delivered messages stay unacknowledged.
	ctx := context.Background()
	bus, reader := newMeteredBus(t)
	release := make(chan struct{})
	stop, err := bus.Subscribe(ctx, "PROJECT_STATE", "lagging", "paas.project.state.>",
		func(context.Context, string, []byte) error { <-release; return nil })
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer stop()
	defer close(release)

	// Act
	for _, id := range []string{"p1", "p2", "p3"} {
		if err := bus.Publish(ctx, "paas.project.state."+id, "msg-"+id, []byte("v1")); err != nil {
			t.Fatalf("Publish: %v", err)
		}
	}

	// Assert
	eventually(t, "ack_pending to reach 3", func() bool {
		return collectGauges(t, reader, "PROJECT_STATE", "lagging")[metricAckPending] == 3
	})
}

func TestBus_ReportsLastAckTimeAfterAMessageIsAcknowledged(t *testing.T) {
	// Arrange
	ctx := context.Background()
	bus, reader := newMeteredBus(t)
	c := newCollector(0)
	stop, err := bus.Subscribe(ctx, "PROJECT_STATE", "acking", "paas.project.state.>", c.handle)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer stop()
	before := time.Now().Add(-time.Second).Unix()

	// Act
	if err := bus.Publish(ctx, "paas.project.state.p1", "msg-1", []byte("v1")); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	c.next(t)

	// Assert: nothing left pending, and the last ack time is recent.
	eventually(t, "last ack timestamp to be set", func() bool {
		return collectGauges(t, reader, "PROJECT_STATE", "acking")[metricLastAckTimeTS] >= before
	})
	got := collectGauges(t, reader, "PROJECT_STATE", "acking")
	if got[metricPending] != 0 || got[metricAckPending] != 0 {
		t.Fatalf("pending=%d ack_pending=%d, want both 0 after the ack", got[metricPending], got[metricAckPending])
	}
	if _, ok := got[metricRedelivered]; !ok {
		t.Fatalf("redelivered gauge missing: %v", got)
	}
}

func TestBus_StopsReportingConsumerMetricsAfterStop(t *testing.T) {
	// Arrange
	ctx := context.Background()
	bus, reader := newMeteredBus(t)
	c := newCollector(0)
	stop, err := bus.Subscribe(ctx, "PROJECT_STATE", "short-lived", "paas.project.state.>", c.handle)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if got := collectGauges(t, reader, "PROJECT_STATE", "short-lived"); len(got) == 0 {
		t.Fatal("no consumer metrics while subscribed")
	}

	// Act
	stop()

	// Assert
	if got := collectGauges(t, reader, "PROJECT_STATE", "short-lived"); len(got) != 0 {
		t.Fatalf("metrics still reported after stop: %v", got)
	}
}

// sumCounter reads the int64 sum of the named metric for the consumer.
func sumCounter(t *testing.T, reader *sdkmetric.ManualReader, name, stream, consumer string) int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	want := attribute.NewSet(attribute.String("stream", stream), attribute.String("consumer", consumer))
	var total int64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok || m.Name != name {
				continue
			}
			for _, dp := range sum.DataPoints {
				if dp.Attributes.Equals(&want) {
					total += dp.Value
				}
			}
		}
	}
	return total
}

func TestBus_CountsAMessageWhoseDeliveriesAreExhaustedByAFailingHandler(t *testing.T) {
	// Arrange: the handler always fails; after maxDeliver attempts JetStream
	// stops redelivering, and the event is lost to this consumer until the
	// relay's reconcile republishes it. That loss must be visible.
	ctx := context.Background()
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	bus := newBus(t, eventbus.WithMeter(provider.Meter("test")), eventbus.WithRetryDelay(20*time.Millisecond), eventbus.WithMaxDeliver(3))
	var attempts atomic.Int64
	stop, err := bus.Subscribe(ctx, "PROJECT_STATE", "failing", "paas.project.state.>",
		func(context.Context, string, []byte) error { attempts.Add(1); return errors.New("iam unavailable") })
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer stop()

	// Act
	if err := bus.Publish(ctx, "paas.project.state.p1", "msg-1", []byte("v1")); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	// Assert: exactly one exhausted message, after exactly maxDeliver attempts.
	eventually(t, "delivery_exhausted to reach 1", func() bool {
		return sumCounter(t, reader, metricDeliveryExhausted, "PROJECT_STATE", "failing") == 1
	})
	time.Sleep(200 * time.Millisecond)
	if got := attempts.Load(); got != 3 {
		t.Fatalf("handler ran %d times, want 3 (MaxDeliver)", got)
	}
	if got := sumCounter(t, reader, metricDeliveryExhausted, "PROJECT_STATE", "failing"); got != 1 {
		t.Fatalf("delivery_exhausted = %d, want 1", got)
	}
}

func TestBus_Subscribe_ExportsTheExhaustedCounterAtZeroBeforeAnyMessageIsLost(t *testing.T) {
	// Arrange: an alert on the counter's increase can only see the first loss
	// if the series already exists.
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	bus := newBus(t, eventbus.WithMeter(provider.Meter("test")))

	// Act
	stop, err := bus.Subscribe(context.Background(), "PROJECT_STATE", "idle", "paas.project.state.>",
		func(context.Context, string, []byte) error { return nil })
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer stop()

	// Assert
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if sum, ok := m.Data.(metricdata.Sum[int64]); ok && m.Name == metricDeliveryExhausted && len(sum.DataPoints) == 1 && sum.DataPoints[0].Value == 0 {
				return
			}
		}
	}
	t.Fatalf("%s has no zero data point after Subscribe: %+v", metricDeliveryExhausted, rm.ScopeMetrics)
}
