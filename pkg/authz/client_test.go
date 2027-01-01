package authz_test

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/authz"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// testMeterReader collects everything recorded through the global
// MeterProvider for the lifetime of this test binary, installed once in
// TestMain rather than per-test. See the equivalent comment in
// pkg/observability/authz_metrics_test.go: otel.SetMeterProvider only
// re-delegates already-vended instruments (such as
// RecordAuthzClientBackend's package-level counter) the first time it is
// called in the process, so a per-test save/restore would only take effect
// for the first test to run.
var testMeterReader *sdkmetric.ManualReader

func TestMain(m *testing.M) {
	testMeterReader = sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(resource.NewSchemaless()),
		sdkmetric.WithReader(testMeterReader),
	)
	otel.SetMeterProvider(mp)
	os.Exit(m.Run())
}

// backendCount returns minerva.authz.client.backend's current cumulative
// value for attrs, or 0 if the metric or that attribute set has not been
// recorded yet - so tests can assert on the delta Dial produces regardless
// of what earlier tests in this binary already recorded.
func backendCount(t *testing.T, attrs attribute.Set) int64 {
	t.Helper()
	var got metricdata.ResourceMetrics
	if err := testMeterReader.Collect(context.Background(), &got); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	for _, sm := range got.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "minerva.authz.client.backend" {
				continue
			}
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				continue
			}
			for _, dp := range sum.DataPoints {
				if dp.Attributes.Equals(&attrs) {
					return dp.Value
				}
			}
		}
	}
	return 0
}

// markerServer is a minimal IamAuthzServiceServer that records whether it
// was called, so tests can tell primary (UDS) apart from fallback (direct
// network) without inspecting transport internals.
type markerServer struct {
	iamv1.UnimplementedIamAuthzServiceServer
	name   string
	called bool
}

func (m *markerServer) CheckPermission(_ context.Context, _ *iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
	m.called = true
	return &iamv1.CheckPermissionResponse{Allowed: true}, nil
}

