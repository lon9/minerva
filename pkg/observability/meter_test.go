package observability

import (
	"context"
	"testing"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
)

func TestNewMeterProviderWithReader_recordsInstrumentData(t *testing.T) {
	// Arrange
	ctx := context.Background()
	reader := sdkmetric.NewManualReader()
	res := resource.NewSchemaless()
	mp := newMeterProviderWithReader(res, reader)
	defer func() { _ = mp.Shutdown(ctx) }()

	counter, err := mp.Meter("observability_test").Int64Counter("test.requests")
	if err != nil {
		t.Fatalf("failed to create counter: %v", err)
	}

	// Act
	counter.Add(ctx, 1)

	// Assert
	var got metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &got); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	if len(got.ScopeMetrics) != 1 || len(got.ScopeMetrics[0].Metrics) != 1 {
		t.Fatalf("expected exactly 1 scope with 1 metric, got %+v", got.ScopeMetrics)
	}
	if got.ScopeMetrics[0].Metrics[0].Name != "test.requests" {
		t.Fatalf("expected metric name %q, got %q", "test.requests", got.ScopeMetrics[0].Metrics[0].Name)
	}
}

func TestMessageSizeViews_dropOnlyTheRPCSizeInstruments(t *testing.T) {
	// Arrange
	ctx := context.Background()
	reader := sdkmetric.NewManualReader()
	mp := newMeterProviderWithReader(resource.NewSchemaless(), reader, messageSizeViews()...)
	defer func() { _ = mp.Shutdown(ctx) }()
	meter := mp.Meter("test")

	// Act
	for _, name := range []string{"rpc.server.duration", "rpc.server.request.size", "rpc.server.response.size", "rpc.client.response.size"} {
		h, err := meter.Int64Histogram(name)
		if err != nil {
			t.Fatal(err)
		}
		h.Record(ctx, 1)
	}
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &rm); err != nil {
		t.Fatal(err)
	}

	// Assert
	var got []string
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			got = append(got, m.Name)
		}
	}
	if len(got) != 1 || got[0] != "rpc.server.duration" {
		t.Errorf("exported = %v, want only rpc.server.duration", got)
	}
}
