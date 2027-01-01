package traefik

import (
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Database Service (docs/design/database-service-design.md) adds three routes: the tenant-facing
// DatabaseService on the public "web" entryPoint (same same-origin/ForwardAuth split as the
// other tenant services), its ServiceOperatorService on the internal entryPoint (told apart
// from the other implementers by Host), and the Operator-only DatabasePlatformAdminService on
// the internal entryPoint in its own file.
//
// DatabasePlatformAdminService has no CheckPermission guard: the handler admits an Operator
// only, read from the headers ForwardAuth sets, and the entryPoint is unreachable from outside
// the internal network (ADR-0022 shape).

const (
	databaseTenantRouter          = "web-console-database-admin-api"
	databaseServiceOperatorRouter = "service-operator-database-api"
	databasePlatformRouter        = "database-platform-api"
)

var databaseRouteFiles = []struct {
	name            string
	routersPath     string
	operatorPath    string
	platformPath    string
	wantOperatorHst string
	wantTenantURL   string
	wantOperatorURL string
}{
	{"production", "routers.yml", "service-operator-routers.yml", "database-platform-routers.yml",
		"database-operator.traefik.svc.cluster.local",
		"h2c://database-admin.database.svc.cluster.local:8119", "h2c://database-admin.database.svc.cluster.local:8120"},
	{"local", "../../../dev/traefik/local/routers.yml", "../../../dev/traefik/local/service-operator-routers.yml", "../../../dev/traefik/local/database-platform-routers.yml",
		"database-operator.localtest.me",
		"h2c://localhost:8119", "h2c://localhost:8120"},
}

func TestDatabaseTenantRouter_IsPublicBehindForwardAuthAndScopedToDatabaseService(t *testing.T) {
	for _, tc := range databaseRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			cfg := loadRoutersConfigFile(t, tc.routersPath)

			// Act
			r, ok := cfg.HTTP.Routers[databaseTenantRouter]

			// Assert
			if !ok {
				t.Fatalf("router %q not found in %s", databaseTenantRouter, tc.routersPath)
			}
			if want := "PathPrefix(`/paas.database.v1.DatabaseService/`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q", r.Rule, want)
			}
			if !slices.Equal(r.EntryPoints, []string{"web"}) {
				t.Fatalf("entryPoints = %v, want [web]", r.EntryPoints)
			}
			if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
				t.Fatalf("middlewares = %v, want it to include minerva-forwardauth-chain", r.Middlewares)
			}
			if r.Priority == nil || *r.Priority < 100 {
				t.Fatalf("priority = %v, want an explicit priority >= 100 so it outranks the static catch-all", r.Priority)
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantTenantURL {
				t.Fatalf("service %q servers = %v, want [%s]", r.Service, svc.LoadBalancer.Servers, tc.wantTenantURL)
			}
		})
	}
}

func TestDatabaseServiceOperatorRouter_IsHostScopedInternalOnlyAndOutranksProjectFallback(t *testing.T) {
	for _, tc := range databaseRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			cfg := loadRoutersConfigFile(t, tc.operatorPath)

			// Act
			r, ok := cfg.HTTP.Routers[databaseServiceOperatorRouter]

			// Assert
			if !ok {
				t.Fatalf("router %q not found in %s", databaseServiceOperatorRouter, tc.operatorPath)
			}
			if want := "Host(`" + tc.wantOperatorHst + "`) && PathPrefix(`" + serviceOperatorPathPrefix + "`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q", r.Rule, want)
			}
			if len(r.EntryPoints) == 0 || slices.Contains(r.EntryPoints, "web") {
				t.Fatalf("entryPoints = %v, must be set and must not include the public web entryPoint", r.EntryPoints)
			}
			if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
				t.Fatalf("middlewares = %v, want it to include minerva-forwardauth-chain", r.Middlewares)
			}
			if r.Priority == nil || *r.Priority < 100 {
				t.Fatalf("priority = %v, want an explicit priority >= 100 (above the project path-only fallback)", r.Priority)
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantOperatorURL {
				t.Fatalf("service %q servers = %v, want [%s]", r.Service, svc.LoadBalancer.Servers, tc.wantOperatorURL)
			}
		})
	}
}

func TestDatabasePlatformRouter_IsInternalOnlyForwardAuthedAndScopedToItsOwnService(t *testing.T) {
	for _, tc := range databaseRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			data, err := os.ReadFile(tc.platformPath)
			if err != nil {
				t.Fatalf("read %s: %v", tc.platformPath, err)
			}
			var cfg routersConfig
			if err := yaml.Unmarshal(data, &cfg); err != nil {
				t.Fatalf("unmarshal %s: %v", tc.platformPath, err)
			}

			// Act
			r, ok := cfg.HTTP.Routers[databasePlatformRouter]

			// Assert
			if !ok {
				t.Fatalf("router %q not found in %s", databasePlatformRouter, tc.platformPath)
			}
			if want := "PathPrefix(`/paas.database.v1.DatabasePlatformAdminService/`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q (never DatabaseService or ServiceOperatorService)", r.Rule, want)
			}
			if !slices.Equal(r.EntryPoints, []string{"internal"}) {
				t.Fatalf("entryPoints = %v, want only [internal]", r.EntryPoints)
			}
			if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
				t.Fatalf("middlewares = %v, want it to include minerva-forwardauth-chain", r.Middlewares)
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantOperatorURL {
				t.Fatalf("service %q servers = %v, want [%s] (database-admin's ServiceOperatorService listener)", r.Service, svc.LoadBalancer.Servers, tc.wantOperatorURL)
			}
		})
	}
}

func TestRouters_PublicFilesNeverReferenceDatabasePlatformAdminService(t *testing.T) {
	for _, path := range []string{"routers.yml", "../../../dev/traefik/local/routers.yml"} {
		t.Run(path, func(t *testing.T) {
			// Arrange
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}

			// Act / Assert
			if strings.Contains(string(data), "DatabasePlatformAdminService") {
				t.Fatalf("%s (served on the public \"web\" entryPoint) references DatabasePlatformAdminService - it must stay only in database-platform-routers.yml's internal-only entryPoint", path)
			}
		})
	}
}
