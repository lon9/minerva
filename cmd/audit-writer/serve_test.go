package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/resolver"
	"google.golang.org/grpc/resolver/manual"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/grpcserve"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

const testTimeout = 5 * time.Second

func testConfig() config {
	return config{GRPCMaxConnectionAge: 5 * time.Minute, ShutdownTimeout: testTimeout}
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = lis.Close() })
	return lis
}

func dialIngest(t *testing.T, addr string) auditv1.AuditIngestServiceClient {
	t.Helper()
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return auditv1.NewAuditIngestServiceClient(conn)
}

// stubIngest answers every RecordEvents with a fixed result, so the test can
// tell the server routes calls to the handler it was given.
type stubIngest struct {
	auditv1.UnimplementedAuditIngestServiceServer
}

func (stubIngest) RecordEvents(_ context.Context, req *auditv1.RecordEventsRequest) (*auditv1.RecordEventsResponse, error) {
	results := make([]*auditv1.EventResult, len(req.GetEvents()))
	for i, e := range req.GetEvents() {
		results[i] = &auditv1.EventResult{AuditEventId: e.GetAuditEventId(), Status: auditv1.EventStatus_EVENT_STATUS_ACCEPTED}
	}
	return &auditv1.RecordEventsResponse{Results: results}, nil
}

// allowAll stands in for the auth interceptor in tests about something else.
func allowAll(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	return handler(ctx, req)
}

// countingIngest counts the RecordEvents calls that reach the handler.
type countingIngest struct {
	auditv1.UnimplementedAuditIngestServiceServer
	calls atomic.Int32
}

func (c *countingIngest) RecordEvents(context.Context, *auditv1.RecordEventsRequest) (*auditv1.RecordEventsResponse, error) {
	c.calls.Add(1)
	return &auditv1.RecordEventsResponse{}, nil
}

// Fail closed by construction: there is no way to build the ingest server
// without saying who may call it.
func TestNewGRPCServerRequiresAnAuthInterceptor(t *testing.T) {
	// Arrange / Act
	defer func() {
		// Assert
		if recover() == nil {
			t.Fatal("newGRPCServer without an auth interceptor did not panic")
		}
	}()
	newGRPCServer(testConfig(), stubIngest{}, nil)
}

func TestNewGRPCServerRequiresAnIngestHandler(t *testing.T) {
	// Arrange / Act
	defer func() {
		// Assert: grpc-go skips its interface check for a nil handler, so the
		// first call would panic instead of the constructor.
		if recover() == nil {
			t.Fatal("newGRPCServer without an ingest handler did not panic")
		}
	}()
	newGRPCServer(testConfig(), nil, allowAll)
}

// The auth interceptor is unary. A streaming RPC added to the service later
// would bypass it, so streams are refused until someone gives them their own
// authentication on purpose.
func TestIngestServerRefusesStreamsByDefault(t *testing.T) {
	// Arrange
	called := false

	// Act
	err := denyStreams(nil, nil, &grpc.StreamServerInfo{FullMethod: "/paas.audit.v1.AuditIngestService/Future"}, func(any, grpc.ServerStream) error {
		called = true
		return nil
	})

	// Assert
	if status.Code(err) != codes.PermissionDenied || called {
		t.Fatalf("stream = %v (handler called: %v), want PermissionDenied without reaching the handler", err, called)
	}
}

func TestIngestServerRunsTheAuthInterceptorBeforeTheHandler(t *testing.T) {
	// Arrange
	deny := func(context.Context, any, *grpc.UnaryServerInfo, grpc.UnaryHandler) (any, error) {
		return nil, status.Error(codes.Unauthenticated, "no credentials")
	}
	handler := &countingIngest{}
	lis := listen(t)
	srv := newGRPCServer(testConfig(), handler, deny)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	client := dialIngest(t, lis.Addr().String())
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()

	// Act
	_, err := client.RecordEvents(ctx, &auditv1.RecordEventsRequest{Events: []*auditv1.AuditEvent{{AuditEventId: "E1"}}})

	// Assert
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("RecordEvents = %v, want Unauthenticated from the interceptor", err)
	}
	if got := handler.calls.Load(); got != 0 {
		t.Fatalf("handler ran %d times for a refused call, want 0", got)
	}
}

func TestIngestServiceRoutesCallsToTheGivenHandler(t *testing.T) {
	// Arrange
	lis := listen(t)
	srv := newGRPCServer(testConfig(), stubIngest{}, allowAll)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	client := dialIngest(t, lis.Addr().String())
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()

	// Act
	resp, err := client.RecordEvents(ctx, &auditv1.RecordEventsRequest{Events: []*auditv1.AuditEvent{{AuditEventId: "E1"}}})

	// Assert
	if err != nil {
		t.Fatalf("RecordEvents: %v", err)
	}
	if got := resp.GetResults(); len(got) != 1 || got[0].GetAuditEventId() != "E1" || got[0].GetStatus() != auditv1.EventStatus_EVENT_STATUS_ACCEPTED {
		t.Fatalf("results = %v, want E1 ACCEPTED from the handler", got)
	}
}

