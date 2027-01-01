// Package e2e exercises the full Google login -> access token -> gRPC
// CheckPermission flow (docs/todo/iam-implementation-todo.md Phase 8's last
// item) against a real Ory Hydra container, real Postgres/Valkey, and the
// actual production hydralogin/forwardauth/authz code - only Google itself
// is mocked (real Google credentials aren't available in CI).
package e2e

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	dockercontainer "github.com/moby/moby/api/types/container"
	dockernetwork "github.com/moby/moby/api/types/network"
	"github.com/testcontainers/testcontainers-go"
	tcnetwork "github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
	"gopkg.in/yaml.v3"
)

// writeHydraConfig builds Hydra's full config: deploy/dev/compose/hydra/hydra.yml's
// already-decided access-token security posture (jwt strategy, short TTLs,
// token hook - see that file for the design-doc citations) plus the
// operational settings a standalone test run also needs (dsn, secrets,
// serve ports, urls.login/consent) that hydra.yml's own header comment
// notes are deliberately deferred to Phase 8's deployment work. It returns
// the path to the written file for mounting into the Hydra container.
func writeHydraConfig(t *testing.T, dsn, issuer, iamAdminBaseURL, tokenHookURL, corsAllowedOrigin string) string {
	t.Helper()

	decided, err := os.ReadFile(filepath.Join("..", "deploy", "dev", "compose", "hydra", "hydra.yml"))
	if err != nil {
		t.Fatalf("read deploy/dev/compose/hydra/hydra.yml: %v", err)
	}
	cfg := map[string]any{}
	if err := yaml.Unmarshal(decided, &cfg); err != nil {
		t.Fatalf("unmarshal deploy/dev/compose/hydra/hydra.yml: %v", err)
	}

	cfg["dsn"] = dsn
	cfg["serve"] = map[string]any{
		"public": map[string]any{"port": 4444},
		"admin":  map[string]any{"port": 4445},
	}
	cfg["urls"] = map[string]any{
		"self":    map[string]any{"issuer": issuer},
		"login":   iamAdminBaseURL + "/iam/login",
		"consent": iamAdminBaseURL + "/iam/consent",
		"logout":  iamAdminBaseURL + "/iam/logout",
		"device": map[string]any{
			"verification": iamAdminBaseURL + "/iam/device/verify",
			"success":      iamAdminBaseURL + "/iam/device/done",
		},
	}
	cfg["secrets"] = map[string]any{"system": []string{"e2e-test-secret-32-bytes-long!!"}}

	// design doc 4.1's requirement #3: a browser-based PKCE flow POSTs to
	// Hydra's public token endpoint directly from the Web Console's own
	// origin, which differs from Hydra's origin (unlike the Connect API,
	// which Traefik proxies same-origin) - so Hydra itself must allow it via
	// CORS. Only the browser-driven Web Console E2E harness needs this;
	// every other e2e/ test drives Hydra with a plain Go http.Client, which
	// CORS (a browser-only enforcement mechanism) never applies to.
	if corsAllowedOrigin != "" {
		serve, _ := cfg["serve"].(map[string]any)
		public, _ := serve["public"].(map[string]any)
		public["cors"] = map[string]any{
			"enabled": true,
			// Comma-separated so the harness can allow both the Tenant and
			// the Operator Console origins.
			"allowed_origins": strings.Split(corsAllowedOrigin, ","),
			"allowed_methods": []string{"POST", "GET", "PUT", "DELETE"},
			"allowed_headers": []string{"Authorization", "Content-Type"},
		}
	}

	oauth2, _ := cfg["oauth2"].(map[string]any)
	if oauth2 == nil {
		oauth2 = map[string]any{}
	}
	oauth2["token_hook"] = map[string]any{"url": tokenHookURL}
	cfg["oauth2"] = oauth2

	out, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal hydra config: %v", err)
	}

	path := filepath.Join(t.TempDir(), "hydra.yml")
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatalf("write hydra config: %v", err)
	}
	return path
}

// freePort reserves an OS-assigned free TCP port on 127.0.0.1 and releases
// it immediately, so it can be handed to a not-yet-started container as a
// fixed host port binding. Hydra's own generated redirect URLs (based on
// urls.self.issuer) must be reachable by this test's plain HTTP client
// without any container-DNS rewriting, which requires knowing the host port
// before the container starts.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve free port: %v", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// hydraEndpoints is the fixed set of host-reachable addresses a running
// Hydra container exposes, chosen before the container starts (see
// freePort).
type hydraEndpoints struct {
	PublicBaseURL string // e.g. http://localhost:PORT (test client + JWKS + token exchange)
	AdminBaseURL  string // e.g. http://localhost:PORT (HydraClient.AdminURL)
	Issuer        string // PublicBaseURL + "/", matches the JWT "iss" claim
	Container     testcontainers.Container
}

// testcontainersHostAlias is the hostname testcontainers-go's HostAccessPorts
// makes resolvable inside a container, forwarding to the test process's host.
const testcontainersHostAlias = "host.testcontainers.internal"

