package platformtls_test

import (
	"context"
	"crypto/tls"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/oauth2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/platformtls"
)

// privateServer is an HTTPS server whose certificate only its own CA vouches for, and the
// path of a file holding that CA.
func privateServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(srv.Close)
	return srv, writeCA(t, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
}

func writeCA(t *testing.T, content []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func load(t *testing.T, path string) *platformtls.Trust {
	t.Helper()
	trust, err := platformtls.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return trust
}

func TestLoadWithoutAFileLeavesEveryConnectionAsItWas(t *testing.T) {
	// Act
	trust := load(t, "")

	// Assert
	if got := trust.DialOptions(); len(got) != 0 {
		t.Errorf("DialOptions = %d options, want none (in-cluster gRPC stays plaintext)", len(got))
	}
	ctx := context.Background()
	if trust.Context(ctx) != ctx {
		t.Error("Context must be returned unchanged")
	}
	if c := trust.HTTPClient(time.Second); c.Transport != nil || c.Timeout != time.Second {
		t.Errorf("HTTPClient = %+v, want the default transport with the timeout", c)
	}
}

func TestLoadRejectsAFileThatCannotEstablishTrust(t *testing.T) {
	for name, path := range map[string]string{
		"missing file":     filepath.Join(t.TempDir(), "nope.crt"),
		"no certificate":   writeCA(t, []byte("not a PEM")),
		"empty file":       writeCA(t, nil),
		"private key only": writeCA(t, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("x")})),
	} {
		if _, err := platformtls.Load(path); err == nil {
			t.Errorf("%s: Load succeeded, want an error", name)
		}
	}
}

func TestHTTPClientTrustsThePrivateCA(t *testing.T) {
	// Arrange
	srv, caFile := privateServer(t)

	// Act
	_, withoutCA := load(t, "").HTTPClient(5 * time.Second).Get(srv.URL)
	resp, withCA := load(t, caFile).HTTPClient(5 * time.Second).Get(srv.URL)

	// Assert
	if withoutCA == nil {
		t.Fatal("the server's certificate was accepted without its CA: this test proves nothing")
	}
	if withCA != nil {
		t.Fatalf("Get with the CA: %v", withCA)
	}
	_ = resp.Body.Close()
}

func TestContextMakesOAuth2FetchTokensThroughTheTrustingClient(t *testing.T) {
	// Arrange
	srv, caFile := privateServer(t)

	// Act
	ctx := load(t, caFile).Context(context.Background())
	client, ok := ctx.Value(oauth2.HTTPClient).(*http.Client)

	// Assert
	if !ok {
		t.Fatal("no oauth2.HTTPClient on the context")
	}
	if client.Timeout <= 0 {
		t.Error("a token request must be bounded")
	}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	_ = resp.Body.Close()
}

func TestDialOptionsSpeakTLSToAServerWithThePrivateCA(t *testing.T) {
	// Arrange: a TLS gRPC server using the same certificate as the HTTPS one.
	srv, caFile := privateServer(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: srv.TLS.Certificates})))
	healthpb.RegisterHealthServer(server, health.NewServer())
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	check := func(trust *platformtls.Trust) error {
		// As in the shared dialers: plaintext first, the trust's options after it.
		opts := append([]grpc.DialOption{grpc.WithTransportCredentials(insecure.NewCredentials())}, trust.DialOptions()...)
		conn, err := grpc.NewClient(listener.Addr().String(), opts...)
		if err != nil {
			return err
		}
		defer conn.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err = healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})
		return err
	}

	// Act
	plaintext := check(load(t, ""))
	trusted := check(load(t, caFile))

	// Assert
	if status.Code(plaintext) == codes.OK {
		t.Fatal("plaintext reached a TLS server")
	}
	if trusted != nil {
		t.Fatalf("Check with the CA: %v", trusted)
	}
}
