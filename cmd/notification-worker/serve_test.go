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
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/grpcserve"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

func testConfig() config {
	return config{GRPCMaxConnectionAge: time.Minute}
}

// allowAll stands in for the auth interceptor in tests about something else.
func allowAll(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	return handler(ctx, req)
}

// countingIngest counts the PublishEvents calls that reach the handler.
type countingIngest struct {
	notificationv1.UnimplementedNotificationIngestServiceServer
	calls atomic.Int32
}

func (c *countingIngest) PublishEvents(context.Context, *notificationv1.PublishEventsRequest) (*notificationv1.PublishEventsResponse, error) {
	c.calls.Add(1)
	return &notificationv1.PublishEventsResponse{}, nil
}

// Fail closed by construction: there is no way to build the ingest server
// without saying who may call it.
func TestNewGRPCServerRequiresAnAuthInterceptor(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("newGRPCServer without an auth interceptor did not panic")
		}
	}()
	newGRPCServer(testConfig(), notificationv1.UnimplementedNotificationIngestServiceServer{}, nil)
}

func TestNewGRPCServerPanicsWithoutAnIngestHandler(t *testing.T) {
	// Arrange
	defer func() {
		// Assert: grpc-go skips its interface check for a nil handler, so the
		// first call would panic instead of the constructor.
		if recover() == nil {
			t.Fatal("newGRPCServer(nil) did not panic")
		}
	}()

	// Act
	newGRPCServer(testConfig(), nil, allowAll)
}

// The auth interceptor is unary. A streaming RPC added to the service later
// would bypass it, so streams are refused until someone gives them their own
// authentication on purpose.
func TestIngestServerRefusesStreamsByDefault(t *testing.T) {
	called := false
	err := denyStreams(nil, nil, &grpc.StreamServerInfo{FullMethod: "/paas.notification.v1.NotificationIngestService/Future"}, func(any, grpc.ServerStream) error {
		called = true
		return nil
	})
	if status.Code(err) != codes.PermissionDenied || called {
		t.Fatalf("stream = %v (handler called: %v), want PermissionDenied without reaching the handler", err, called)
	}
}

func TestIngestServerRunsTheAuthInterceptorBeforeTheHandler(t *testing.T) {
	deny := func(context.Context, any, *grpc.UnaryServerInfo, grpc.UnaryHandler) (any, error) {
		return nil, status.Error(codes.Unauthenticated, "no credentials")
	}
	handler := &countingIngest{}
	lis := listenLocal(t)
	srv := newGRPCServer(testConfig(), handler, deny)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	client := notificationv1.NewNotificationIngestServiceClient(dial(t, lis.Addr().String()))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := client.PublishEvents(ctx, &notificationv1.PublishEventsRequest{})
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("PublishEvents = %v, want Unauthenticated from the interceptor", err)
	}
	if got := handler.calls.Load(); got != 0 {
		t.Fatalf("handler ran %d times for a refused call, want 0", got)
	}
}

func listenLocal(t *testing.T) net.Listener {
	t.Helper()
	lis, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = lis.Close() })
	return lis
}

// freeAddr returns a 127.0.0.1 address that was free a moment ago.
func freeAddr(t *testing.T) string {
	t.Helper()
	lis := listenLocal(t)
	addr := lis.Addr().String()
	_ = lis.Close()
	return addr
}

func dial(t *testing.T, addr string) *grpc.ClientConn {
	t.Helper()
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestServeRoutesToTheGivenIngestHandler(t *testing.T) {
	// Arrange: the generated Unimplemented handler, since it has no real
	// ingest logic behind it in this test.
	srv := newGRPCServer(testConfig(), notificationv1.UnimplementedNotificationIngestServiceServer{}, allowAll)
	lis := listenLocal(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- grpcserve.Serve(ctx, srv, lis, 5*time.Second) }()
	client := notificationv1.NewNotificationIngestServiceClient(dial(t, lis.Addr().String()))

	// Act
	_, err := client.PublishEvents(context.Background(), &notificationv1.PublishEventsRequest{})
	cancel()

	// Assert: Unimplemented, not some connection-level error, proves the call
	// reached the registered handler.
	if status.Code(err) != codes.Unimplemented {
		t.Fatalf("PublishEvents error = %v, want codes.Unimplemented", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve = %v, want nil after a graceful shutdown", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not return after shutdown was requested")
	}
}

func TestServeForcesAShutdownWhenTheDrainTimesOut(t *testing.T) {
	// Arrange: a handler that blocks until told to finish, so shutdown's grace
	// period expires while a call is still in flight.
	release := make(chan struct{})
	srv := newGRPCServer(testConfig(), blockingIngest{release: release}, allowAll)
	lis := listenLocal(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- grpcserve.Serve(ctx, srv, lis, 200*time.Millisecond) }()
	client := notificationv1.NewNotificationIngestServiceClient(dial(t, lis.Addr().String()))
	callDone := make(chan error, 1)
	go func() {
		_, err := client.PublishEvents(context.Background(), &notificationv1.PublishEventsRequest{})
		callDone <- err
	}()
	time.Sleep(50 * time.Millisecond) // let the call actually start

	// Act
	cancel()

	// Assert
	select {
	case err := <-done:
		if !errors.Is(err, grpcserve.ErrDrainTimedOut) {
			t.Fatalf("serve = %v, want grpcserve.ErrDrainTimedOut", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return after the drain timeout")
	}
	close(release)
	<-callDone
}

// blockingIngest blocks PublishEvents until release is closed, to exercise
// serve's forced-shutdown path.
type blockingIngest struct {
	notificationv1.UnimplementedNotificationIngestServiceServer
	release <-chan struct{}
}

func (b blockingIngest) PublishEvents(ctx context.Context, _ *notificationv1.PublishEventsRequest) (*notificationv1.PublishEventsResponse, error) {
	select {
	case <-b.release:
	case <-ctx.Done():
	}
	return &notificationv1.PublishEventsResponse{}, nil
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
