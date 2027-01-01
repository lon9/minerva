package traefik

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

// The limits in webhook-ingress-routers.yml's minerva-webhook-ratelimit.
const (
	webhookAverage = 50
	webhookBurst   = 100
)

// Behavioral companion to webhook_ingress_test.go: the structural test proves the file says
// "buffering 1 MiB" and "rateLimit 50/100"; this runs the real webhook-ingress-routers.yml in a
// real Traefik (only the backend URL is repointed at a whoami container) and checks what those
// middlewares actually do to requests (ADR-0084).
func TestWebhookIngress_RealTraefikEnforcesBodyCapRateLimitAndHeaderStripping(t *testing.T) {
	ctx := context.Background()
	base := startWebhookIngressTraefik(ctx, t)

	post := func(body []byte, headers map[string]string) (int, string) {
		req, err := http.NewRequest(http.MethodPost, base+"/webhooks/git/app-1", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST: %v", err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out)
	}

	// Traefik's file provider registers routes after its throttle window, which can land after
	// the port accepts connections; wait for the router instead of asserting on a 404.
	deadline := time.Now().Add(15 * time.Second)
	for {
		if status, _ := post([]byte("{}"), nil); status != http.StatusNotFound || time.Now().After(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}

	t.Run("a push payload under the cap reaches the receiver with no JWT required", func(t *testing.T) {
		status, body := post([]byte(strings.Repeat("a", 1000)), nil)
		if status != http.StatusOK || !strings.Contains(body, "Hostname:") {
			t.Fatalf("status=%d body=%q, want 200 from the backend (no ForwardAuth on this router)", status, body)
		}
	})

	t.Run("a body over the 1 MiB cap is refused at the edge with 413", func(t *testing.T) {
		status, body := post(bytes.Repeat([]byte("a"), webhookMaxBody+1), nil)
		if status != http.StatusRequestEntityTooLarge {
			t.Fatalf("status=%d, want 413 (body %.80q)", status, body)
		}
	})

	t.Run("a body exactly at the cap still passes", func(t *testing.T) {
		if status, _ := post(bytes.Repeat([]byte("a"), webhookMaxBody), nil); status != http.StatusOK {
			t.Fatalf("status=%d, want 200 for a body of exactly %d bytes", status, webhookMaxBody)
		}
	})

	t.Run("client-supplied principal headers never reach the receiver", func(t *testing.T) {
		_, body := post([]byte("{}"), map[string]string{
			"X-Minerva-Principal-Id": "attacker", "X-Minerva-Principal-Operator": "true",
		})
		if strings.Contains(strings.ToLower(body), "x-minerva-principal") {
			t.Fatalf("backend saw a principal header:\n%s", body)
		}
	})

	// Last: it drains the per-IP token bucket.
	t.Run("a burst beyond the limit is answered 429 while the first burst is served", func(t *testing.T) {
		const requests = 400
		statuses := make([]int, requests)
		var wg sync.WaitGroup
		for i := range statuses {
			wg.Add(1)
			go func() {
				defer wg.Done()
				statuses[i], _ = post([]byte("{}"), nil)
			}()
		}
		wg.Wait()
		ok, limited := 0, 0
		for _, s := range statuses {
			switch s {
			case http.StatusOK:
				ok++
			case http.StatusTooManyRequests:
				limited++
			}
		}
		t.Logf("%d requests at once: %d served, %d limited (average %d/s, burst %d)", requests, ok, limited, webhookAverage, webhookBurst)
		if limited == 0 {
			t.Fatalf("no request was rate limited out of %d", requests)
		}
		// The bucket holds 100 tokens, minus the handful the earlier subtests spent, plus what
		// refills (50/s) while the burst is in flight.
		const spentEarlier, maxServed = 10, 150
		if ok < webhookBurst-spentEarlier || ok > maxServed {
			t.Fatalf("%d requests served, want between %d and %d (burst %d at %d/s)", ok, webhookBurst-spentEarlier, maxServed, webhookBurst, webhookAverage)
		}
		if ok+limited != requests {
			t.Fatalf("unexpected statuses beyond 200/429: %d served, %d limited of %d", ok, limited, requests)
		}
	})
}

// startWebhookIngressTraefik runs the production webhook-ingress-routers.yml (and the shared
// middlewares.yml it references) in Traefik, with the application-webhook backend swapped for a
// whoami container, and returns the base URL of the "web" entryPoint.
func startWebhookIngressTraefik(ctx context.Context, t *testing.T) string {
	t.Helper()
	net, err := network.New(ctx)
	if err != nil {
		t.Fatalf("create docker network: %v", err)
	}
	t.Cleanup(func() { _ = net.Remove(context.Background()) })

	backend, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:          "traefik/whoami:v1.12.0",
			ExposedPorts:   []string{"80/tcp"},
			Networks:       []string{net.Name},
			NetworkAliases: map[string][]string{net.Name: {"webhook-backend"}},
			WaitingFor:     wait.ForListeningPort("80/tcp"),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("start backend container: %v", err)
	}
	t.Cleanup(func() { _ = backend.Terminate(context.Background()) })

	routers, err := os.ReadFile("webhook-ingress-routers.yml")
	if err != nil {
		t.Fatalf("read webhook-ingress-routers.yml: %v", err)
	}
	const prodURL = "http://application-webhook.paas-system.svc.cluster.local:8108"
	if !bytes.Contains(routers, []byte(prodURL)) {
		t.Fatalf("webhook-ingress-routers.yml no longer points at %s; update this test", prodURL)
	}
	routers = bytes.ReplaceAll(routers, []byte(prodURL), []byte("http://webhook-backend:80"))
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "webhook-ingress-routers.yml"), routers, 0o644); err != nil {
		t.Fatalf("write routers fixture: %v", err)
	}

	traefikContainer, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "traefik:v3.8.3",
			Cmd:          []string{"--providers.file.directory=/etc/traefik/dynamic", "--entrypoints.web.address=:80"},
			ExposedPorts: []string{"80/tcp"},
			Networks:     []string{net.Name},
			Files: []testcontainers.ContainerFile{
				{HostFilePath: filepath.Join(dir, "webhook-ingress-routers.yml"), ContainerFilePath: "/etc/traefik/dynamic/webhook-ingress-routers.yml", FileMode: 0o644},
				{HostFilePath: "middlewares.yml", ContainerFilePath: "/etc/traefik/dynamic/middlewares.yml", FileMode: 0o644},
			},
			WaitingFor: wait.ForListeningPort("80/tcp"),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("start traefik container: %v", err)
	}
	t.Cleanup(func() { _ = traefikContainer.Terminate(context.Background()) })

	host, err := traefikContainer.Host(ctx)
	if err != nil {
		t.Fatalf("container host: %v", err)
	}
	port, err := traefikContainer.MappedPort(ctx, "80/tcp")
	if err != nil {
		t.Fatalf("mapped port: %v", err)
	}
	return fmt.Sprintf("http://%s:%s", host, port.Port())
}
