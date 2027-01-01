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
)

// TestWrapHTTPHandler_RecordsServerSpan proves wrapHTTPHandler - the func
// run() uses to wrap its login/consent/logout/token-hook/device-* mux
// (design doc 4章) - carries an otelhttp wrapper: any request through it
// must produce a server span on the process-global TracerProvider, the same
// one pkg/observability.Init installs in production.
func TestWrapHTTPHandler_RecordsServerSpan(t *testing.T) {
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

	mux := http.NewServeMux()
	mux.HandleFunc("/iam/login", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := wrapHTTPHandler(mux)

	// Act
	req := httptest.NewRequest(http.MethodGet, "/iam/login", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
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
		t.Fatal("expected at least one server span for the /iam/login request, got none")
	}
}
