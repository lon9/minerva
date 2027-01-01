package observability

import (
	"context"
	"fmt"
	"os"

	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// newTracerProviderWithExporter wires res into a TracerProvider that batches
// spans to exporter. The Sampler is left unset so the SDK reads the standard
// OTEL_TRACES_SAMPLER/OTEL_TRACES_SAMPLER_ARG env vars itself, defaulting to
// ParentBased(AlwaysSample) i.e. parentbased_always_on (design doc 9章).
func newTracerProviderWithExporter(res *resource.Resource, exporter sdktrace.SpanExporter) *sdktrace.TracerProvider {
	return sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		sdktrace.WithBatcher(exporter),
	)
}

// newTracerProvider builds the TracerProvider Init installs globally. If
// OTEL_EXPORTER_OTLP_ENDPOINT is unset (or empty), no exporter is attached:
// the SDK still creates real spans, but nothing processes/exports them, so
// `make dev` stays fast without a Collector running (design doc 3章, 12章).
func newTracerProvider(ctx context.Context, res *resource.Resource) (*sdktrace.TracerProvider, error) {
	endpoint, ok := os.LookupEnv("OTEL_EXPORTER_OTLP_ENDPOINT")
	if !ok || endpoint == "" {
		return sdktrace.NewTracerProvider(sdktrace.WithResource(res)), nil
	}

	exporter, err := otlptracegrpc.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("observability: create OTLP trace exporter: %w", err)
	}
	return newTracerProviderWithExporter(res, exporter), nil
}
