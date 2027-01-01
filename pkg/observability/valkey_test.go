package observability_test

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/valkey-io/valkey-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/lon9/minerva/pkg/observability"
)

// TestNewValkeyClient_RecordsSpanForCommand proves NewValkeyClient wires
// valkeyotel instrumentation (design doc 6章): a command issued through the
// returned client must produce a span on the process-global TracerProvider.
// cmd/iam-admin and cmd/iam-authz shared an identically-shaped newValkeyClient
// before this package existed.
func TestNewValkeyClient_RecordsSpanForCommand(t *testing.T) {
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

	server := miniredis.RunT(t)

	client, err := observability.NewValkeyClient(valkey.ClientOption{
		InitAddress:  []string{server.Addr()},
		DisableCache: true,
	})
	if err != nil {
		t.Fatalf("NewValkeyClient: %v", err)
	}
	defer client.Close()

	// Act
	cmd := client.B().Set().Key("k").Value("v").Build()
	if err := client.Do(context.Background(), cmd).Error(); err != nil {
		t.Fatalf("SET: %v", err)
	}

	// Assert
	spans := exporter.GetSpans()
	if len(spans) == 0 {
		t.Fatal("NewValkeyClient: expected at least one span recorded for SET command, got none")
	}
}
