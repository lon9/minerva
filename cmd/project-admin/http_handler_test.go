package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"
)

// TestNewHTTPMux_ServesMetrics proves the /metrics route newHTTPMux
// registers serves the Prometheus scrape endpoint (design doc 15章 Phase 3).
// project-admin's Connect handler is already instrumented via otelconnect
// (design doc 4章, Phase 1), so unlike iam-authz/iam-admin no separate
// otelhttp wrap is needed here.
func TestNewHTTPMux_ServesMetrics(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.project.v1.ProjectService/GetProject"))

	// Act
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

// TestNewHTTPMux_ServesServicePath proves newHTTPMux still registers the
// caller-supplied Connect handler at its own path alongside /metrics.
func TestNewHTTPMux_ServesServicePath(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.project.v1.ProjectService/GetProject"))

	// Act
	req := connecttest.RPCRequest("/paas.project.v1.ProjectService/GetProject")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}
