package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// TestNewHTTPHandler_ForwardAuthRecordsServerSpan proves the /forwardauth
// route newHTTPHandler builds carries an otelhttp wrapper (design doc 4章):
// any request to it - even one the Verifier rejects - must produce a server
// span on the process-global TracerProvider, the same one
// pkg/observability.Init installs in production.
func TestNewHTTPHandler_ForwardAuthRecordsServerSpan(t *testing.T) {
	// Arrange
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(exporter),
		sdktrace.WithResource(resource.NewSchemaless()),
	)
	prevTP := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { otel.SetTracerProvider(prevTP) })
	defer func() { _ = tp.Shutdown(context.Background()) }()

	handler := newHTTPHandler(&forwardauth.Handler{}, false)

	// Act: no Authorization header, so the Handler rejects with 401 before
	// ever touching the Verifier - the span must still be recorded, since
	// otelhttp wraps at the transport level regardless of the inner
	// handler's response.
	req := httptest.NewRequest(http.MethodGet, "/forwardauth", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3e9)
	defer cancel()
	if err := tp.ForceFlush(ctx); err != nil {
		t.Fatalf("ForceFlush: %v", err)
	}

	// Assert
	var serverSpans int
	for _, span := range exporter.GetSpans() {
		if span.SpanKind == trace.SpanKindServer {
			serverSpans++
		}
	}
	if serverSpans == 0 {
		t.Fatal("expected at least one server span for the /forwardauth request, got none")
	}
}

// TestNewHTTPHandler_ServesMetrics proves the /metrics route newHTTPHandler
// builds serves the Prometheus scrape endpoint (design doc 15章 Phase 3).
func TestNewHTTPHandler_ServesMetrics(t *testing.T) {
	// Arrange
	handler := newHTTPHandler(&forwardauth.Handler{}, false)

	// Act
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

// TestNewHTTPHandler_PprofDisabledByDefaultReturns404 proves /debug/pprof/
// is not reachable unless newHTTPHandler is explicitly told to mount it
// (2026-09-26 perf-testing decision: opt-in only, since it reveals runtime
// internals).
func TestNewHTTPHandler_PprofDisabledByDefaultReturns404(t *testing.T) {
	// Arrange
	handler := newHTTPHandler(&forwardauth.Handler{}, false)

	// Act
	req := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

// TestNewHTTPHandler_PprofEnabledServesIndex proves passing true mounts
// /debug/pprof/ via observability.MountPprof.
func TestNewHTTPHandler_PprofEnabledServesIndex(t *testing.T) {
	// Arrange
	handler := newHTTPHandler(&forwardauth.Handler{}, true)

	// Act
	req := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}
