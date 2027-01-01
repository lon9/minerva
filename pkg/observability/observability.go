// Package observability centralizes OpenTelemetry setup (Resource,
// Propagator, TracerProvider, MeterProvider) for every cmd/*/main.go, so
// each service's boilerplate is a single Init call (design doc 3章:
// docs/design/observability-design.md).
package observability

import (
	"context"
	"errors"
	"fmt"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

// Config identifies the calling service. ServiceName/ServiceVersion are
// passed as Go values by each binary, not read from the environment
// (design doc 3章) — deployment-wide concerns like the OTLP endpoint or
// sampling ratio are configured via the standard OTEL_* env vars instead.
type Config struct {
	ServiceName    string
	ServiceVersion string
	// DropRPCMessageSizes stops exporting RPC message-size histograms, for a service whose
	// message sizes are sensitive: with little traffic they give a value's exact length.
	DropRPCMessageSizes bool
}

// Init sets the global TracerProvider/MeterProvider/TextMapPropagator and
// returns a shutdown func each cmd/*/main.go's run() should defer.
func Init(ctx context.Context, cfg Config) (shutdown func(context.Context) error, err error) {
	res, err := newResource(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("observability: build resource: %w", err)
	}

	tp, err := newTracerProvider(ctx, res)
	if err != nil {
		return nil, fmt.Errorf("observability: build tracer provider: %w", err)
	}

	var views []sdkmetric.View
	if cfg.DropRPCMessageSizes {
		views = messageSizeViews()
	}
	mp, err := newMeterProvider(res, views...)
	if err != nil {
		_ = tp.Shutdown(ctx)
		return nil, fmt.Errorf("observability: build meter provider: %w", err)
	}

	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	return func(shutdownCtx context.Context) error {
		return errors.Join(tp.Shutdown(shutdownCtx), mp.Shutdown(shutdownCtx))
	}, nil
}
