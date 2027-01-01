package webconsole

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const testImage = "minerva/web-console:container-test"

// buildImage builds the delivery image from this directory's Dockerfile
// (context: the repo root, since the build needs the pnpm workspace root files
// and web/) with buildx, as `make image-web-console` does: the Dockerfile uses
// BuildKit-only syntax that testcontainers' classic builder rejects.
var buildImage = sync.OnceValue(func() error {
	cmd := exec.Command("docker", "buildx", "build", "--load", "--provenance=false", "-t", testImage,
		"-f", "deploy/images/web-console/Dockerfile", ".")
	cmd.Dir = "../../.."
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("docker buildx build: %w\n%s", err, out)
	}
	return nil
})

// buildAndRunContainer starts the delivery image with the given env vars,
// returning a ready-to-curl base URL.
func buildAndRunContainer(t *testing.T, env map[string]string) string {
	t.Helper()
	ctx := context.Background()
	if err := buildImage(); err != nil {
		t.Fatal(err)
	}

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        testImage,
			ExposedPorts: []string{"8080/tcp"},
			Env:          env,
			WaitingFor:   wait.ForListeningPort("8080/tcp").WithStartupTimeout(2 * time.Minute),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("start web-console container: %v", err)
	}
	t.Cleanup(func() {
		if err := container.Terminate(context.Background()); err != nil {
			t.Logf("terminate web-console container: %v", err)
		}
	})

	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("get container host: %v", err)
	}
	port, err := container.MappedPort(ctx, "8080/tcp")
	if err != nil {
		t.Fatalf("get mapped port: %v", err)
	}
	return "http://" + host + ":" + port.Port()
}

func get(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body of GET %s: %v", url, err)
	}
	return resp, string(body)
}

// TestWebConsoleContainer_ServesIndexHTMLAtRoot is a baseline sanity check
// that the multi-stage build actually produces a working static site.
func TestWebConsoleContainer_ServesIndexHTMLAtRoot(t *testing.T) {
	baseURL := buildAndRunContainer(t, map[string]string{
		"WEB_CONSOLE_HYDRA_PUBLIC_URL": "https://hydra.example.com",
		"WEB_CONSOLE_HYDRA_CLIENT_ID":  "web-console",
		"WEB_CONSOLE_REDIRECT_URI":     "https://console.example.com/auth/callback",
	})

	resp, body := get(t, baseURL+"/")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", resp.StatusCode)
	}
	if !regexp.MustCompile(`<div id="root">`).MatchString(body) {
		t.Fatalf("index.html body missing root mount div:\n%s", body)
	}
}

// TestWebConsoleContainer_FallsBackUnknownPathsToIndexHTML guards the
// SPA deep-link requirement (web-console-design.md 11章, Phase 5's first
// checklist item): visiting or reloading a client-side route like
// /iam/groups directly must serve index.html so React Router can render
// it, not a bare 404 from the static server.
func TestWebConsoleContainer_FallsBackUnknownPathsToIndexHTML(t *testing.T) {
	baseURL := buildAndRunContainer(t, map[string]string{
		"WEB_CONSOLE_HYDRA_PUBLIC_URL": "https://hydra.example.com",
		"WEB_CONSOLE_HYDRA_CLIENT_ID":  "web-console",
		"WEB_CONSOLE_REDIRECT_URI":     "https://console.example.com/auth/callback",
	})

	_, indexBody := get(t, baseURL+"/")
	resp, deepLinkBody := get(t, baseURL+"/iam/groups")

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /iam/groups status = %d, want 200 (fallback to index.html)", resp.StatusCode)
	}
	if deepLinkBody != indexBody {
		t.Fatal("GET /iam/groups body differs from GET / body; want the same index.html fallback content")
	}
}

