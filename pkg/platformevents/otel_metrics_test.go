package platformevents

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// collectOTel returns the metrics recorded through an OTelMetrics by record.
func collectOTel(t *testing.T, record func(Metrics)) map[string]metricdata.Metrics {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })

	m := NewOTelMetrics(provider.Meter("test"))
	record(m)

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	out := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, met := range sm.Metrics {
			out[met.Name] = met
		}
	}
	return out
}

func sumValue(t *testing.T, m metricdata.Metrics, attrs ...attribute.KeyValue) int64 {
	t.Helper()
	sum, ok := m.Data.(metricdata.Sum[int64])
	if !ok {
		t.Fatalf("%s is %T, want an int64 sum", m.Name, m.Data)
	}
	want := attribute.NewSet(attrs...)
	for _, dp := range sum.DataPoints {
		if dp.Attributes.Equals(&want) {
			return dp.Value
		}
	}
	t.Fatalf("%s has no data point with attributes %v", m.Name, want.ToSlice())
	return 0
}

func TestOTelMetricsCountSentRejectedAndDropped(t *testing.T) {
	got := collectOTel(t, func(m Metrics) {
		ctx := context.Background()
		m.Sent(ctx, 5)
		m.Sent(ctx, 2)
		m.Rejected(ctx, 3)
		m.Dropped(ctx, DropQueueFull, 10)
		m.Dropped(ctx, DropShutdown, 4)
	})

	if v := sumValue(t, got["minerva.notification.client.events.sent"]); v != 7 {
		t.Errorf("sent = %d, want 7", v)
	}
	if v := sumValue(t, got["minerva.notification.client.events.rejected"]); v != 3 {
		t.Errorf("rejected = %d, want 3", v)
	}
	if v := sumValue(t, got["minerva.notification.client.events.dropped"], attribute.String("reason", DropQueueFull)); v != 10 {
		t.Errorf("dropped[queue_full] = %d, want 10", v)
	}
	if v := sumValue(t, got["minerva.notification.client.events.dropped"], attribute.String("reason", DropShutdown)); v != 4 {
		t.Errorf("dropped[shutdown] = %d, want 4", v)
	}
}

func TestOTelMetricsObserveQueueLength(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	m := NewOTelMetrics(provider.Meter("test"))

	length := 0
	unregister := m.ObserveQueueLength("project", func() int { return length })
	length = 42

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	found := false
	for _, sm := range rm.ScopeMetrics {
		for _, met := range sm.Metrics {
			if met.Name != "minerva.notification.client.queue.length" {
				continue
			}
			gauge, ok := met.Data.(metricdata.Gauge[int64])
			if !ok {
				t.Fatalf("queue length metric is %T, want a gauge", met.Data)
			}
			for _, dp := range gauge.DataPoints {
				if dp.Value == 42 {
					found = true
				}
			}
		}
	}
	if !found {
		t.Error("queue length gauge did not report 42")
	}
	unregister()
}
