package traefik

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// TestForwardAuth_FailsClosedWhenIAMAuthzUnreachable guards
// docs/todo/iam-implementation-todo.md Phase 8's fail-closed requirement (design
// doc 3, 6.6章): if IAM Authz - the ForwardAuth backend - cannot be reached,
// Traefik must reject every request rather than let it through.
//
// It runs a real Traefik container loading this directory's actual
// middlewares.yml unmodified: its forwardAuth.address points at
// "iam-authz.iam.svc.cluster.local", a cluster-internal DNS name that
// cannot resolve outside a real cluster, which is exactly the unreachable
// condition being tested. A second, test-only dynamic config file wires a
// router through the middleware chain to a dummy backend that must never
// actually be reached.
func TestForwardAuth_FailsClosedWhenIAMAuthzUnreachable(t *testing.T) {
	ctx := context.Background()

	middlewaresYML, err := os.ReadFile("middlewares.yml")
	if err != nil {
		t.Fatalf("read middlewares.yml: %v", err)
	}

	routerYML := []byte(`
http:
  routers:
    fail-closed-test:
      rule: "PathPrefix(` + "`/`" + `)"
      entryPoints:
        - web
      service: dummy-backend
      middlewares:
        - minerva-forwardauth-chain
  services:
    dummy-backend:
      loadBalancer:
        servers:
          - url: "http://127.0.0.1:65535"
`)

	dynamicDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dynamicDir, "middlewares.yml"), middlewaresYML, 0o644); err != nil {
		t.Fatalf("write middlewares.yml fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dynamicDir, "router.yml"), routerYML, 0o644); err != nil {
		t.Fatalf("write router.yml fixture: %v", err)
	}

	req := testcontainers.ContainerRequest{
		Image: "traefik:v3.8.3",
		Cmd: []string{
			"--providers.file.directory=/etc/traefik/dynamic",
			"--entrypoints.web.address=:80",
		},
		ExposedPorts: []string{"80/tcp"},
		Files: []testcontainers.ContainerFile{
			{
				HostFilePath:      filepath.Join(dynamicDir, "middlewares.yml"),
				ContainerFilePath: "/etc/traefik/dynamic/middlewares.yml",
				FileMode:          0o644,
			},
			{
				HostFilePath:      filepath.Join(dynamicDir, "router.yml"),
				ContainerFilePath: "/etc/traefik/dynamic/router.yml",
				FileMode:          0o644,
			},
		},
		WaitingFor: wait.ForListeningPort("80/tcp"),
	}

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		t.Fatalf("start traefik container: %v", err)
	}
	t.Cleanup(func() {
		if err := container.Terminate(context.Background()); err != nil {
			t.Logf("terminate traefik container: %v", err)
		}
	})

	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("container host: %v", err)
	}
	port, err := container.MappedPort(ctx, "80/tcp")
	if err != nil {
		t.Fatalf("mapped port: %v", err)
	}

	url := fmt.Sprintf("http://%s:%s/some/protected/path", host, port.Port())

	// Traefik's file provider only registers routes after its
	// providersThrottleDuration (2s) settles, which can land after the
	// port already accepts connections; retry past that window instead
	// of asserting on a spurious "no matching router" 404.
	var resp *http.Response
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err = http.Get(url)
		if err != nil {
			t.Fatalf("request through Traefik: %v", err)
		}
		if resp.StatusCode != http.StatusNotFound || time.Now().After(deadline) {
			break
		}
		resp.Body.Close()
		time.Sleep(200 * time.Millisecond)
	}
	defer resp.Body.Close()

	// Specifically 500 - the status this Traefik version's ForwardAuth
	// middleware returns when it cannot reach its configured address
	// (confirmed by manually running this exact config against a real
	// traefik:v3.8.3 container and inspecting its debug logs) - rather than
	// any non-2xx, so this test actually proves ForwardAuth is what
	// blocked the request, not, say, a misconfigured router that never
	// matched at all.
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d: Traefik should reject every request when ForwardAuth's backend (IAM Authz) is unreachable, which is the fail-closed property Phase 8 requires", resp.StatusCode, http.StatusInternalServerError)
	}
}
