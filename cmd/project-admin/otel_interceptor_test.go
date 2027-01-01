package main

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/lon9/minerva/pkg/observability"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/proto/paas/project/v1/projectv1connect"
)

// fakeProjectServiceHandler answers GetProject only, to exercise the
// Connect transport in isolation from any real business logic.
type fakeProjectServiceHandler struct {
	projectv1connect.UnimplementedProjectServiceHandler
}

func (fakeProjectServiceHandler) GetProject(_ context.Context, _ *projectv1.GetProjectRequest) (*projectv1.Project, error) {
	return &projectv1.Project{ProjectId: "project-1"}, nil
}

// startProjectConnectServer starts ProjectService's real Connect handler
// (as cmd/project-admin/main.go wires it), with h2c so a real gRPC client
// can reach it (mirrors cmd/iam-admin's identical wiring), and returns its
// address.
func startProjectConnectServer(t *testing.T, interceptors ...connect.ServerInterceptor) string {
	t.Helper()
	server := connect.NewServer(interceptors...)
	projectv1connect.RegisterProjectServiceHandler(server, fakeProjectServiceHandler{})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server)

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	srv := &http.Server{Handler: mux, Protocols: h2cProtocols()}
	go srv.Serve(lis)
	t.Cleanup(func() { srv.Close() })

	return lis.Addr().String()
}

// TestNewOtelConnectInterceptor_RecordsServerSpan proves the interceptor
// observability.NewConnectOtelInterceptor builds actually instruments a
// Connect handler (design doc 4章): a GetProject call through it must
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

	interceptorOpt, err := observability.NewConnectOtelInterceptor("project-admin")
	if err != nil {
		t.Fatalf("NewConnectOtelInterceptor: %v", err)
	}
	addr := startProjectConnectServer(t, interceptorOpt)

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc.NewClient: %v", err)
	}
	defer conn.Close()

	// Act
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := projectv1.NewProjectServiceClient(conn).GetProject(ctx, &projectv1.GetProjectRequest{ProjectId: "project-1"}); err != nil {
		t.Fatalf("GetProject: %v", err)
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

// h2cProtocols makes a test server speak HTTP/1.1 and unencrypted HTTP/2 (prior knowledge), which is what
// gRPC clients dialling with insecure credentials need.
func h2cProtocols() *http.Protocols {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	return protocols
}
