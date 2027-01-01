package traefik

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// auditPlatformRoutersFiles are the production file and its local-dev copy
// (backend rewritten to localhost). Every invariant below holds for both, so
// the local copy cannot drift into a weaker setup than production.
var auditPlatformRoutersFiles = []string{
	"audit-platform-routers.yml",
	"../../../dev/traefik/local/audit-platform-routers.yml",
}

const auditPlatformRouterName = "audit-platform-api"

// loadAuditPlatformConfig loads path and fails the test unless it defines the
// AuditPlatformAdminService router.
func loadAuditPlatformConfig(t *testing.T, path string) routersConfig {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var cfg routersConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	if _, ok := cfg.HTTP.Routers[auditPlatformRouterName]; !ok {
		t.Fatalf("%s: router %q not found", path, auditPlatformRouterName)
	}
	return cfg
}

// AuditPlatformAdminService is Operator-only and lives behind the internal
// entryPoint's ForwardAuth (audit-log-design.md 3.4節, ADR-0023): the router
// must match only its own procedure paths.
func TestAuditPlatformRouters_RouterMatchesOnlyAuditPlatformAdminServiceProcedurePaths(t *testing.T) {
	for _, path := range auditPlatformRoutersFiles {
		t.Run(path, func(t *testing.T) {
			r := loadAuditPlatformConfig(t, path).HTTP.Routers[auditPlatformRouterName]

			const want = "PathPrefix(`/paas.audit.v1.AuditPlatformAdminService/`)"
			if r.Rule != want {
				t.Fatalf("rule = %q, want %q (AuditPlatformAdminService only, never the tenant AuditService or ingest)", r.Rule, want)
			}
		})
	}
}

// The service has no CheckPermission guard; the internal-only entryPoint plus
// the is_operator claim are its whole protection, so a router on "web" would
// expose an Operator API to the internet.
func TestAuditPlatformRouters_RouterIsNotOnThePublicWebEntryPoint(t *testing.T) {
	for _, path := range auditPlatformRoutersFiles {
		t.Run(path, func(t *testing.T) {
			r := loadAuditPlatformConfig(t, path).HTTP.Routers[auditPlatformRouterName]

			if len(r.EntryPoints) == 0 {
				t.Fatal("no entryPoints set (Traefik would default to every configured entryPoint, the public one included)")
			}
			for _, ep := range r.EntryPoints {
				if ep != "internal" {
					t.Fatalf("entryPoints = %v, want only the internal-only entryPoint", r.EntryPoints)
				}
			}
		})
	}
}

// Only ForwardAuth sets the X-Minerva-Principal-* headers the handler's
// is_operator guard reads: without it every call fails closed with
// Unauthenticated, whoever is calling.
func TestAuditPlatformRouters_RouterHasForwardAuthMiddleware(t *testing.T) {
	for _, path := range auditPlatformRoutersFiles {
		t.Run(path, func(t *testing.T) {
			r := loadAuditPlatformConfig(t, path).HTTP.Routers[auditPlatformRouterName]

			found := false
			for _, mw := range r.Middlewares {
				if mw == "minerva-forwardauth-chain" {
					found = true
				}
			}
			if !found {
				t.Fatalf("middlewares = %v, want it to include %q", r.Middlewares, "minerva-forwardauth-chain")
			}
		})
	}
}

// The backend is the audit-admin listener dedicated to AuditPlatformAdminService
// (AUDIT_ADMIN_PLATFORM_HTTP_ADDR, :8088), not its main listener (:8086): the
// main one does not serve this service at all.
func TestAuditPlatformRouters_BackendIsTheDedicatedPlatformListener(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{"audit-platform-routers.yml", "h2c://audit-admin.audit.svc.cluster.local:8088"},
		{"../../../dev/traefik/local/audit-platform-routers.yml", "h2c://localhost:8088"},
	}
	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			cfg := loadAuditPlatformConfig(t, tc.path)
			serviceName := cfg.HTTP.Routers[auditPlatformRouterName].Service

			svc, ok := cfg.HTTP.Services[serviceName]
			if !ok {
				t.Fatalf("router references service %q, which has no http.services entry", serviceName)
			}
			if len(svc.LoadBalancer.Servers) != 1 {
				t.Fatalf("service %q has %d servers, want exactly 1", serviceName, len(svc.LoadBalancer.Servers))
			}
			if got := svc.LoadBalancer.Servers[0].URL; got != tc.want {
				t.Fatalf("backend url = %q, want %q", got, tc.want)
			}
		})
	}
}

// Guards against AuditPlatformAdminService being added as "just another router" to
// a file served on the public "web" entryPoint.
func TestRouters_PublicFilesNeverReferenceAuditPlatformAdminService(t *testing.T) {
	for _, path := range []string{"routers.yml", "../../../dev/traefik/local/routers.yml"} {
		t.Run(path, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			if strings.Contains(string(data), "AuditPlatformAdminService") {
				t.Fatalf("%s (served on the public \"web\" entryPoint) references AuditPlatformAdminService - it must stay only in audit-platform-routers.yml's internal-only entryPoint", path)
			}
		})
	}
}
