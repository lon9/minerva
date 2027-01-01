package grpcserve

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
)

const testTimeout = 5 * time.Second

func listen(t *testing.T) net.Listener {
	t.Helper()
	lis, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return lis
}

// startCall serves a server whose only call blocks until release is closed (or
// its stream is cut), makes that call, and returns once it is in flight.
func startCall(t *testing.T, shutdownTimeout time.Duration, release <-chan struct{}) (shutdown context.CancelFunc, served, call <-chan error) {
	t.Helper()
	entered := make(chan struct{})
	srv := grpc.NewServer(grpc.UnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, h grpc.UnaryHandler) (any, error) {
		close(entered)
		select {
		case <-release:
			return h(ctx, req)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}))
	healthpb.RegisterHealthServer(srv, health.NewServer())
	lis := listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	servedCh, callCh := make(chan error, 1), make(chan error, 1)
	go func() { servedCh <- Serve(ctx, srv, lis, shutdownTimeout) }()

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		_, err := healthpb.NewHealthClient(conn).Check(context.Background(), &healthpb.HealthCheckRequest{})
		callCh <- err
	}()
	select {
	case <-entered:
	case <-time.After(testTimeout):
		t.Fatal("the call never reached the server")
	}
	return cancel, servedCh, callCh
}

func receive(t *testing.T, ch <-chan error, what string) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(testTimeout):
		t.Fatalf("%s did not finish", what)
		return nil
	}
}

func TestServeLetsAnInFlightCallFinishOnShutdown(t *testing.T) {
	// Arrange
	release := make(chan struct{})
	shutdown, served, call := startCall(t, testTimeout, release)

	// Act
	shutdown()

	// Assert
	select {
	case err := <-served:
		t.Fatalf("Serve returned (%v) while a call was in flight", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if err := receive(t, call, "the call"); err != nil {
		t.Errorf("in-flight call = %v, want success", err)
	}
	if err := receive(t, served, "Serve"); err != nil {
		t.Errorf("Serve = %v, want nil after a clean drain", err)
	}
}

func TestServeCutsACallThatOutlastsTheShutdownTimeout(t *testing.T) {
	// Arrange
	shutdown, served, call := startCall(t, 100*time.Millisecond, nil)

	// Act
	shutdown()

	// Assert
	if err := receive(t, served, "Serve"); !errors.Is(err, ErrDrainTimedOut) {
		t.Errorf("Serve = %v, want ErrDrainTimedOut", err)
	}
	if err := receive(t, call, "the call"); status.Code(err) == codes.OK {
		t.Error("the cut call reported success")
	}
}

func TestServeReturnsWhenTheListenerFails(t *testing.T) {
	// Arrange
	lis := listen(t)
	_ = lis.Close()

	// Act
	err := Serve(context.Background(), grpc.NewServer(), lis, testTimeout)

	// Assert
	if err == nil {
		t.Fatal("Serve on a closed listener returned nil")
	}
}
