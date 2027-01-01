package observability_test

import (
	"context"
	"os"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"

	"github.com/lon9/minerva/pkg/observability"
)

// testMeterReader collects everything recorded through the global
// MeterProvider for the lifetime of this test binary.
//
// It is installed once in TestMain, not per-test, because the OTel Go SDK's
// global otel.SetMeterProvider only re-delegates already-vended
// instruments (such as authz_metrics.go's package-level histogram/counter,
// which are created once at package load) to a real MeterProvider the
// *first* time SetMeterProvider is called in the process; later calls just
// change what fresh otel.Meter() calls see. A per-test save/restore
// (otel.SetMeterProvider in each test) would therefore only ever take
// effect for the first test to run and silently no-op for the rest. A
// single TestMain-installed provider mirrors real production usage too,
// where pkg/observability.Init calls SetMeterProvider exactly once.
var testMeterReader *sdkmetric.ManualReader

func TestMain(m *testing.M) {
	testMeterReader = sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(resource.NewSchemaless()),
		sdkmetric.WithReader(testMeterReader),
	)
	otel.SetMeterProvider(mp)
	os.Exit(m.Run())
}

// findHistogramDataPoint returns the metricdata.HistogramDataPoint[float64]
// among m's data points whose attribute set is exactly attrs, or fails the
// test. Metrics accumulate cumulatively across every test in this binary
// (see testMeterReader above), so tests look up by exact attribute set
// rather than asserting on the total number of data points.
func findHistogramDataPoint(t *testing.T, m metricdata.Metrics, attrs attribute.Set) metricdata.HistogramDataPoint[float64] {
	t.Helper()
	hist, ok := m.Data.(metricdata.Histogram[float64])
	if !ok {
		t.Fatalf("expected a float64 histogram, got %T", m.Data)
	}
	for _, dp := range hist.DataPoints {
		if dp.Attributes.Equals(&attrs) {
			return dp
		}
	}
	t.Fatalf("no histogram data point with attributes %v found among %+v", attrs.ToSlice(), hist.DataPoints)
	return metricdata.HistogramDataPoint[float64]{}
}

// findSumDataPoint mirrors findHistogramDataPoint for an int64 Sum metric.
func findSumDataPoint(t *testing.T, m metricdata.Metrics, attrs attribute.Set) metricdata.DataPoint[int64] {
	t.Helper()
	sum, ok := m.Data.(metricdata.Sum[int64])
	if !ok {
		t.Fatalf("expected an int64 sum, got %T", m.Data)
	}
	for _, dp := range sum.DataPoints {
		if dp.Attributes.Equals(&attrs) {
			return dp
		}
	}
	t.Fatalf("no sum data point with attributes %v found among %+v", attrs.ToSlice(), sum.DataPoints)
	return metricdata.DataPoint[int64]{}
}

// findMetric locates the metric named name among rm's scope metrics, so
// tests can assert on its data points without hardcoding scope indices.
func findMetric(t *testing.T, rm metricdata.ResourceMetrics, name string) metricdata.Metrics {
	t.Helper()
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name == name {
				return m
			}
		}
	}
	t.Fatalf("metric %q not found in %+v", name, rm.ScopeMetrics)
	return metricdata.Metrics{}
}

func collectCheckDuration(t *testing.T) metricdata.Metrics {
	t.Helper()
	var got metricdata.ResourceMetrics
	if err := testMeterReader.Collect(context.Background(), &got); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	return findMetric(t, got, "minerva.authz.check.duration")
}

func collectClientBackend(t *testing.T) metricdata.Metrics {
	t.Helper()
	var got metricdata.ResourceMetrics
	if err := testMeterReader.Collect(context.Background(), &got); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	return findMetric(t, got, "minerva.authz.client.backend")
}

func TestRecordAuthzCheckDuration_recordsHistogramWithTierAndAllowedAttributes(t *testing.T) {
	// Arrange
	ctx := context.Background()
	attrs := attribute.NewSet(attribute.String("tier", "l2"), attribute.Bool("allowed", true))

	// Act
	observability.RecordAuthzCheckDuration(ctx, observability.TierL2, true, 5*time.Millisecond)

	// Assert
	dp := findHistogramDataPoint(t, collectCheckDuration(t), attrs)
	if dp.Count != 1 {
		t.Fatalf("expected count 1, got %d", dp.Count)
	}
	if dp.Sum <= 0 {
		t.Fatalf("expected a positive recorded duration, got %v", dp.Sum)
	}
}

func TestRecordAuthzCheckDuration_distinguishesTiers(t *testing.T) {
	// Arrange
	ctx := context.Background()
	l1Attrs := attribute.NewSet(attribute.String("tier", "l1"), attribute.Bool("allowed", true))
	l3Attrs := attribute.NewSet(attribute.String("tier", "l3"), attribute.Bool("allowed", false))

	// Act: one L1 hit, one L3 fallback - each tier/allowed combo used only
	// by this test, so exact counts stay meaningful despite cumulative
	// aggregation across the whole test binary.
	observability.RecordAuthzCheckDuration(ctx, observability.TierL1, true, time.Microsecond)
	observability.RecordAuthzCheckDuration(ctx, observability.TierL3, false, 2*time.Millisecond)

	// Assert
	m := collectCheckDuration(t)
	if dp := findHistogramDataPoint(t, m, l1Attrs); dp.Count != 1 {
		t.Fatalf("expected l1/allowed=true count 1, got %d", dp.Count)
	}
	if dp := findHistogramDataPoint(t, m, l3Attrs); dp.Count != 1 {
		t.Fatalf("expected l3/allowed=false count 1, got %d", dp.Count)
	}
}

func TestRecordAuthzClientBackend_incrementsCounterByBackendAttribute(t *testing.T) {
	// Arrange
	ctx := context.Background()
	udsAttrs := attribute.NewSet(attribute.String("backend", "uds"))
	fallbackAttrs := attribute.NewSet(attribute.String("backend", "fallback"))

	// Act
	observability.RecordAuthzClientBackend(ctx, observability.BackendUDS)
	observability.RecordAuthzClientBackend(ctx, observability.BackendUDS)
	observability.RecordAuthzClientBackend(ctx, observability.BackendFallback)

	// Assert
	m := collectClientBackend(t)
	if dp := findSumDataPoint(t, m, udsAttrs); dp.Value != 2 {
		t.Fatalf("expected uds count 2, got %d", dp.Value)
	}
	if dp := findSumDataPoint(t, m, fallbackAttrs); dp.Value != 1 {
		t.Fatalf("expected fallback count 1, got %d", dp.Value)
	}
}