func TestServeDrainsInFlightCallsBeforeReturning(t *testing.T) {
	// Arrange: a call that is in flight when shutdown starts.
	entered := make(chan struct{})
	release := make(chan struct{})
	lis := listen(t)
	srv := newGRPCServer(testConfig(), auditv1.UnimplementedAuditIngestServiceServer{}, allowAll, grpc.UnaryInterceptor(
		func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, h grpc.UnaryHandler) (any, error) {
			close(entered)
			<-release
			return h(ctx, req)
		}))
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- grpcserve.Serve(ctx, srv, lis, testTimeout) }()
	client := dialIngest(t, lis.Addr().String())
	callDone := make(chan error, 1)
	go func() {
		_, err := client.RecordEvents(context.Background(), &auditv1.RecordEventsRequest{})
		callDone <- err
	}()
	<-entered

	// Act: shutdown is requested while the call is still running.
	cancel()

	// Assert: serve keeps waiting for the call...
	select {
	case err := <-served:
		t.Fatalf("serve returned (%v) while a call was still in flight", err)
	case <-time.After(300 * time.Millisecond):
	}
	// ...and returns cleanly once the call finished.
	close(release)
	if err := <-callDone; status.Code(err) != codes.Unimplemented {
		t.Fatalf("in-flight call err = %v, want it to complete (Unimplemented)", err)
	}
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("serve = %v, want nil after a clean drain", err)
		}
	case <-time.After(testTimeout):
		t.Fatal("serve did not return after the in-flight call finished")
	}
}

func TestServeStopsForcefullyWhenTheDrainExceedsTheTimeout(t *testing.T) {
	// Arrange: a call that never finishes.
	entered := make(chan struct{})
	lis := listen(t)
	srv := newGRPCServer(testConfig(), auditv1.UnimplementedAuditIngestServiceServer{}, allowAll, grpc.UnaryInterceptor(
		func(ctx context.Context, _ any, _ *grpc.UnaryServerInfo, _ grpc.UnaryHandler) (any, error) {
			close(entered)
			<-ctx.Done() // released only when the server force-closes the stream
			return nil, ctx.Err()
		}))
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- grpcserve.Serve(ctx, srv, lis, 200*time.Millisecond) }()
	client := dialIngest(t, lis.Addr().String())
	go func() { _, _ = client.RecordEvents(context.Background(), &auditv1.RecordEventsRequest{}) }()
	<-entered

	// Act
	cancel()

	// Assert: it gives up on the stuck call and reports that the drain was cut.
	select {
	case err := <-served:
		if !errors.Is(err, grpcserve.ErrDrainTimedOut) {
			t.Fatalf("serve = %v, want grpcserve.ErrDrainTimedOut", err)
		}
	case <-time.After(testTimeout):
		t.Fatal("serve never returned despite the drain timeout")
	}
}

func TestServeReturnsWhenTheListenerFails(t *testing.T) {
	// Arrange
	lis := listen(t)
	_ = lis.Close()
	srv := newGRPCServer(testConfig(), auditv1.UnimplementedAuditIngestServiceServer{}, allowAll)

	// Act
	err := grpcserve.Serve(context.Background(), srv, lis, testTimeout)

	// Assert
	if err == nil {
		t.Fatal("serve on a closed listener returned nil")
	}
}

func TestServerRecyclesConnectionsSoClientsFollowWriterScaling(t *testing.T) {
	// Arrange: grpc-go's DNS resolver only re-resolves when a connection is
	// lost, so without MaxConnectionAge a client never learns about a new
	// writer replica (ADR-0048「実装着手前の検証項目」).
	cfg := testConfig()
	cfg.GRPCMaxConnectionAge = 300 * time.Millisecond
	lis := listen(t)
	srv := newGRPCServer(cfg, auditv1.UnimplementedAuditIngestServiceServer{}, allowAll)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	var reResolves atomic.Int64
	rb := manual.NewBuilderWithScheme("auditwriter")
	rb.ResolveNowCallback = func(resolver.ResolveNowOptions) { reResolves.Add(1) }
	rb.InitialState(resolver.State{Addresses: []resolver.Address{{Addr: lis.Addr().String()}}})
	conn, err := grpc.NewClient(rb.Scheme()+":///writer",
		grpc.WithResolvers(rb), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	_, _ = auditv1.NewAuditIngestServiceClient(conn).RecordEvents(ctx, &auditv1.RecordEventsRequest{})

	// Act / Assert: the server closes the aged connection and the client re-resolves.
	deadline := time.Now().Add(testTimeout)
	for reResolves.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("client never re-resolved: the server does not recycle connections")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestMetricsMuxServesPrometheusMetrics(t *testing.T) {
	// Arrange
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)

	// Act
	newMetricsMux(false).ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics = %d, want 200", rec.Code)
	}
}

// TestMetricsMuxPprofDisabledByDefaultReturns404 proves /debug/pprof/ is not
// reachable unless newMetricsMux is explicitly told to mount it (2026-09-26
// perf-testing decision: opt-in only, since it reveals runtime internals).
func TestMetricsMuxPprofDisabledByDefaultReturns404(t *testing.T) {
	// Arrange
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)

	// Act
	newMetricsMux(false).ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /debug/pprof/ = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

// TestMetricsMuxPprofEnabledServesIndex proves passing true mounts
// /debug/pprof/ via observability.MountPprof.
func TestMetricsMuxPprofEnabledServesIndex(t *testing.T) {
	// Arrange
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)

	// Act
	newMetricsMux(true).ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /debug/pprof/ = %d, want %d", rec.Code, http.StatusOK)
	}
}
