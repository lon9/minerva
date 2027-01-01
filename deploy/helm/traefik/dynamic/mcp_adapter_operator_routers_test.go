package traefik

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// loadMCPAdapterOperatorRoutersConfig loads mcp-adapter-operator-routers.yml
// - a separate dynamic-config file from mcp-adapter-routers.yml (ADR-0036):
// the Operator listener (Tenant+Operator MCP tools) must never be reachable
// from the public "web" entryPoint mcp-adapter-routers.yml's router is
// exposed through, so it lives in its own file on its own entryPoint rather
// than as another router alongside the public one.
func loadMCPAdapterOperatorRoutersConfig(t *testing.T) routersConfig {
	t.Helper()
	data, err := os.ReadFile("mcp-adapter-operator-routers.yml")
	if err != nil {
		t.Fatalf("read mcp-adapter-operator-routers.yml: %v", err)
	}
	var cfg routersConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal mcp-adapter-operator-routers.yml: %v", err)
	}
	return cfg
}

// TestMCPAdapterOperatorRouters_RouterHasNoForwardAuthMiddleware mirrors
// TestMCPAdapterRouters_RouterHasNoForwardAuthMiddleware: the Operator
// listener is its own OAuth 2.1 Resource Server exactly like the Tenant
// listener (ADR-0034 Decision 4, ADR-0036), so it must not carry
// minerva-forwardauth-chain either.
func TestMCPAdapterOperatorRouters_RouterHasNoForwardAuthMiddleware(t *testing.T) {
	cfg := loadMCPAdapterOperatorRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["mcp-adapter-operator-api"]
	if !ok {
		t.Fatal(`router "mcp-adapter-operator-api" not found`)
	}
	for _, mw := range r.Middlewares {
		if mw == "minerva-forwardauth-chain" {
			t.Fatalf("middlewares = %v, must not include \"minerva-forwardauth-chain\" (ADR-0034 Decision 4)", r.Middlewares)
		}
	}
}

// TestMCPAdapterOperatorRouters_RouterIsNotOnThePublicWebEntryPoint guards
// ADR-0036's core risk (mirroring ADR-0022's for IamPlatformAdminService):
// a misconfiguration that puts this router on the public "web" entryPoint
// would expose Operator-only MCP tools to every Tenant User.
func TestMCPAdapterOperatorRouters_RouterIsNotOnThePublicWebEntryPoint(t *testing.T) {
	cfg := loadMCPAdapterOperatorRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["mcp-adapter-operator-api"]
	if !ok {
		t.Fatal(`router "mcp-adapter-operator-api" not found`)
	}
	if len(r.EntryPoints) == 0 {
		t.Fatal("mcp-adapter-operator-api has no entryPoints set (Traefik would default to every configured entryPoint, including the public one)")
	}
	for _, ep := range r.EntryPoints {
		if ep == "web" {
			t.Fatalf("entryPoints = %v, must not include the public \"web\" entryPoint", r.EntryPoints)
		}
	}
}

// TestMCPAdapterOperatorRouters_HasABackendService mirrors the same
// backend-service sanity check every other router file in this directory
// applies.
func TestMCPAdapterOperatorRouters_HasABackendService(t *testing.T) {
	cfg := loadMCPAdapterOperatorRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["mcp-adapter-operator-api"]
	if !ok {
		t.Fatal(`router "mcp-adapter-operator-api" not found`)
	}
	svc, ok := cfg.HTTP.Services[r.Service]
	if !ok {
		t.Fatalf("router references service %q, which has no http.services entry", r.Service)
	}
	if len(svc.LoadBalancer.Servers) == 0 || svc.LoadBalancer.Servers[0].URL == "" {
		t.Fatalf("service %q has no loadBalancer.servers[].url configured", r.Service)
	}
}

// TestMCPAdapterOperatorRouters_BackendPortDiffersFromTenantListener guards
// against a copy-paste mistake that would point this router at the Tenant
// listener's port (8443) instead of the Operator listener's own port
// (8444, cmd/mcp-adapter/config.go's OperatorListenAddr default) - which
// would silently make the "internal-only" router serve Tenant-only tools
// while the real Operator listener sits unreachable.
func TestMCPAdapterOperatorRouters_BackendPortDiffersFromTenantListener(t *testing.T) {
	operatorCfg := loadMCPAdapterOperatorRoutersConfig(t)
	tenantCfg := loadMCPAdapterRoutersConfig(t)

	operatorRouter := operatorCfg.HTTP.Routers["mcp-adapter-operator-api"]
	operatorSvc := operatorCfg.HTTP.Services[operatorRouter.Service]
	tenantRouter := tenantCfg.HTTP.Routers["mcp-adapter-api"]
	tenantSvc := tenantCfg.HTTP.Services[tenantRouter.Service]

	if operatorSvc.LoadBalancer.Servers[0].URL == tenantSvc.LoadBalancer.Servers[0].URL {
		t.Fatalf("operator and tenant routers both point at %q - they must target cmd/mcp-adapter's two distinct listeners", operatorSvc.LoadBalancer.Servers[0].URL)
	}
}

// TestMCPAdapterOperatorRouters_PublicFileNeverReferencesOperatorListenerPort
// guards against ADR-0036's exact accident scenario: someone adding the
// Operator listener as "just another router" inside the public
// mcp-adapter-routers.yml instead of this separate entryPoint.
func TestMCPAdapterOperatorRouters_PublicFileNeverReferencesOperatorListenerPort(t *testing.T) {
	data, err := os.ReadFile("mcp-adapter-routers.yml")
	if err != nil {
		t.Fatalf("read mcp-adapter-routers.yml: %v", err)
	}
	if strings.Contains(string(data), "mcp-adapter-operator") {
		t.Fatal("mcp-adapter-routers.yml (served on the public \"web\" entryPoint) references the Operator listener - it must stay only in mcp-adapter-operator-routers.yml's internal-only entryPoint")
	}
}

// TestMCPAdapterOperatorRouters_DoesNotCatchEveryInternalPath: a catch-all on the internal
// entryPoint answers a call sent to the wrong place with the adapter's 403 "insufficient scope"
// instead of a 404 (seen with the audit archiver on 2026-12-12). The listener serves MCP at "/"
// and its resource metadata, nothing else.
func TestMCPAdapterOperatorRouters_DoesNotCatchEveryInternalPath(t *testing.T) {
	r := loadMCPAdapterOperatorRoutersConfig(t).HTTP.Routers["mcp-adapter-operator-api"]

	want := "Path(`/`) || PathPrefix(`/.well-known/oauth-protected-resource`)"
	if r.Rule != want {
		t.Errorf("rule = %q, want %q", r.Rule, want)
	}
}
