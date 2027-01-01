package dial

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"syscall"
	"testing"
	"time"

	"golang.org/x/oauth2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/lon9/minerva/sdk/go/auth"
)

// newBufconnServer starts an in-memory gRPC server exposing the standard
// health service and records the "authorization" metadata seen on each
// unary call - mirrors sdk/go/client_test.go's helper of the same name,
// since both packages exercise the same bearer-token attachment mechanic.
func newBufconnServer(t *testing.T) (dialer func(context.Context, string) (net.Conn, error), gotAuth *[]string) {
	t.Helper()

	lis := bufconn.Listen(1024 * 1024)
	var recorded []string
	srv := grpc.NewServer(grpc.UnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if md, ok := metadata.FromIncomingContext(ctx); ok {
			recorded = md.Get("authorization")
		}
		return handler(ctx, req)
	}))
	healthpb.RegisterHealthServer(srv, health.NewServer())

	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	return func(ctx context.Context, _ string) (net.Conn, error) {
		return lis.DialContext(ctx)
	}, &recorded
}

func TestDial_AttachesBearerTokenToOutgoingRequests(t *testing.T) {
	// Arrange
	dialer, gotAuth := newBufconnServer(t)
	ctx := context.Background()

	conn, err := Dial(Config{
		Endpoint:    "passthrough:///bufnet",
		StaticToken: "test-token",
		DialOpts:    []grpc.DialOption{grpc.WithContextDialer(dialer)},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	// Act
	_, err = healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})

	// Assert
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	want := []string{"Bearer test-token"}
	if len(*gotAuth) != 1 || (*gotAuth)[0] != want[0] {
		t.Errorf("server saw authorization metadata = %v, want %v", *gotAuth, want)
	}
}

func TestDial_OmitsAuthorizationHeaderWhenNoTokenConfigured(t *testing.T) {
	// Arrange
	dialer, gotAuth := newBufconnServer(t)
	ctx := context.Background()

	conn, err := Dial(Config{
		Endpoint: "passthrough:///bufnet",
		DialOpts: []grpc.DialOption{grpc.WithContextDialer(dialer)},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	// Act
	_, err = healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})

	// Assert
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(*gotAuth) != 0 {
		t.Errorf("server saw authorization metadata = %v, want none", *gotAuth)
	}
}

type stubTokenSource struct {
	token string
	err   error
	calls int
}

func (s *stubTokenSource) Token(ctx context.Context) (string, error) {
	s.calls++
	return s.token, s.err
}

func TestDial_WithTokenSource_AttachesResolvedTokenPerCall(t *testing.T) {
	// Arrange
	dialer, gotAuth := newBufconnServer(t)
	ctx := context.Background()
	ts := &stubTokenSource{token: "resolved-token"}

	conn, err := Dial(Config{
		Endpoint:    "passthrough:///bufnet",
		TokenSource: ts,
		DialOpts:    []grpc.DialOption{grpc.WithContextDialer(dialer)},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	// Act
	_, err = healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})

	// Assert
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	want := []string{"Bearer resolved-token"}
	if len(*gotAuth) != 1 || (*gotAuth)[0] != want[0] {
		t.Errorf("server saw authorization metadata = %v, want %v", *gotAuth, want)
	}
	if ts.calls != 1 {
		t.Errorf("TokenSource.Token called %d times, want 1 (resolved fresh per call)", ts.calls)
	}
}

func TestDial_WithTokenSource_ResolutionFailureMapsToUnauthenticated(t *testing.T) {
	// Arrange
	dialer, _ := newBufconnServer(t)
	ctx := context.Background()
	ts := &stubTokenSource{err: errors.New("refresh token expired")}

	conn, err := Dial(Config{
		Endpoint:    "passthrough:///bufnet",
		TokenSource: ts,
		DialOpts:    []grpc.DialOption{grpc.WithContextDialer(dialer)},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	// Act
	_, err = healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})

	// Assert
	if err == nil {
		t.Fatal("Check() with a failing TokenSource: want error, got nil")
	}
	if code := status.Code(err); code != codes.Unauthenticated {
		t.Errorf("status.Code(err) = %v, want %v", code, codes.Unauthenticated)
	}
}

func TestDial_RequiresEndpointOrDialOpts(t *testing.T) {
	// Act
	_, err := Dial(Config{})

	// Assert
	if err == nil {
		t.Fatal("Dial(Config{}) with no endpoint and no dial options: want error, got nil")
	}
}

// Server-streaming RPCs (workloads logs, notification watch) go through the
// stream interceptor chain, not the unary one: without a token there Traefik's
// ForwardAuth answers 401 before the request reaches the service.
func TestDial_AttachesBearerTokenToServerStreams(t *testing.T) {
	// Arrange
	lis := bufconn.Listen(1024 * 1024)
	var gotAuth []string
	srv := grpc.NewServer(grpc.StreamInterceptor(func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		if md, ok := metadata.FromIncomingContext(ss.Context()); ok {
			gotAuth = md.Get("authorization")
		}
		return handler(srv, ss)
	}))
	healthpb.RegisterHealthServer(srv, health.NewServer())
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	conn, err := Dial(Config{
		Endpoint:    "passthrough:///bufnet",
		StaticToken: "stream-token",
		DialOpts: []grpc.DialOption{grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		})},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	ctx := t.Context()

	// Act
	stream, err := healthpb.NewHealthClient(conn).Watch(ctx, &healthpb.HealthCheckRequest{})
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	if _, err := stream.Recv(); err != nil {
		t.Fatalf("Recv: %v", err)
	}

	// Assert
	if len(gotAuth) != 1 || gotAuth[0] != "Bearer stream-token" {
		t.Errorf("server saw authorization metadata = %v, want [Bearer stream-token]", gotAuth)
	}
}