// hydraTokenHookURL is the URL Hydra (inside its container) must POST its
// token hook to for a listener on the test process's port. It goes through
// testcontainers' host port forwarding rather than host.docker.internal,
// which is unreachable from a container on Docker Desktop's WSL2 backend
// when the listener lives inside the WSL2 distro; the forwarder works on
// every Docker setup, Linux CI included.
func hydraTokenHookURL(port int) string {
	return fmt.Sprintf("http://%s:%d/iam/token-hook", testcontainersHostAlias, port)
}

// hostAccessPorts returns the host port testcontainers must forward into the
// Hydra container when tokenHookURL targets testcontainersHostAlias (see
// hydraTokenHookURL), and nil for any other host.
func hostAccessPorts(t *testing.T, tokenHookURL string) []int {
	t.Helper()
	u, err := url.Parse(tokenHookURL)
	if err != nil {
		t.Fatalf("parse token hook URL %q: %v", tokenHookURL, err)
	}
	if u.Hostname() != testcontainersHostAlias {
		return nil
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("token hook URL %q has no numeric port: %v", tokenHookURL, err)
	}
	return []int{port}
}

// hostPortBinding fixes containerPort (e.g. "4444/tcp") to hostPort on
// 127.0.0.1, so the address is known before the container starts.
func hostPortBinding(containerPort string, hostPort int) (dockernetwork.Port, dockernetwork.PortBinding) {
	port := dockernetwork.MustParsePort(containerPort)
	return port, dockernetwork.PortBinding{
		HostIP:   netip.MustParseAddr("127.0.0.1"),
		HostPort: strconv.Itoa(hostPort),
	}
}

// startHydra runs Ory Hydra's schema migration, then starts a real Hydra
// server container configured with design doc 3's decisions (jwt access
// token strategy, short TTLs, token hook) plus the operational settings
// (dsn, secrets, urls.login/consent) those decisions were captured ahead of
// (deploy/dev/compose/hydra/hydra.yml's own header comment: "Phase 8 of
// docs/todo/iam-implementation-todo.md"). tokenHookURL and iamAdminBaseURL must
// already be resolvable when this is called - see freePort.
func startHydra(t *testing.T, ctx context.Context, tokenHookURL, iamAdminBaseURL, corsAllowedOrigin string) hydraEndpoints {
	t.Helper()

	dockerNet, err := tcnetwork.New(ctx)
	if err != nil {
		t.Fatalf("create docker network: %v", err)
	}
	t.Cleanup(func() {
		if err := dockerNet.Remove(context.Background()); err != nil {
			t.Logf("remove docker network: %v", err)
		}
	})

	const hydraDSN = "postgres://hydra:hydra@hydra-pg:5432/hydra?sslmode=disable"

	pgContainer, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		Image: "postgres:18-alpine",
		Env: map[string]string{
			"POSTGRES_USER":     "hydra",
			"POSTGRES_PASSWORD": "hydra",
			"POSTGRES_DB":       "hydra",
		},
		Networks:       []string{dockerNet.Name},
		NetworkAliases: map[string][]string{dockerNet.Name: {"hydra-pg"}},
		WaitingFor:     wait.ForLog("database system is ready to accept connections").WithOccurrence(2),
		Started:        true,
	})
	if err != nil {
		t.Fatalf("start hydra's postgres: %v", err)
	}
	t.Cleanup(func() {
		if err := pgContainer.Terminate(context.Background()); err != nil {
			t.Logf("terminate hydra's postgres: %v", err)
		}
	})

	migrateContainer, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		Image:      "oryd/hydra:v26.2.0",
		Cmd:        []string{"migrate", "sql", "-e", "--yes"},
		Env:        map[string]string{"DSN": hydraDSN},
		Networks:   []string{dockerNet.Name},
		WaitingFor: wait.ForExit(),
		Started:    true,
	})
	if err != nil {
		t.Fatalf("run hydra migrate sql: %v", err)
	}
	t.Cleanup(func() {
		if err := migrateContainer.Terminate(context.Background()); err != nil {
			t.Logf("terminate hydra migrate container: %v", err)
		}
	})

	for attempt := 1; ; attempt++ {
		endpoints, err := tryStartHydra(t, ctx, dockerNet.Name, hydraDSN, tokenHookURL, iamAdminBaseURL, corsAllowedOrigin, pgContainer)
		if err == nil {
			return endpoints
		}
		if attempt == hydraStartAttempts || !errors.Is(err, errHydraStartRetryable) {
			t.Fatalf("start hydra (attempt %d of %d): %v", attempt, hydraStartAttempts, err)
		}
		t.Logf("start hydra (attempt %d of %d), trying again: %v", attempt, hydraStartAttempts, err)
	}
}

// hydraStartAttempts bounds startHydra's retries.
const hydraStartAttempts = 3

// errHydraStartRetryable marks a failed start that a new container on new ports can fix.
var errHydraStartRetryable = errors.New("retryable")

