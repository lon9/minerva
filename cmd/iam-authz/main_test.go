package main

import (
	"context"
	"net"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// stubAuthzServer is a minimal IamAuthzServiceServer used only to prove
// newGRPCServer's transport-level wiring (StatsHandler), not authz.Service's
// business logic (already covered under services/iam/authz).
type stubAuthzServer struct {
	iamv1.UnimplementedIamAuthzServiceServer
}

func (stubAuthzServer) CheckPermission(_ context.Context, _ *iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
	return &iamv1.CheckPermissionResponse{Allowed: true}, nil
}

// TestNewGRPCServer_RecordsServerSpan proves the gRPC server newGRPCServer
// builds carries an OTel server StatsHandler (design doc 4章): a
// CheckPermission call must produce a server span on the process-global
// TracerProvider, the same one pkg/observability.Init installs.
func TestNewGRPCServer_RecordsServerSpan(t *testing.T) {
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

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	s := newGRPCServer(stubAuthzServer{})
	go func() { _ = s.Serve(lis) }()
	defer s.Stop()

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	client := iamv1.NewIamAuthzServiceClient(conn)

	// Act
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.CheckPermission(ctx, &iamv1.CheckPermissionRequest{
		ProjectId:     "project-1",
		Principal:     &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "user-1"},
		PermissionKey: "application.deploy",
	}); err != nil {
		t.Fatalf("CheckPermission failed: %v", err)
	}
	if err := tp.ForceFlush(ctx); err != nil {
		t.Fatalf("ForceFlush failed: %v", err)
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
