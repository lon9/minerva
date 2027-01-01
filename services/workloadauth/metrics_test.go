package workloadauth

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
)

// The reader is installed once for the whole test binary: the global
// MeterProvider only re-delegates already-created instruments the first time it
// is set (see pkg/observability/authz_metrics_test.go).
var testMeterReader *sdkmetric.ManualReader

func TestMain(m *testing.M) {
	testMeterReader = sdkmetric.NewManualReader()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(resource.NewSchemaless()),
		sdkmetric.WithReader(testMeterReader),
	))
	os.Exit(m.Run())
}

func requestCount(t *testing.T, outcome, cache string) int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := testMeterReader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("collect: %v", err)
	}
	want := attribute.NewSet(attribute.String("outcome", outcome), attribute.String("cache", cache))
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "minerva.workload_auth.requests" {
				continue
			}
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				t.Fatalf("requests is %T, want int64 sum", m.Data)
			}
			for _, dp := range sum.DataPoints {
				if dp.Attributes.Equals(&want) {
					return dp.Value
				}
			}
		}
	}
	return 0
}

func TestMetrics_countEachOutcomeAndWhetherTheCacheAnswered(t *testing.T) {
	tests := []struct {
		name    string
		checker *fakeChecker
		auth    string
		repeat  int
		outcome string
		cache   string
		want    int64
	}{
		{"first allowed request misses the cache", &fakeChecker{allowed: true}, "Bearer user-token", 1, "allowed", "miss", 1},
		{"repeat allowed requests hit the cache", &fakeChecker{allowed: true}, "Bearer user-token", 3, "allowed", "hit", 2},
		{"denied", &fakeChecker{allowed: false}, "Bearer user-token", 1, "denied", "miss", 1},
		{"authz failure is unavailable", &fakeChecker{err: errors.New("down")}, "Bearer user-token", 1, "unavailable", "miss", 1},
		{"missing token never reaches the cache", &fakeChecker{allowed: true}, "", 1, "unauthenticated", "none", 1},
		{"invalid token never reaches the cache", &fakeChecker{allowed: true}, "Bearer nope", 1, "unauthenticated", "none", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			h := newHandler(tt.checker, time.Now)
			before := requestCount(t, tt.outcome, tt.cache)

			// Act
			for i := 0; i < tt.repeat; i++ {
				do(h, "/application/projects/p1", tt.auth, "")
			}

			// Assert
			if got := requestCount(t, tt.outcome, tt.cache) - before; got != tt.want {
				t.Errorf("requests{outcome=%s,cache=%s} grew by %d, want %d", tt.outcome, tt.cache, got, tt.want)
			}
		})
	}
}
