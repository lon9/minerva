package observability_test

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel"

	"github.com/lon9/minerva/pkg/observability"
)

func TestInit_noEndpointConfigured_stillUsableAndShutsDownCleanly(t *testing.T) {
	// Arrange: no OTEL_EXPORTER_OTLP_ENDPOINT set (design doc 3章 no-op fallback,
	// matches `make dev` running without a Collector).
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	ctx := context.Background()
	cfg := observability.Config{ServiceName: "test-svc", ServiceVersion: "v0.0.0-test"}

	// Act
	shutdown, err := observability.Init(ctx, cfg)

	// Assert
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if shutdown == nil {
		t.Fatal("expected a non-nil shutdown func")
	}
	defer func() {
		if err := shutdown(ctx); err != nil {
			t.Errorf("shutdown returned error: %v", err)
		}
	}()

	// The global TracerProvider/MeterProvider must be usable without panicking.
	_, span := otel.Tracer("observability_test").Start(ctx, "op")
	span.End()

	counter, err := otel.Meter("observability_test").Int64Counter("test.counter")
	if err != nil {
		t.Fatalf("failed to create counter from global MeterProvider: %v", err)
	}
	counter.Add(ctx, 1)
}
