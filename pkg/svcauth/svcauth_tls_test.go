package svcauth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"

	"github.com/lon9/minerva/pkg/platformtls"
	"github.com/lon9/minerva/pkg/platformtls/platformtlstest"
	"github.com/lon9/minerva/pkg/svcauth"
)

// A workload cluster's controller fetches its token over HTTPS and calls the Platform over TLS gRPC,
// both certified by the installation's private CA.
func TestDial_withAPrivateCAFetchesTheTokenAndCallsOverTLS(t *testing.T) {
	// Arrange
	hydra, caFile := platformtlstest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-tls", "token_type": "Bearer", "expires_in": 3600})
	}))
	var authorization []string
	addr := platformtlstest.GRPC(t, hydra, func(s *grpc.Server) { healthpb.RegisterHealthServer(s, health.NewServer()) },
		grpc.UnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			md, _ := metadata.FromIncomingContext(ctx)
			authorization = md.Get("authorization")
			return handler(ctx, req)
		}))
	trust, err := platformtls.Load(caFile)
	if err != nil {
		t.Fatal(err)
	}

	// Act
	conn, err := svcauth.Dial(trust.Context(context.Background()), addr, hydra.URL, "id", "secret", "minerva-gateway", trust.DialOptions()...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})

	// Assert
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(authorization) != 1 || authorization[0] != "Bearer tok-tls" {
		t.Errorf("authorization = %v", authorization)
	}
}
