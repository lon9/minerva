package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"net"
	"net/http"
	"testing"
	"time"

	tcvalkey "github.com/testcontainers/testcontainers-go/modules/valkey"

	"github.com/lon9/minerva/db/dbtest"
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

// startValkey starts a disposable Valkey container and returns its host:port.
func startValkey(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	container, err := tcvalkey.Run(ctx, "valkey/valkey:9-alpine")
	if err != nil {
		t.Fatalf("start valkey container: %v", err)
	}
	t.Cleanup(func() {
		if err := container.Terminate(context.Background()); err != nil {
			t.Logf("terminate valkey container: %v", err)
		}
	})
	endpoint, err := container.Endpoint(ctx, "")
	if err != nil {
		t.Fatalf("valkey endpoint: %v", err)
	}
	return endpoint
}

// Only one test may reach observability.Init in this binary: it installs the
// process-global MeterProvider.
func TestRunServesThenShutsDownCleanlyWhenTheContextIsCancelled(t *testing.T) {
	// Arrange: a real Valkey (connected to eagerly) and a real Postgres (the
	// login provider seed and validation read it at boot); Hydra and the authz
	// service are only dialed lazily, so run can start without them.
	addr := freeAddr(t)
	platformAddr := freeAddr(t)
	// The status listeners re-verify the caller's token (ADR-0141); the JWKS is fetched lazily, so an
	// unreachable URL is enough for a process that is never called.
	t.Setenv("IAM_ADMIN_JWKS_URL", "http://127.0.0.1:1/jwks.json")
	t.Setenv("IAM_ADMIN_JWT_ISSUER", "http://127.0.0.1:1/")
	t.Setenv("IAM_ADMIN_JWT_AUDIENCE", "minerva-gateway")
	t.Setenv("IAM_ADMIN_DATABASE_URL", dbtest.NewPostgres(t).Config().ConnString())
	t.Setenv("IAM_ADMIN_TEST_MASTER_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	t.Setenv("IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF", "k1=env:IAM_ADMIN_TEST_MASTER_KEY")
	t.Setenv("IAM_ADMIN_VALKEY_ADDR", startValkey(t))
	t.Setenv("IAM_ADMIN_HYDRA_ADMIN_URL", "http://127.0.0.1:1")
	t.Setenv("IAM_ADMIN_LOGIN_REDIRECT_URL", "http://127.0.0.1/iam/login/callback")
	t.Setenv("IAM_ADMIN_HTTP_ADDR", addr)
	t.Setenv("IAM_ADMIN_PLATFORM_HTTP_ADDR", platformAddr)
	t.Setenv("IAM_ADMIN_SHUTDOWN_TIMEOUT", "5s")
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
}

// TestIamHydraTokenURL guards the fix for "caller: missing
// X-Minerva-Principal-Id header": dialServiceOperator/
// dialOrganizationPlatformAdmin must derive IAM Admin's own Hydra token
// endpoint from HydraPublicURL, since IAM Admin (unlike cmd/project-admin/
// cmd/notification-worker) has no separate HydraTokenURL config field.
// pkg/svcauth's own tests cover the shared Client Credentials Grant/
// PerRPCCredentials behavior this feeds into.
func TestIamHydraTokenURL(t *testing.T) {
	if got, want := iamHydraTokenURL(config{HydraPublicURL: "http://hydra:4444"}), "http://hydra:4444/oauth2/token"; got != want {
		t.Errorf("iamHydraTokenURL() = %q, want %q", got, want)
	}
}

func TestIamHydraTokenURL_TrimsTrailingSlashFromHydraPublicURL(t *testing.T) {
	if got, want := iamHydraTokenURL(config{HydraPublicURL: "http://hydra:4444/"}), "http://hydra:4444/oauth2/token"; got != want {
		t.Errorf("iamHydraTokenURL() = %q, want %q (a trailing slash on HydraPublicURL must not produce a doubled slash)", got, want)
	}
}
