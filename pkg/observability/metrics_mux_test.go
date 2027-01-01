package observability_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/pkg/observability"
)

func TestNewMetricsMux_alwaysServesMetrics(t *testing.T) {
	// Arrange
	mux := observability.NewMetricsMux(false)

	// Act
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestNewMetricsMux_pprofDisabledByDefault(t *testing.T) {
	// Arrange
	mux := observability.NewMetricsMux(false)

	// Act
	req := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d (no handler registered)", rec.Code, http.StatusNotFound)
	}
}

func TestNewMetricsMux_pprofEnabledServesIndex(t *testing.T) {
	// Arrange
	mux := observability.NewMetricsMux(true)

	// Act
	req := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestNewServiceMuxServesTheHandlerAndMetricsOnOneMux(t *testing.T) {
	mux := observability.NewServiceMux("/paas.example.v1.ExampleService/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))

	for path, want := range map[string]int{
		"/paas.example.v1.ExampleService/Do": http.StatusTeapot,
		"/metrics":                           http.StatusOK,
		"/nope":                              http.StatusNotFound,
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, want)
		}
	}
}

func TestNewInternalMux_servesOnlyTheHandler(t *testing.T) {
	// Arrange
	mux := observability.NewInternalMux("/svc/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	// Act / Assert
	for path, want := range map[string]int{"/svc/Method": http.StatusNoContent, "/metrics": http.StatusNotFound} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("GET %s status = %d, want %d", path, rec.Code, want)
		}
	}
}
