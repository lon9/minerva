package main

import (
	"context"
	"net"
	"path/filepath"
	"sync/atomic"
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

// fakeIamAuthzServer stands in for a real IAM Authz process reachable over
// TCP, the way IAM Authz actually is in both production and local dev
// (goreman starts it on IAM_AUTHZ_GRPC_ADDR, default localhost:9095).
type fakeIamAuthzServer struct {
	iamv1.UnimplementedIamAuthzServiceServer
	calls atomic.Int32
}

func (f *fakeIamAuthzServer) CheckPermission(_ context.Context, req *iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
	f.calls.Add(1)
	return &iamv1.CheckPermissionResponse{Allowed: req.PermissionKey == "application.deploy"}, nil
}

// startFakeBackend starts fakeIamAuthzServer on a real TCP listener and
// returns its address plus a cleanup func, registered via t.Cleanup.
func startFakeBackend(t *testing.T) (addr string, backend *fakeIamAuthzServer) {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}

	backend = &fakeIamAuthzServer{}
	s := grpc.NewServer()
	iamv1.RegisterIamAuthzServiceServer(s, backend)
	go func() { _ = s.Serve(lis) }()
	t.Cleanup(s.Stop)

	return lis.Addr().String(), backend
}

// TestBuildServer_ForwardsOverUnixSocketToBackend_AndCachesResult proves
// cmd/iam-nodeagent's own wiring - not services/iam/nodeagent.Server in
// isolation (already covered by services/iam/nodeagent/uds_test.go), but the
// process-level composition this binary is responsible for: env-driven
// config -> a real gRPC dial to the backend -> a real Unix Domain Socket
// listener with production-matching permissions -> the same
// IamAuthzService interface answering over it. This is the exact path
// pkg/authz.Dial expects to find in both production and local dev (design
// doc 6.3/6.6).
func TestBuildServer_ForwardsOverUnixSocketToBackend_AndCachesResult(t *testing.T) {
	backendAddr, backend := startFakeBackend(t)

	cfg := config{
		BackendAddr: backendAddr,
		SocketPath:  filepath.Join(t.TempDir(), "authz.sock"),
		CacheSize:   100_000,
		CacheTTL:    time.Minute,
	}

	s, lis, closeBackend, err := buildServer(cfg)
	if err != nil {
		t.Fatalf("buildServer: %v", err)
	}
	defer s.Stop()
	defer closeBackend()

	go func() { _ = s.Serve(lis) }()

	conn, err := grpc.NewClient("unix:"+cfg.SocketPath, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial node agent over unix socket: %v", err)
	}
	defer conn.Close()
	client := iamv1.NewIamAuthzServiceClient(conn)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	req := &iamv1.CheckPermissionRequest{
		ProjectId: "project-1",
		Principal: &iamv1.Principal{
			PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER,
			PrincipalId:   "user-1",
		},
		PermissionKey: "application.deploy",
	}

	resp, err := client.CheckPermission(ctx, req)
	if err != nil {
		t.Fatalf("CheckPermission (first call, expect cache miss -> forward): %v", err)
	}
	if !resp.Allowed {
		t.Fatal("expected allowed=true")
	}

	// Act again with the same key: should be served from the Node Agent's
	// L1 cache without forwarding to the backend a second time.
	if _, err := client.CheckPermission(ctx, req); err != nil {
		t.Fatalf("CheckPermission (second call, expect cache hit): %v", err)
	}

	if got := backend.calls.Load(); got != 1 {
		t.Errorf("backend was called %d times, want exactly 1 (second request should have hit the L1 cache)", got)
	}
}

// TestBuildServer_RecordsServerAndClientSpans proves buildServer's gRPC
// server (Node Agent's UDS listener) and its backend gRPC client (Node
// Agent -> IAM Authz) both carry OTel StatsHandlers (design doc 4/5章): a
// single CheckPermission call that misses the L1 cache must produce both a
// server span (incoming over the UDS) and a client span (outgoing to the
// backend) on the process-global TracerProvider - the trace that started at
// whichever service called into the Node Agent through pkg/authz.Dial must
// not go dark here.
func TestBuildServer_RecordsServerAndClientSpans(t *testing.T) {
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

	backendAddr, _ := startFakeBackend(t)
	cfg := config{
		BackendAddr: backendAddr,
		SocketPath:  filepath.Join(t.TempDir(), "authz.sock"),
		CacheSize:   100_000,
		CacheTTL:    time.Minute,
	}

	s, lis, closeBackend, err := buildServer(cfg)
	if err != nil {
		t.Fatalf("buildServer: %v", err)
	}
	defer s.Stop()
	defer closeBackend()
	go func() { _ = s.Serve(lis) }()

	conn, err := grpc.NewClient("unix:"+cfg.SocketPath, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial node agent over unix socket: %v", err)
	}
	defer conn.Close()
	client := iamv1.NewIamAuthzServiceClient(conn)

	// Act: a cache miss forces buildServer's server to call through to the
	// backend, exercising both StatsHandlers in one request.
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
	var serverSpans, clientSpans int
	for _, span := range exporter.GetSpans() {
		switch span.SpanKind {
		case trace.SpanKindServer:
			serverSpans++
		case trace.SpanKindClient:
			clientSpans++
		}
	}
	if serverSpans == 0 {
		t.Error("expected at least one server span for the incoming UDS request, got none")
	}
	if clientSpans == 0 {
		t.Error("expected at least one client span for the outgoing backend call, got none")
	}
}

// TestBuildServer_ReturnsErrorWhenSocketListenerFails guards against a
// broken SocketPath (e.g. a typo'd directory in local dev, or a hostPath
// mount that didn't materialize in production) silently leaving a dangling
// backend connection instead of failing fast.
func TestBuildServer_ReturnsErrorWhenSocketListenerFails(t *testing.T) {
	backendAddr, _ := startFakeBackend(t)

	cfg := config{
		BackendAddr: backendAddr,
		SocketPath:  filepath.Join(t.TempDir(), "no-such-dir", "authz.sock"),
		CacheSize:   100_000,
		CacheTTL:    time.Minute,
	}

	s, lis, closeBackend, err := buildServer(cfg)
	if err == nil {
		s.Stop()
		lis.Close()
		closeBackend()
		t.Fatal("expected an error for a socket path in a non-existent directory, got nil")
	}
	if s != nil || lis != nil || closeBackend != nil {
		t.Errorf("expected nil server/listener/closeBackend on error, got server=%v listener=%v closeBackend set=%t", s, lis, closeBackend != nil)
	}
}