// tryStartHydra starts one Hydra server container on two newly reserved host ports. Two failures
// come from the Docker host rather than from Hydra, and are returned as errHydraStartRetryable:
// another container took a port between freePort and the start, and the forwarder behind
// testcontainersHostAlias refuses the token hook's port. prober is a running container on
// networkName with nc in its image.
func tryStartHydra(t *testing.T, ctx context.Context, networkName, hydraDSN, tokenHookURL, iamAdminBaseURL, corsAllowedOrigin string, prober testcontainers.Container) (hydraEndpoints, error) {
	t.Helper()

	hydraPublicPort := freePort(t)
	hydraAdminPort := freePort(t)
	endpoints := hydraEndpoints{
		PublicBaseURL: fmt.Sprintf("http://localhost:%d", hydraPublicPort),
		AdminBaseURL:  fmt.Sprintf("http://localhost:%d", hydraAdminPort),
		Issuer:        fmt.Sprintf("http://localhost:%d/", hydraPublicPort),
	}

	configPath := writeHydraConfig(t, hydraDSN, endpoints.Issuer, iamAdminBaseURL, tokenHookURL, corsAllowedOrigin)

	forwardedPorts := hostAccessPorts(t, tokenHookURL)
	publicPort, publicBinding := hostPortBinding("4444/tcp", hydraPublicPort)
	adminPort, adminBinding := hostPortBinding("4445/tcp", hydraAdminPort)

	hydraContainer, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		Image:        "oryd/hydra:v26.2.0",
		Cmd:          []string{"serve", "all", "--config", "/etc/hydra/hydra.yml", "--dev"},
		ExposedPorts: []string{"4444/tcp", "4445/tcp"},
		Files: []testcontainers.ContainerFile{
			{HostFilePath: configPath, ContainerFilePath: "/etc/hydra/hydra.yml", FileMode: 0o644},
		},
		Networks:        []string{networkName},
		HostAccessPorts: forwardedPorts,
		HostConfigModifier: func(hc *dockercontainer.HostConfig) {
			hc.PortBindings = dockernetwork.PortMap{
				publicPort: []dockernetwork.PortBinding{publicBinding},
				adminPort:  []dockernetwork.PortBinding{adminBinding},
			}
			// Docker Desktop (macOS/Windows, including WSL2 integration)
			// injects host.docker.internal into every container
			// automatically, but native Linux Docker (e.g. GitHub
			// Actions' ubuntu-latest runners) does not - tokenHookURL
			// above resolves to nothing there without this explicit
			// mapping ("host-gateway" is the special value Docker
			// resolves to the host's own gateway IP, supported since
			// Docker 20.10). Each caller's own http.Server must still
			// bind dual-stack (empty host, not "127.0.0.1") to actually
			// accept the connection this produces - see e.g.
			// iam_login_flow_test.go's identical comment on its srv.
			hc.ExtraHosts = append(hc.ExtraHosts, "host.docker.internal:host-gateway")
		},
		// v26.2.0 logs the bind address explicitly ("0.0.0.0:4445"),
		// unlike v2.2.0's bare ":4445".
		WaitingFor: wait.ForLog("Setting up http server on 0.0.0.0:4445"),
		Started:    true,
	})
	if err != nil {
		// The first is another container's port, the second a host process's.
		if msg := err.Error(); strings.Contains(msg, "port is already allocated") || strings.Contains(msg, "address already in use") {
			err = fmt.Errorf("%w: %w", errHydraStartRetryable, err)
		}
		return hydraEndpoints{}, errors.Join(err, testcontainers.TerminateContainer(hydraContainer))
	}
	for _, port := range forwardedPorts {
		if err := probeHostAccessPort(ctx, prober, port); err != nil {
			// Terminating Hydra's container also removes its forwarder.
			return hydraEndpoints{}, errors.Join(fmt.Errorf("%w: %w", errHydraStartRetryable, err), testcontainers.TerminateContainer(hydraContainer))
		}
	}
	t.Cleanup(func() {
		if err := hydraContainer.Terminate(context.Background()); err != nil {
			t.Logf("terminate hydra: %v", err)
		}
	})

	endpoints.Container = hydraContainer
	return endpoints, nil
}

// probeHostAccessPort checks that the forwarder accepts a connection on port from inside the Docker
// network. The forwarder accepts it whether or not the test process listens yet, so this can run
// before the caller starts its server.
func probeHostAccessPort(ctx context.Context, prober testcontainers.Container, port int) error {
	code, _, err := prober.Exec(ctx, []string{"nc", "-z", "-w", "2", testcontainersHostAlias, strconv.Itoa(port)})
	if err != nil {
		return fmt.Errorf("probe %s:%d: %w", testcontainersHostAlias, port, err)
	}
	if code != 0 {
		return fmt.Errorf("probe %s:%d: refused (nc exit code %d)", testcontainersHostAlias, port, code)
	}
	return nil
}
