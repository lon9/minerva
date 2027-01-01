// Package platformtlstest serves TLS with a certificate only a private CA vouches for, so a test
// can show that a client reaches it exactly when it was given that CA.
package platformtlstest

import (
	"crypto/tls"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

// Server starts an HTTPS server with handler and returns it with the path of its CA file.
func Server(t testing.TB, handler http.Handler) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	caFile := filepath.Join(t.TempDir(), "ca.crt")
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(caFile, ca, 0o600); err != nil {
		t.Fatalf("write CA file: %v", err)
	}
	return srv, caFile
}

// GRPC serves TLS gRPC with srv's certificate, so the same CA file covers both. register adds the
// services; the address is 127.0.0.1:<port>.
func GRPC(t testing.TB, srv *httptest.Server, register func(*grpc.Server), opts ...grpc.ServerOption) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	opts = append(opts, grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: srv.TLS.Certificates, MinVersion: tls.VersionTLS12})))
	server := grpc.NewServer(opts...)
	register(server)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	return listener.Addr().String()
}
