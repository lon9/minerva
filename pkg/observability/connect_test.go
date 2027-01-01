package observability_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/lon9/minerva/pkg/observability"
)

// TestNewConnectOtelInterceptor_InstrumentsAConnectHandlerWithServerSpans
// proves the connect.HandlerOption NewConnectOtelInterceptor builds
// actually instruments a Connect handler (design doc 4章): every
// cmd/*/main.go wired an identically-shaped newOtelConnectInterceptor
// before this package existed, verified the same way per package (a real
// call through it must produce a server span on the process-global
// TracerProvider, the one observability.Init installs in production).
func TestNewConnectOtelInterceptor_InstrumentsAConnectHandlerWithServerSpans(t *testing.T) {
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

	opt, err := observability.NewConnectOtelInterceptor("svc")
	if err != nil {
		t.Fatalf("NewConnectOtelInterceptor: %v", err)
	}

	const procedure = "/test.Service/Echo"
	spec := connect.Spec{Procedure: procedure, StreamType: connect.StreamTypeUnary}
	server := connect.NewServer(opt)
	server.Register(connect.Method{Spec: spec, Handler: func(_ context.Context, _ connect.Spec, stream connect.ServerStream) error {
		var req wrapperspb.StringValue
		if err := stream.Receive(&req); err != nil {
			return err
		}
		return stream.Send(&req)
	}})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL))

	// Act
	var res wrapperspb.StringValue
	if err := client.CallUnary(context.Background(), spec, wrapperspb.String("hi"), &res); err != nil {
		t.Fatalf("CallUnary: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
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
		t.Fatal("expected at least one server span for the incoming request, got none")
	}
}
