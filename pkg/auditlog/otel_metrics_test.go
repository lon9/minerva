package auditlog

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

func TestOTelMetricsCountSentRejectedAndDroppedEventsByOutcome(t *testing.T) {
	// Act
	got := collectOTel(t, func(m Metrics) {
		ctx := context.Background()
		m.Sent(ctx, 5)
		m.Sent(ctx, 2)
		m.Rejected(ctx, OutcomeDenied, 3)
		m.Dropped(ctx, OutcomeSuccess, DropQueueFull, 10)
		m.Dropped(ctx, OutcomeDenied, DropQueueFull, 1)
		m.Dropped(ctx, OutcomeError, DropShutdown, 4)
	})

	// Assert
	if v := sumValue(t, got["minerva.audit.client.events.sent"]); v != 7 {
		t.Errorf("sent = %d, want 7", v)
	}
	if v := sumValue(t, got["minerva.audit.client.events.rejected"], attribute.String("outcome", "denied")); v != 3 {
		t.Errorf("rejected{denied} = %d, want 3", v)
	}
	dropped := got["minerva.audit.client.events.dropped"]
	for _, tc := range []struct {
		outcome, reason string
		want            int64
	}{
		{"success", DropQueueFull, 10},
		{"denied", DropQueueFull, 1},
		{"error", DropShutdown, 4},
	} {
		if v := sumValue(t, dropped, attribute.String("outcome", tc.outcome), attribute.String("reason", tc.reason)); v != tc.want {
			t.Errorf("dropped{%s,%s} = %d, want %d", tc.outcome, tc.reason, v, tc.want)
		}
	}
}

func TestOTelMetricsFoldAnUnknownOutcomeIntoOneLabelValue(t *testing.T) {
	// Arrange: the outcome comes from the caller, so it must not become a label of unbounded cardinality.
	got := collectOTel(t, func(m Metrics) {
		m.Dropped(context.Background(), "made-up-1", DropQueueFull, 1)
		m.Dropped(context.Background(), "made-up-2", DropQueueFull, 1)
		m.Dropped(context.Background(), "", DropQueueFull, 1)
	})

	// Assert
	v := sumValue(t, got["minerva.audit.client.events.dropped"],
		attribute.String("outcome", "unknown"), attribute.String("reason", DropQueueFull))
	if v != 3 {
		t.Fatalf("dropped{unknown} = %d, want 3", v)
	}
}

func TestOTelMetricsReportEachClientsQueueLengthUntilItUnregisters(t *testing.T) {
	// Arrange
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	m := NewOTelMetrics(provider.Meter("test"))
	unregisterA := m.ObserveQueueLength("iam-admin", func() int { return 7 })
	m.ObserveQueueLength("project-admin", func() int { return 3 })

	collect := func() map[string]int64 {
		var rm metricdata.ResourceMetrics
		if err := reader.Collect(context.Background(), &rm); err != nil {
			t.Fatalf("Collect: %v", err)
		}
		out := map[string]int64{}
		for _, sm := range rm.ScopeMetrics {
			for _, met := range sm.Metrics {
				if met.Name != "minerva.audit.client.queue.length" {
					continue
				}
				gauge, ok := met.Data.(metricdata.Gauge[int64])
				if !ok {
					t.Fatalf("queue length is %T, want an int64 gauge", met.Data)
				}
				for _, dp := range gauge.DataPoints {
					src, _ := dp.Attributes.Value("source_service")
					out[src.AsString()] = dp.Value
				}
			}
		}
		return out
	}

	// Act and assert: both clients report, each under its own source_service.
	if got := collect(); got["iam-admin"] != 7 || got["project-admin"] != 3 || len(got) != 2 {
		t.Fatalf("queue lengths = %v, want iam-admin=7 and project-admin=3", got)
	}
	unregisterA()
	if got := collect(); len(got) != 1 || got["project-admin"] != 3 {
		t.Fatalf("after unregistering iam-admin, queue lengths = %v, want only project-admin=3", got)
	}
}
