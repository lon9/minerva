package main

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/lon9/minerva/pkg/observability"
)

// TestNewOtelConnectInterceptor_RecordsServerSpan proves the interceptor
// observability.NewConnectOtelInterceptor builds actually instruments a
// Connect handler (design doc 4章): a GetCurrentUser call through it must
// produce a server span on the process-global TracerProvider, the one
// pkg/observability.Init installs in production.
func TestNewOtelConnectInterceptor_RecordsServerSpan(t *testing.T) {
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

	interceptorOpt, err := observability.NewConnectOtelInterceptor("iam-admin")
	if err != nil {
		t.Fatalf("NewConnectOtelInterceptor: %v", err)
	}

	addr := startConnectServer(t, true, interceptorOpt)

	// Act
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := dialAndCallGetCurrentUser(t, addr); err != nil {
		t.Fatalf("GetCurrentUser: %v", err)
	}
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
		t.Fatal("expected at least one server span for the incoming request, got none")
	}
}
