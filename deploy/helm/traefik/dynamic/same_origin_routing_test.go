package traefik

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

// TestSameOriginRouting_APIPathGoesThroughForwardAuthWhileStaticPathDoesNot
// is a behavioral companion to routers_test.go's structural assertions: it
// runs a real Traefik container wired to a reachable static-asset backend
// and an unreachable API backend (mirroring failclosed_test.go's dummy
// backend, since ForwardAuth is expected to block the request before it
// would ever be reached), and confirms design doc 4.1's same-origin split
// actually routes each request class where the router rules say they
// should - not just that routers.yml parses to the right shape.
func TestSameOriginRouting_APIPathGoesThroughForwardAuthWhileStaticPathDoesNot(t *testing.T) {
	ctx := context.Background()

	net, err := network.New(ctx)
	if err != nil {
		t.Fatalf("create docker network: %v", err)
	}
	t.Cleanup(func() {
		if err := net.Remove(context.Background()); err != nil {
			t.Logf("remove docker network: %v", err)
		}
	})

	staticBackend, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:          "traefik/whoami:v1.12.0",
			ExposedPorts:   []string{"80/tcp"},
			Networks:       []string{net.Name},
			NetworkAliases: map[string][]string{net.Name: {"static-backend"}},
			WaitingFor:     wait.ForListeningPort("80/tcp"),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("start static backend container: %v", err)
	}
	t.Cleanup(func() {
		if err := staticBackend.Terminate(context.Background()); err != nil {
			t.Logf("terminate static backend container: %v", err)
		}
	})

	middlewaresYML, err := os.ReadFile("middlewares.yml")
	if err != nil {
		t.Fatalf("read middlewares.yml: %v", err)
	}

	// Mirrors routers.yml's router rules/priorities/middlewares exactly,
	// but points "iam-admin" at an unreachable dummy (like
	// failclosed_test.go: ForwardAuth must reject the request before this
	// backend would ever be reached) and "web-console-static" at the real
	// whoami container on the shared docker network, instead of
	// routers.yml's production/placeholder cluster-DNS URLs.
	routerYML := []byte(`
http:
  routers:
    web-console-iam-admin-api:
      rule: "PathPrefix(` + "`/paas.iam.v1.IamAdminService/`" + `)"
      entryPoints:
        - web
      service: iam-admin
      middlewares:
        - minerva-forwardauth-chain
      priority: 100
    web-console-static:
      rule: "PathPrefix(` + "`/`" + `)"
      entryPoints:
        - web
      service: web-console-static
      priority: 1
  services:
    iam-admin:
      loadBalancer:
        servers:
          - url: "http://127.0.0.1:65535"
    web-console-static:
      loadBalancer:
        servers:
          - url: "http://static-backend:80"
`)

	dynamicDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dynamicDir, "middlewares.yml"), middlewaresYML, 0o644); err != nil {
		t.Fatalf("write middlewares.yml fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dynamicDir, "routers.yml"), routerYML, 0o644); err != nil {
		t.Fatalf("write routers.yml fixture: %v", err)
	}

	traefikContainer, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image: "traefik:v3.8.3",
			Cmd: []string{
				"--providers.file.directory=/etc/traefik/dynamic",
				"--entrypoints.web.address=:80",
			},
			ExposedPorts: []string{"80/tcp"},
			Networks:     []string{net.Name},
			Files: []testcontainers.ContainerFile{
				{
					HostFilePath:      filepath.Join(dynamicDir, "middlewares.yml"),
					ContainerFilePath: "/etc/traefik/dynamic/middlewares.yml",
					FileMode:          0o644,
				},
				{
					HostFilePath:      filepath.Join(dynamicDir, "routers.yml"),
					ContainerFilePath: "/etc/traefik/dynamic/routers.yml",
					FileMode:          0o644,
				},
			},
			WaitingFor: wait.ForListeningPort("80/tcp"),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("start traefik container: %v", err)
	}
	t.Cleanup(func() {
		if err := traefikContainer.Terminate(context.Background()); err != nil {
			t.Logf("terminate traefik container: %v", err)
		}
	})

	host, err := traefikContainer.Host(ctx)
	if err != nil {
		t.Fatalf("container host: %v", err)
	}
	port, err := traefikContainer.MappedPort(ctx, "80/tcp")
	if err != nil {
		t.Fatalf("mapped port: %v", err)
	}
	base := fmt.Sprintf("http://%s:%s", host, port.Port())

	// Traefik's file provider only registers routes after its
	// providersThrottleDuration (2s) settles, which can land after the
	// port already accepts connections (same caveat as
	// failclosed_test.go); retry past that window on both routes below
	// instead of asserting on a spurious "no matching router" 404.
	getWithRetry := func(t *testing.T, url string, wantNotStatus int) *http.Response {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			resp, err := http.Get(url)
			if err != nil {
				t.Fatalf("request %s: %v", url, err)
			}
			if resp.StatusCode != wantNotStatus || time.Now().After(deadline) {
				return resp
			}
			resp.Body.Close()
			time.Sleep(200 * time.Millisecond)
		}
	}

	t.Run("API path is blocked by ForwardAuth (unreachable backend), proving it was routed to the API router+chain", func(t *testing.T) {
		resp := getWithRetry(t, base+"/paas.iam.v1.IamAdminService/GetCurrentUser", http.StatusNotFound)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("status = %d, want %d (ForwardAuth rejecting due to its unreachable backend - see failclosed_test.go)", resp.StatusCode, http.StatusInternalServerError)
		}
	})

	t.Run("everything else reaches the static backend without ForwardAuth interfering", func(t *testing.T) {
		resp := getWithRetry(t, base+"/some/deep/spa/link", http.StatusNotFound)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want %d (the static catch-all router's backend, which never engages ForwardAuth)", resp.StatusCode, http.StatusOK)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read response body: %v", err)
		}
		if !strings.Contains(string(body), "Hostname:") {
			t.Fatalf("body = %q, want it to contain traefik/whoami's own \"Hostname:\" marker, confirming it reached the static backend and not some other route", string(body))
		}
	})
}
