package traefik

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func loadMCPAdapterRoutersConfig(t *testing.T) routersConfig {
	t.Helper()
	data, err := os.ReadFile("mcp-adapter-routers.yml")
	if err != nil {
		t.Fatalf("read mcp-adapter-routers.yml: %v", err)
	}
	var cfg routersConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal mcp-adapter-routers.yml: %v", err)
	}
	return cfg
}

// TestMCPAdapterRouters_RouterHasNoForwardAuthMiddleware guards ADR-0034
// Decision 4: MCP Adapter is its own OAuth 2.1 Resource Server
// (cmd/mcp-adapter/main.go verifies the Bearer token itself and returns
// the MCP-spec 401 + WWW-Authenticate response), so - unlike every other
// router in this directory - it must NOT carry minerva-forwardauth-chain.
func TestMCPAdapterRouters_RouterHasNoForwardAuthMiddleware(t *testing.T) {
	cfg := loadMCPAdapterRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["mcp-adapter-api"]
	if !ok {
		t.Fatal(`router "mcp-adapter-api" not found`)
	}
	for _, mw := range r.Middlewares {
		if mw == "minerva-forwardauth-chain" {
			t.Fatalf("middlewares = %v, must not include \"minerva-forwardauth-chain\" (ADR-0034 Decision 4)", r.Middlewares)
		}
	}
}

// TestMCPAdapterRouters_RouterIsOnThePublicWebEntryPoint guards the actual
// deployment target ADR-0034 was written for: a Streamable HTTP endpoint
// reachable over the network, not the internal-only entryPoint
// platform-admin-routers.yml uses for a privileged surface.
func TestMCPAdapterRouters_RouterIsOnThePublicWebEntryPoint(t *testing.T) {
	cfg := loadMCPAdapterRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["mcp-adapter-api"]
	if !ok {
		t.Fatal(`router "mcp-adapter-api" not found`)
	}
	found := false
	for _, ep := range r.EntryPoints {
		if ep == "web" {
			found = true
		}
	}
	if !found {
		t.Fatalf("entryPoints = %v, want it to include \"web\"", r.EntryPoints)
	}
}

// TestMCPAdapterRouters_HasABackendService mirrors the same backend-service
// sanity check every other router file in this directory applies.
func TestMCPAdapterRouters_HasABackendService(t *testing.T) {
	cfg := loadMCPAdapterRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["mcp-adapter-api"]
	if !ok {
		t.Fatal(`router "mcp-adapter-api" not found`)
	}
	svc, ok := cfg.HTTP.Services[r.Service]
	if !ok {
		t.Fatalf("router references service %q, which has no http.services entry", r.Service)
	}
	if len(svc.LoadBalancer.Servers) == 0 || svc.LoadBalancer.Servers[0].URL == "" {
		t.Fatalf("service %q has no loadBalancer.servers[].url configured", r.Service)
	}
}

// TestMCPAdapterRouters_RuleIsScopedToAHost guards against a Host-less
// PathPrefix(`/`) catch-all: it outranks the web-console SPA fallback
// (priority 1) and turns every path on the public web entryPoint into an MCP
// Adapter 401. Same convention as storage-s3-ingress-routers.yml.
func TestMCPAdapterRouters_RuleIsScopedToAHost(t *testing.T) {
	cfg := loadMCPAdapterRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["mcp-adapter-api"]
	if !ok {
		t.Fatal(`router "mcp-adapter-api" not found`)
	}
	if !strings.Contains(r.Rule, "Host(`") {
		t.Fatalf("rule = %q, want a Host(...) condition so it does not shadow the web-console fallback", r.Rule)
	}
}
