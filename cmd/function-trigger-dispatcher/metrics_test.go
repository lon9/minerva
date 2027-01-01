package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewMetricsServer_ServesMetricsAndNothingElse(t *testing.T) {
	// Arrange
	srv := newMetricsServer(":0")

	// Act
	metrics := httptest.NewRecorder()
	srv.Handler.ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	other := httptest.NewRecorder()
	srv.Handler.ServeHTTP(other, httptest.NewRequest(http.MethodGet, "/", nil))

	// Assert
	require.Equal(t, http.StatusOK, metrics.Code)
	require.Equal(t, http.StatusNotFound, other.Code)
	require.Positive(t, srv.ReadHeaderTimeout, "a slow client could hold the listener open")
}
