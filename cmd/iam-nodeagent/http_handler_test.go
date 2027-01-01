package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestNewMetricsMux_ServesMetrics proves the /metrics route newMetricsMux
// registers serves the Prometheus scrape endpoint (design doc 15章 Phase 3:
// iam-nodeagent has no other HTTP listener - gRPC only, over UDS - so
// /metrics needs its own dedicated mux/listener, unlike the other
// services' existing muxes).
func TestNewMetricsMux_ServesMetrics(t *testing.T) {
	// Arrange
	mux := newMetricsMux()

	// Act
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}
