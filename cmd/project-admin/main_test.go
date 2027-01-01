package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	projectdbtest "github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/pkg/observability"
)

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
	// Arrange: a real Postgres, and dependencies that are only dialed lazily
	// (IAM, Hydra, the authz service), so run can start without them.
	pool := projectdbtest.NewPostgres(t)
	addr := freeAddr(t)
	serviceOperatorAddr := freeAddr(t)
	// The status listeners re-verify the caller's token (ADR-0141); the JWKS is fetched lazily, so an
	// unreachable URL is enough for a process that is never called.
	t.Setenv("PROJECT_ADMIN_JWKS_URL", "http://127.0.0.1:1/jwks.json")
	t.Setenv("PROJECT_ADMIN_JWT_ISSUER", "http://127.0.0.1:1/")
	t.Setenv("PROJECT_ADMIN_JWT_AUDIENCE", "minerva-gateway")
	t.Setenv("PROJECT_ADMIN_DATABASE_URL", pool.Config().ConnString())
	t.Setenv("PROJECT_ADMIN_HTTP_ADDR", addr)
	t.Setenv("PROJECT_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", serviceOperatorAddr)
	t.Setenv("PROJECT_ADMIN_IAM_PLATFORM_ADMIN_ADDR", "127.0.0.1:1")
	t.Setenv("PROJECT_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR", "127.0.0.1:1")
	t.Setenv("PROJECT_ADMIN_HYDRA_TOKEN_URL", "http://127.0.0.1:1/oauth2/token")
	t.Setenv("PROJECT_ADMIN_HYDRA_CLIENT_ID", "project-service")
	t.Setenv("PROJECT_ADMIN_HYDRA_CLIENT_SECRET", "secret")
	t.Setenv("PROJECT_ADMIN_SHUTDOWN_TIMEOUT", "5s")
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
	for _, a := range []string{addr, serviceOperatorAddr} {
		if conn, err := net.DialTimeout("tcp4", a, time.Second); err == nil {
			_ = conn.Close()
			t.Errorf("%s still accepts connections after run returned", a)
		}
	}
	if strings.Contains(logs.String(), "project_test:project_test@") {
		t.Fatalf("logs leak a connection string: %s", logs.String())
	}
}

// The Hydra Client Credentials Grant/PerRPCCredentials plumbing
// dialIAMPlatformAdmin/dialOrganizationPlatformAdmin/dialServiceOperator use
// (audience=minerva-gateway, Project Admin's own registered trusted
// ServiceAccount) now lives in pkg/svcauth, which has its own tests; this
// package no longer hand-rolls it. See otel_client_test.go for coverage of
// these dialers' actual wiring (they exercise a real token endpoint).