// TestWebConsoleContainer_ConfigJSONReflectsInjectedEnvVars guards the
// runtime config injection requirement (ADR-0016, Phase 5's second
// checklist item): the entrypoint-generated config.json served alongside
// the static assets must actually carry this container's own env vars, and
// must never be cached (it's regenerated per container start).
func TestWebConsoleContainer_ConfigJSONReflectsInjectedEnvVars(t *testing.T) {
	baseURL := buildAndRunContainer(t, map[string]string{
		"WEB_CONSOLE_HYDRA_PUBLIC_URL": "https://hydra.example.com",
		"WEB_CONSOLE_HYDRA_CLIENT_ID":  "web-console-integration-test",
		"WEB_CONSOLE_REDIRECT_URI":     "https://console.example.com/auth/callback",
		"WEB_CONSOLE_API_BASE_URL":     "https://api.example.com",
	})

	resp, body := get(t, baseURL+"/config.json")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /config.json status = %d, want 200", resp.StatusCode)
	}

	var cfg runtimeConfig
	if err := json.Unmarshal([]byte(body), &cfg); err != nil {
		t.Fatalf("unmarshal /config.json: %v\nbody: %s", err, body)
	}
	want := runtimeConfig{
		HydraPublicURL: "https://hydra.example.com",
		HydraClientID:  "web-console-integration-test",
		RedirectURI:    "https://console.example.com/auth/callback",
		APIBaseURL:     "https://api.example.com",
	}
	if cfg != want {
		t.Fatalf("/config.json = %+v, want %+v", cfg, want)
	}

	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf(`Cache-Control on /config.json = %q, want "no-store"`, cc)
	}
}

// TestWebConsoleContainer_CachesHashedAssetsLongTerm checks that Vite's
// content-hashed build output under /assets/ gets a long-lived,
// cache-busting-safe Cache-Control header, distinct from index.html and
// config.json which must always revalidate.
func TestWebConsoleContainer_CachesHashedAssetsLongTerm(t *testing.T) {
	baseURL := buildAndRunContainer(t, map[string]string{
		"WEB_CONSOLE_HYDRA_PUBLIC_URL": "https://hydra.example.com",
		"WEB_CONSOLE_HYDRA_CLIENT_ID":  "web-console",
		"WEB_CONSOLE_REDIRECT_URI":     "https://console.example.com/auth/callback",
	})

	_, indexBody := get(t, baseURL+"/")
	match := regexp.MustCompile(`src="(/assets/[^"]+\.js)"`).FindStringSubmatch(indexBody)
	if match == nil {
		t.Fatalf("could not find a /assets/*.js script reference in index.html:\n%s", indexBody)
	}

	resp, _ := get(t, baseURL+match[1])
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s status = %d, want 200", match[1], resp.StatusCode)
	}
	cc := resp.Header.Get("Cache-Control")
	if !regexp.MustCompile(`immutable`).MatchString(cc) {
		t.Fatalf("Cache-Control on %s = %q, want it to include \"immutable\"", match[1], cc)
	}
}

// TestWebConsoleContainer_ServesAReportOnlyCSPOnHTMLResponses guards the
// ADR-0101 policy: the document that runs the SPA (the root and the deep-link
// fallback, both index.html) carries an enforced CSP whose connect-src names
// the injected Hydra and extra (S3) origins, and never an enforcing one.
func TestWebConsoleContainer_ServesAReportOnlyCSPOnHTMLResponses(t *testing.T) {
	baseURL := buildAndRunContainer(t, map[string]string{
		"WEB_CONSOLE_HYDRA_PUBLIC_URL":      "https://hydra.example.com",
		"WEB_CONSOLE_HYDRA_CLIENT_ID":       "web-console",
		"WEB_CONSOLE_REDIRECT_URI":          "https://console.example.com/auth/callback",
		"WEB_CONSOLE_CSP_CONNECT_SRC_EXTRA": "https://s3.example.com",
	})

	for _, path := range []string{"/", "/iam/groups", "/index.html"} {
		resp, _ := get(t, baseURL+path)
		csp := resp.Header.Get("Content-Security-Policy")
		if csp == "" {
			t.Fatalf("GET %s: no Content-Security-Policy header", path)
		}
		if !regexp.MustCompile(`connect-src 'self' https://hydra\.example\.com https://s3\.example\.com;`).MatchString(csp) {
			t.Errorf("GET %s: csp = %q, want connect-src to name Hydra and the S3 origin", path, csp)
		}
		if reportOnly := resp.Header.Get("Content-Security-Policy-Report-Only"); reportOnly != "" {
			t.Errorf("GET %s: Content-Security-Policy-Report-Only = %q, want the enforced header only", path, reportOnly)
		}
	}
}
