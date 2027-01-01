package audit

import (
	"context"
	"testing"
	"time"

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

	record(NewOTelMetrics(provider.Meter("test")))

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	out := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			out[m.Name] = m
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

func TestOTelMetricsCountAcceptedRejectedAndRateLimitedEventsPerSource(t *testing.T) {
	// Act
	got := collectOTel(t, func(m Metrics) {
		ctx := context.Background()
		m.EventsAccepted(ctx, "iam-admin", 3)
		m.EventsAccepted(ctx, "iam-admin", 2)
		m.EventsRejected(ctx, "iam-admin", reasonOccurredAtWindow, 4)
		m.RateLimited(ctx, "noisy", 7)
	})

	// Assert
	src := func(s string) attribute.KeyValue { return attribute.String("source_service", s) }
	if v := sumValue(t, got["minerva.audit.ingest.events.accepted"], src("iam-admin")); v != 5 {
		t.Errorf("accepted = %d, want 5", v)
	}
	if v := sumValue(t, got["minerva.audit.ingest.events.rejected"], src("iam-admin"), attribute.String("reason", reasonOccurredAtWindow)); v != 4 {
		t.Errorf("rejected = %d, want 4", v)
	}
	if v := sumValue(t, got["minerva.audit.ingest.events.rate_limited"], src("noisy")); v != 7 {
		t.Errorf("rate limited = %d, want 7", v)
	}
}

func TestOTelMetricsCountAuthRejectionsByReasonOnly(t *testing.T) {
	// Act
	got := collectOTel(t, func(m Metrics) {
		ctx := context.Background()
		m.AuthRejected(ctx, authReasonInvalidToken)
		m.AuthRejected(ctx, authReasonInvalidToken)
		m.AuthRejected(ctx, authReasonSourceMismatch)
	})

	// Assert: the only label is the closed reason set, never anything the
	// (unauthenticated) caller controls.
	reason := func(r string) attribute.KeyValue { return attribute.String("reason", r) }
	rejected := got["minerva.audit.ingest.auth.rejected"]
	if v := sumValue(t, rejected, reason(authReasonInvalidToken)); v != 2 {
		t.Errorf("invalid_token = %d, want 2", v)
	}
	if v := sumValue(t, rejected, reason(authReasonSourceMismatch)); v != 1 {
		t.Errorf("source_mismatch = %d, want 1", v)
	}
}

func TestOTelMetricsCountRetentionFallbacks(t *testing.T) {
	// Act
	got := collectOTel(t, func(m Metrics) {
		m.RetentionFallback(context.Background())
		m.RetentionFallback(context.Background())
	})

	// Assert
	if v := sumValue(t, got["minerva.audit.retention.fallback"]); v != 2 {
		t.Errorf("fallback = %d, want 2", v)
	}
}

func TestOTelMetricsRecordInsertLatencyBatchSizeAndFailures(t *testing.T) {
	// Act
	got := collectOTel(t, func(m Metrics) {
		ctx := context.Background()
		m.BatchCommitted(ctx, 120, 40*time.Millisecond)
		m.BatchFailed(ctx, 30)
	})

	// Assert
	dur, ok := got["minerva.audit.insert.duration"].Data.(metricdata.Histogram[float64])
	if !ok || len(dur.DataPoints) != 1 || dur.DataPoints[0].Count != 1 {
		t.Fatalf("insert duration = %+v, want one histogram sample", got["minerva.audit.insert.duration"].Data)
	}
	if s := dur.DataPoints[0].Sum; s < 0.039 || s > 0.041 {
		t.Errorf("insert duration sum = %v, want ~0.04s", s)
	}
	size, ok := got["minerva.audit.insert.batch_size"].Data.(metricdata.Histogram[int64])
	if !ok || len(size.DataPoints) != 1 || size.DataPoints[0].Sum != 120 {
		t.Errorf("batch size = %+v, want one sample of 120", got["minerva.audit.insert.batch_size"].Data)
	}
	if v := sumValue(t, got["minerva.audit.insert.failed_events"]); v != 30 {
		t.Errorf("failed events = %d, want 30", v)
	}
}
