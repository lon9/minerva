package traefik

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// projectPlatformRoutersFiles are the production file and its local-dev
// copy (backend rewritten to localhost). Every invariant below holds for
// both, so the local copy cannot drift into a weaker setup than production.
var projectPlatformRoutersFiles = []string{
	"project-platform-routers.yml",
	"../../../dev/traefik/local/project-platform-routers.yml",
}

const projectPlatformRouterName = "project-platform-api"

// loadProjectPlatformConfig loads path and fails the test unless it defines
// the ProjectPlatformAdminService router.
func loadProjectPlatformConfig(t *testing.T, path string) routersConfig {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var cfg routersConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	if _, ok := cfg.HTTP.Routers[projectPlatformRouterName]; !ok {
		t.Fatalf("%s: router %q not found", path, projectPlatformRouterName)
	}
	return cfg
}

// ProjectPlatformAdminService is Operator-only (ADR-0057) and lives behind
// the internal entryPoint's ForwardAuth: the router must match only its own
// procedure paths, never the tenant ProjectService or ServiceOperatorService
// sharing the same backend listener.
func TestProjectPlatformRouters_RouterMatchesOnlyProjectPlatformAdminServiceProcedurePaths(t *testing.T) {
	for _, path := range projectPlatformRoutersFiles {
		t.Run(path, func(t *testing.T) {
			r := loadProjectPlatformConfig(t, path).HTTP.Routers[projectPlatformRouterName]

			const want = "PathPrefix(`/paas.project.v1.ProjectPlatformAdminService/`)"
			if r.Rule != want {
				t.Fatalf("rule = %q, want %q (ProjectPlatformAdminService only, never ProjectService or ServiceOperatorService)", r.Rule, want)
			}
		})
	}
}

// The service has no CheckPermission guard; the internal-only entryPoint
// plus the is_operator claim are its whole protection, so a router on "web"
// would expose an Operator API to the internet.
func TestProjectPlatformRouters_RouterIsNotOnThePublicWebEntryPoint(t *testing.T) {
	for _, path := range projectPlatformRoutersFiles {
		t.Run(path, func(t *testing.T) {
			r := loadProjectPlatformConfig(t, path).HTTP.Routers[projectPlatformRouterName]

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
func TestProjectPlatformRouters_RouterHasForwardAuthMiddleware(t *testing.T) {
	for _, path := range projectPlatformRoutersFiles {
		t.Run(path, func(t *testing.T) {
			r := loadProjectPlatformConfig(t, path).HTTP.Routers[projectPlatformRouterName]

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

// The backend is project-admin's ServiceOperatorHTTPAddr listener (:8084),
// the same internal-only listener ServiceOperatorService already shares
// (cmd/project-admin/main.go's newServiceOperatorMux) - not its main tenant
// listener (:8082), which does not serve this service at all.
func TestProjectPlatformRouters_BackendIsTheInternalListener(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{"project-platform-routers.yml", "h2c://project-admin.project.svc.cluster.local:8084"},
		{"../../../dev/traefik/local/project-platform-routers.yml", "h2c://localhost:8084"},
	}
	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			cfg := loadProjectPlatformConfig(t, tc.path)
			serviceName := cfg.HTTP.Routers[projectPlatformRouterName].Service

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

// Guards against ProjectPlatformAdminService being added as "just another
// router" to a file served on the public "web" entryPoint.
func TestRouters_PublicFilesNeverReferenceProjectPlatformAdminService(t *testing.T) {
	for _, path := range []string{"routers.yml", "../../../dev/traefik/local/routers.yml"} {
		t.Run(path, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			if strings.Contains(string(data), "ProjectPlatformAdminService") {
				t.Fatalf("%s (served on the public \"web\" entryPoint) references ProjectPlatformAdminService - it must stay only in project-platform-routers.yml's internal-only entryPoint", path)
			}
		})
	}
}
