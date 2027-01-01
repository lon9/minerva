package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	organizationdbtest "github.com/lon9/minerva/db/organization/dbtest"
	"github.com/lon9/minerva/pkg/observability"
)

// newFakeJWKSServer stands in for Hydra's JWKS endpoint (ORGANIZATION_ADMIN_JWKS_URL):
// PlatformHTTPAddr's token verifier (platform_auth.go, ADR-0049 Decision 3)
// fetches its key set at startup regardless of whether this test ever
// presents a token, so run must have somewhere reachable to fetch an
// (empty, here) JWKS document from - mirrors cmd/audit-writer/main_test.go's
// fuller testIdP, minus the signing key this test never needs.
func newFakeJWKSServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"keys":[]}`))
	}))
	t.Cleanup(server.Close)
	return server
}

// freeAddr returns a 127.0.0.1 address that was free a moment ago.
func freeAddr(t *testing.T) string {
	t.Helper()
	lis, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := lis.Addr().String()
	_ = lis.Close()
	return addr
}

// Only one test may reach observability.Init in this binary: it installs the
// process-global MeterProvider.
func TestRunServesThenShutsDownCleanlyWhenTheContextIsCancelled(t *testing.T) {
	// Arrange: a real Postgres. Unlike cmd/project-admin, no other dependency
	// (IAM, Hydra, authz) needs to be reachable at all: with audit and
	// notifications left off, run makes no outbound call.
	pool := organizationdbtest.NewPostgres(t)
	addr := freeAddr(t)
	platformAddr := freeAddr(t)
	jwks := newFakeJWKSServer(t)
	t.Setenv("ORGANIZATION_ADMIN_DATABASE_URL", pool.Config().ConnString())
	t.Setenv("ORGANIZATION_ADMIN_HTTP_ADDR", addr)
	t.Setenv("ORGANIZATION_ADMIN_PLATFORM_HTTP_ADDR", platformAddr)
	t.Setenv("ORGANIZATION_ADMIN_JWKS_URL", jwks.URL)
	t.Setenv("ORGANIZATION_ADMIN_JWT_ISSUER", jwks.URL+"/")
	t.Setenv("ORGANIZATION_ADMIN_JWT_AUDIENCE", "minerva-gateway")
	t.Setenv("ORGANIZATION_ADMIN_SHUTDOWN_TIMEOUT", "5s")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var logs bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- run(ctx, observability.NewLogger(&logs)) }()

	// Act: wait until it serves, then ask it to stop the way SIGTERM does.
	var status int
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if resp, err := http.Get("http://" + addr + "/metrics"); err == nil {
			_ = resp.Body.Close()
			status = resp.StatusCode
			break
		}
		select {
		case err := <-done:
			t.Fatalf("run returned before serving: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
	}
	cancel()

	// Assert
	if status != http.StatusOK {
		t.Fatalf("GET /metrics = %d, want 200", status)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run = %v, want nil after a graceful shutdown", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("run did not return after its context was cancelled")
	}
	for _, a := range []string{addr, platformAddr} {
		if conn, err := net.DialTimeout("tcp4", a, time.Second); err == nil {
			_ = conn.Close()
			t.Errorf("%s still accepts connections after run returned", a)
		}
	}
	if strings.Contains(logs.String(), "organization_test:organization_test@") {
		t.Fatalf("logs leak a connection string: %s", logs.String())
	}
}
