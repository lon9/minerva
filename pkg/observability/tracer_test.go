package observability

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel/sdk/resource"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestNewTracerProviderWithExporter_exportsRecordedSpans(t *testing.T) {
	// Arrange
	ctx := context.Background()
	exporter := tracetest.NewInMemoryExporter()
	res := resource.NewSchemaless()
	tp := newTracerProviderWithExporter(res, exporter)
	defer func() { _ = tp.Shutdown(ctx) }()

	// Act
	_, span := tp.Tracer("observability_test").Start(ctx, "do-work")
	span.End()
	if err := tp.ForceFlush(ctx); err != nil {
		t.Fatalf("ForceFlush failed: %v", err)
	}

	// Assert
	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("expected 1 exported span, got %d", len(spans))
	}
	if spans[0].Name != "do-work" {
		t.Fatalf("expected span name %q, got %q", "do-work", spans[0].Name)
	}
}

func TestNewTracerProvider_fallsBackToNoExporterWhenEndpointUnset(t *testing.T) {
	// Arrange
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	ctx := context.Background()
	res := resource.NewSchemaless()

	// Act
	tp, err := newTracerProvider(ctx, res)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	defer func() { _ = tp.Shutdown(ctx) }()

	// Assert: starting/ending a span must not panic or block even though
	// nothing is configured to export it (design doc 3章 no-op fallback).
	_, span := tp.Tracer("observability_test").Start(ctx, "no-exporter")
	span.End()
	if err := tp.ForceFlush(ctx); err != nil {
		t.Fatalf("ForceFlush failed: %v", err)
	}
}

func TestNewTracerProvider_buildsOTLPExporterWhenEndpointSet(t *testing.T) {
	// Arrange: grpc.NewClient dials lazily, so an unreachable endpoint must
	// not make exporter construction itself fail.
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "127.0.0.1:1")
	ctx := context.Background()
	res := resource.NewSchemaless()

	// Act
	tp, err := newTracerProvider(ctx, res)

	// Assert
	if err != nil {
		t.Fatalf("expected no error building the exporter, got %v", err)
	}
	shutdownCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := tp.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}
}
