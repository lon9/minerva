package dial

import (
	"context"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
)

// An https endpoint must verify the server against the system roots: a certificate they do not
// know (httptest's) is refused, which also proves the connection is not plaintext.
func TestDial_httpsEndpointVerifiesTheServerCertificate(t *testing.T) {
	// Arrange
	ts := httptest.NewTLSServer(nil)
	cert := ts.TLS.Certificates[0]
	ts.Close()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer(grpc.Creds(credentials.NewServerTLSFromCert(&cert)))
	healthpb.RegisterHealthServer(srv, health.NewServer())
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	conn, err := Dial(Config{Endpoint: "https://" + lis.Addr().String(), StaticToken: "token"})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Act
	_, err = healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})

	// Assert
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("code = %v (%v), want Unavailable from certificate verification", status.Code(err), err)
	}
	if msg := status.Convert(err).Message(); !strings.Contains(msg, "certificate") {
		t.Errorf("message = %q, want it to name the certificate", msg)
	}
}
