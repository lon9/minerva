package notification

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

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

func TestOTelMetricsCountAcceptedRejectedAndAuthRejected(t *testing.T) {
	got := collectOTel(t, func(m Metrics) {
		ctx := context.Background()
		m.EventsAccepted(ctx, "project", 5)
		m.EventsAccepted(ctx, "project", 2)
		m.EventsRejected(ctx, "project", reasonInvalidID, 3)
		m.AuthRejected(ctx, authReasonInvalidToken)
	})

	accepted := got["minerva.notification.ingest.events.accepted"]
	if v := sumValue(t, accepted, attribute.String("source_service", "project")); v != 7 {
		t.Errorf("accepted[project] = %d, want 7", v)
	}
	rejected := got["minerva.notification.ingest.events.rejected"]
	if v := sumValue(t, rejected, attribute.String("source_service", "project"), attribute.String("reason", reasonInvalidID)); v != 3 {
		t.Errorf("rejected[project/invalid_id] = %d, want 3", v)
	}
	authRejected := got["minerva.notification.ingest.auth.rejected"]
	if v := sumValue(t, authRejected, attribute.String("reason", authReasonInvalidToken)); v != 1 {
		t.Errorf("authRejected[invalid_token] = %d, want 1", v)
	}
}

func TestOTelMetricsCountGivenUpFanOutsBySource(t *testing.T) {
	got := collectOTel(t, func(m Metrics) {
		m.FanOutFailed(context.Background(), "build")
	})

	if v := sumValue(t, got["minerva.notification.fanout.failed"], attribute.String("source_service", "build")); v != 1 {
		t.Fatalf("fanout.failed = %d, want 1", v)
	}
}