func TestDial_WithTokenSource_StreamResolutionFailureMapsToUnauthenticated(t *testing.T) {
	// Arrange
	dialer, _ := newBufconnServer(t)
	conn, err := Dial(Config{
		Endpoint:    "passthrough:///bufnet",
		TokenSource: &stubTokenSource{err: errors.New("refresh failed")},
		DialOpts:    []grpc.DialOption{grpc.WithContextDialer(dialer)},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	// Act
	_, err = healthpb.NewHealthClient(conn).Watch(context.Background(), &healthpb.HealthCheckRequest{})

	// Assert
	if status.Code(err) != codes.Unauthenticated {
		t.Errorf("code = %v (%v), want Unauthenticated", status.Code(err), err)
	}
}

func TestDial_BoundsAUnaryCallWithNoDeadlineAgainstAnUnresponsiveServer(t *testing.T) {
	// Arrange: a server whose handler never answers until the test ends.
	lis := bufconn.Listen(1024 * 1024)
	release := make(chan struct{})
	srv := grpc.NewServer(grpc.UnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return handler(ctx, req)
	}))
	healthpb.RegisterHealthServer(srv, health.NewServer())
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(func() { close(release); srv.Stop() })

	conn, err := Dial(Config{
		Endpoint:    "passthrough:///bufnet",
		CallTimeout: 50 * time.Millisecond,
		DialOpts: []grpc.DialOption{grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		})},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	// Act
	start := time.Now()
	_, err = healthpb.NewHealthClient(conn).Check(context.Background(), &healthpb.HealthCheckRequest{})

	// Assert
	if status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("code = %v (err %v), want DeadlineExceeded", status.Code(err), err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("call returned after %v, want it bounded by the default deadline", elapsed)
	}
}

func TestDial_KeepsTheCallersOwnDeadline(t *testing.T) {
	// Arrange
	dialer, _ := newBufconnServer(t)
	conn, err := Dial(Config{
		Endpoint:    "passthrough:///bufnet",
		CallTimeout: time.Nanosecond, // would fail any call if it overrode the caller's deadline
		DialOpts:    []grpc.DialOption{grpc.WithContextDialer(dialer)},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Act
	_, err = healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})

	// Assert
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
}

// A token endpoint that cannot answer is not a rejected credential: reporting
// Unauthenticated would tell the user to log in again while the platform is
// starting.
func TestDial_WithTokenSource_AnUnreachableTokenEndpointIsNotUnauthenticated(t *testing.T) {
	retrieve := func(code int) error {
		return &oauth2.RetrieveError{Response: &http.Response{StatusCode: code}}
	}
	for name, tc := range map[string]struct {
		err  error
		want codes.Code
	}{
		"connection refused": {&url.Error{Op: "Post", URL: "http://hydra/oauth2/token", Err: syscall.ECONNREFUSED}, codes.Unavailable},
		"server error":       {retrieve(http.StatusServiceUnavailable), codes.Unavailable},
		"rate limited":       {retrieve(http.StatusTooManyRequests), codes.Unavailable},
		"deadline":           {&url.Error{Op: "Post", URL: "http://hydra/oauth2/token", Err: context.DeadlineExceeded}, codes.DeadlineExceeded},
		"canceled":           {context.Canceled, codes.Canceled},
		"rejected grant":     {retrieve(http.StatusBadRequest), codes.Unauthenticated},
		"rejected client":    {retrieve(http.StatusUnauthorized), codes.Unauthenticated},
		"no credentials":     {errors.New("no saved credentials"), codes.Unauthenticated},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			ts := &stubTokenSource{err: fmt.Errorf("auth: refresh: %w", tc.err)}

			// Act
			_, err := withBearerToken(context.Background(), ts, "")

			// Assert
			if got := status.Code(err); got != tc.want {
				t.Errorf("code = %v, want %v (err %v)", got, tc.want, err)
			}
		})
	}
}

// A ServiceAccount's token source outlives the call that first used it: the
// default deadline cancels that call's context when it returns.
func TestDial_RenewsAnExpiredServiceAccountTokenOnLaterCalls(t *testing.T) {
	// Arrange
	tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"sa-token","expires_in":1}`))
	}))
	t.Cleanup(tokens.Close)
	dialer, _ := newBufconnServer(t)
	conn, err := Dial(Config{
		Endpoint:    "passthrough:///bufnet",
		TokenSource: &auth.Resolver{ServiceAccount: &auth.ServiceAccountConfig{ClientID: "id", ClientSecret: "secret", TokenURL: tokens.URL}},
		DialOpts:    []grpc.DialOption{grpc.WithContextDialer(dialer)},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	// Act & Assert
	for i := range 3 {
		if _, err := healthpb.NewHealthClient(conn).Check(context.Background(), &healthpb.HealthCheckRequest{}); err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
	}
}
