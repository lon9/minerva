package observability_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/observability"
)

// TestMetricsHandler_ServesPrometheusExposition proves MetricsHandler
// returns a working Prometheus scrape endpoint (design doc 8章: newMeterProvider
// already registers the OTel Prometheus exporter's Collector into
// prometheus.DefaultRegisterer, so serving prometheus.DefaultGatherer here
// is what actually exposes those metrics) - each cmd/*/main.go's Phase 3
// "/metrics"ハンドラ mounts this rather than importing promhttp directly.
func TestMetricsHandler_ServesPrometheusExposition(t *testing.T) {
	// Arrange
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()

	// Act
	observability.MetricsHandler().ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("Content-Type = %q, want a text/plain prefix", ct)
	}
	if rec.Body.Len() == 0 {
		t.Fatal("body is empty, want Prometheus exposition text")
	}
}