func startUnixServer(t *testing.T, srv *markerServer) (socketPath string) {
	t.Helper()
	socketPath = filepath.Join(t.TempDir(), "authz.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	grpcServer := grpc.NewServer()
	iamv1.RegisterIamAuthzServiceServer(grpcServer, srv)
	go func() { _ = grpcServer.Serve(listener) }()
	t.Cleanup(grpcServer.Stop)
	return socketPath
}

func startTCPServer(t *testing.T, srv *markerServer) (target string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	grpcServer := grpc.NewServer()
	iamv1.RegisterIamAuthzServiceServer(grpcServer, srv)
	go func() { _ = grpcServer.Serve(listener) }()
	t.Cleanup(grpcServer.Stop)
	return listener.Addr().String()
}

func TestDial_udsReachable_usesPrimaryNotFallback(t *testing.T) {
	// Arrange
	primary := &markerServer{name: "primary"}
	fallback := &markerServer{name: "fallback"}
	udsPath := startUnixServer(t, primary)
	fallbackTarget := startTCPServer(t, fallback)

	client, err := authz.Dial(udsPath, fallbackTarget)
	if err != nil {
		t.Fatalf("Dial failed: %v", err)
	}
	defer client.Close()

	// Act
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = client.CheckPermission(ctx, &iamv1.CheckPermissionRequest{
		ProjectId: "project-1", Principal: principal(), PermissionKey: "application.deploy",
	})

	// Assert
	if err != nil {
		t.Fatalf("CheckPermission failed: %v", err)
	}
	if !primary.called {
		t.Fatalf("expected primary (UDS) server to be called")
	}
	if fallback.called {
		t.Fatalf("expected fallback server NOT to be called when UDS is reachable")
	}
}

func TestDial_udsUnreachable_fallsBackToDirectTarget(t *testing.T) {
	// Arrange: point udsPath at a socket file that was never listened on
	fallback := &markerServer{name: "fallback"}
	unreachableUDSPath := filepath.Join(t.TempDir(), "does-not-exist.sock")
	fallbackTarget := startTCPServer(t, fallback)

	client, err := authz.Dial(unreachableUDSPath, fallbackTarget)
	if err != nil {
		t.Fatalf("Dial failed: %v", err)
	}
	defer client.Close()

	// Act
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = client.CheckPermission(ctx, &iamv1.CheckPermissionRequest{
		ProjectId: "project-1", Principal: principal(), PermissionKey: "application.deploy",
	})

	// Assert
	if err != nil {
		t.Fatalf("CheckPermission via fallback failed: %v", err)
	}
	if !fallback.called {
		t.Fatalf("expected fallback server to be called when UDS is unreachable")
	}
}

// TestDial_udsReachable_recordsBackendMetricUDS proves Dial reports which
// backend it resolved to via minerva.authz.client.backend (design doc 8章,
// ADR-0012's fallback rate metric) - here, the primary UDS path.
func TestDial_udsReachable_recordsBackendMetricUDS(t *testing.T) {
	// Arrange
	udsAttrs := attribute.NewSet(attribute.String("backend", "uds"))
	before := backendCount(t, udsAttrs)
	udsPath := startUnixServer(t, &markerServer{name: "primary"})
	fallbackTarget := startTCPServer(t, &markerServer{name: "fallback"})

	// Act
	client, err := authz.Dial(udsPath, fallbackTarget)
	if err != nil {
		t.Fatalf("Dial failed: %v", err)
	}
	defer client.Close()

	// Assert
	if after := backendCount(t, udsAttrs); after != before+1 {
		t.Fatalf("expected uds backend counter to increase by 1, got %d -> %d", before, after)
	}
}

// TestDial_udsUnreachable_recordsBackendMetricFallback mirrors
// TestDial_udsReachable_recordsBackendMetricUDS for the fallback path.
func TestDial_udsUnreachable_recordsBackendMetricFallback(t *testing.T) {
	// Arrange
	fallbackAttrs := attribute.NewSet(attribute.String("backend", "fallback"))
	before := backendCount(t, fallbackAttrs)
	unreachableUDSPath := filepath.Join(t.TempDir(), "does-not-exist.sock")
	fallbackTarget := startTCPServer(t, &markerServer{name: "fallback"})

	// Act
	client, err := authz.Dial(unreachableUDSPath, fallbackTarget)
	if err != nil {
		t.Fatalf("Dial failed: %v", err)
	}
	defer client.Close()

	// Assert
	if after := backendCount(t, fallbackAttrs); after != before+1 {
		t.Fatalf("expected fallback backend counter to increase by 1, got %d -> %d", before, after)
	}
}

// TestDial_recordsClientSpanForCheckPermission proves Dial's connection is
// instrumented with an OTel client StatsHandler (design doc 5章): a
// CheckPermission call must produce a client span on the process-global
// TracerProvider, the same one every cmd/*/main.go installs via
// pkg/observability.Init. Without this, an authz check made through
// pkg/authz.Dial (the shared client every service uses) would be invisible
// in traces even though the server side is instrumented.
func TestDial_recordsClientSpanForCheckPermission(t *testing.T) {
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

	backend := &markerServer{name: "backend"}
	fallbackTarget := startTCPServer(t, backend)
	unreachableUDSPath := filepath.Join(t.TempDir(), "does-not-exist.sock")

	client, err := authz.Dial(unreachableUDSPath, fallbackTarget)
	if err != nil {
		t.Fatalf("Dial failed: %v", err)
	}
	defer client.Close()

	// Act
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.CheckPermission(ctx, &iamv1.CheckPermissionRequest{
		ProjectId: "project-1", Principal: principal(), PermissionKey: "application.deploy",
	}); err != nil {
		t.Fatalf("CheckPermission failed: %v", err)
	}

	// Assert
	var clientSpans int
	for _, span := range exporter.GetSpans() {
		if span.SpanKind == trace.SpanKindClient {
			clientSpans++
		}
	}
	if clientSpans == 0 {
		t.Fatal("expected at least one client span recorded for the CheckPermission call, got none")
	}
}

func principal() *iamv1.Principal {
	return &iamv1.Principal{
		PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER,
		PrincipalId:   "user-1",
	}
}

// TestClient_nodeAgentStopsAfterDial_fallsBackPerCall proves the fallback is
// decided per RPC (IMP-29): a Node Agent that was reachable at Dial time and
// is then stopped must not take authorization down with it.
func TestClient_nodeAgentStopsAfterDial_fallsBackPerCall(t *testing.T) {
	// Arrange
	udsPath := filepath.Join(t.TempDir(), "authz.sock")
	listener, err := net.Listen("unix", udsPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	primary := &markerServer{name: "primary"}
	primaryServer := grpc.NewServer()
	iamv1.RegisterIamAuthzServiceServer(primaryServer, primary)
	go func() { _ = primaryServer.Serve(listener) }()
	fallback := &markerServer{name: "fallback"}
	fallbackTarget := startTCPServer(t, fallback)

	client, err := authz.Dial(udsPath, fallbackTarget)
	if err != nil {
		t.Fatalf("Dial failed: %v", err)
	}
	defer client.Close()
	primaryServer.Stop()

	// Act
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = client.CheckPermission(ctx, &iamv1.CheckPermissionRequest{
		ProjectId: "project-1", Principal: principal(), PermissionKey: "application.deploy",
	})

	// Assert
	if err != nil {
		t.Fatalf("CheckPermission after Node Agent stop failed: %v", err)
	}
	if !fallback.called {
		t.Fatalf("expected fallback server to be called after the Node Agent stopped")
	}
}
