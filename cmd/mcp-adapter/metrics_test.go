package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewMetricsServer_ServesMetricsAndNothingElse(t *testing.T) {
	// Arrange
	srv := newMetricsServer(":0")

	// Act
	metrics := httptest.NewRecorder()
	srv.Handler.ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	other := httptest.NewRecorder()
	srv.Handler.ServeHTTP(other, httptest.NewRequest(http.MethodPost, "/mcp", nil))

	// Assert
	if metrics.Code != http.StatusOK {
		t.Errorf("GET /metrics = %d, want 200", metrics.Code)
	}
	if other.Code != http.StatusNotFound {
		t.Errorf("POST /mcp = %d, want 404 (the metrics listener must not serve the MCP API)", other.Code)
	}
	if srv.ReadHeaderTimeout <= 0 {
		t.Error("ReadHeaderTimeout is unset: a slow client could hold the listener open")
	}
}
