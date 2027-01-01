package traefik

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// applicationPlatformRoutersFiles are the production file and its local-dev
// copy (backend rewritten to localhost). Every invariant below holds for
// both, so the local copy cannot drift into a weaker setup than production.
var applicationPlatformRoutersFiles = []string{
	"application-platform-routers.yml",
	"../../../dev/traefik/local/application-platform-routers.yml",
}

const applicationPlatformRouterName = "application-platform-api"

// loadApplicationPlatformConfig loads path and fails the test unless it defines
// the ApplicationPlatformAdminService router.
func loadApplicationPlatformConfig(t *testing.T, path string) routersConfig {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var cfg routersConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	if _, ok := cfg.HTTP.Routers[applicationPlatformRouterName]; !ok {
		t.Fatalf("%s: router %q not found", path, applicationPlatformRouterName)
	}
	return cfg
}

// ApplicationPlatformAdminService is Operator-only (ADR-0057) and lives behind
// the internal entryPoint's ForwardAuth: the router must match only its own
// procedure paths, never the tenant ApplicationService, JobService, the trusted-only ApplicationPlatformService or ServiceOperatorService
// sharing the same backend listener.
func TestApplicationPlatformRouters_RouterMatchesOnlyApplicationPlatformAdminServiceProcedurePaths(t *testing.T) {
	for _, path := range applicationPlatformRoutersFiles {
		t.Run(path, func(t *testing.T) {
			r := loadApplicationPlatformConfig(t, path).HTTP.Routers[applicationPlatformRouterName]

			const want = "PathPrefix(`/paas.application.v1.ApplicationPlatformAdminService/`)"
			if r.Rule != want {
				t.Fatalf("rule = %q, want %q (ApplicationPlatformAdminService only, never ApplicationService, ApplicationPlatformService or ServiceOperatorService)", r.Rule, want)
			}
		})
	}
}

// The service has no CheckPermission guard; the internal-only entryPoint
// plus the is_operator claim are its whole protection, so a router on "web"
// would expose an Operator API to the internet.
func TestApplicationPlatformRouters_RouterIsNotOnThePublicWebEntryPoint(t *testing.T) {
	for _, path := range applicationPlatformRoutersFiles {
		t.Run(path, func(t *testing.T) {
			r := loadApplicationPlatformConfig(t, path).HTTP.Routers[applicationPlatformRouterName]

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
func TestApplicationPlatformRouters_RouterHasForwardAuthMiddleware(t *testing.T) {
	for _, path := range applicationPlatformRoutersFiles {
		t.Run(path, func(t *testing.T) {
			r := loadApplicationPlatformConfig(t, path).HTTP.Routers[applicationPlatformRouterName]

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

// The backend is application-admin's ServiceOperatorHTTPAddr listener (:8096),
// the same internal-only listener ServiceOperatorService already shares
// (cmd/application-admin/main.go's newServiceOperatorMux) - not its main
// tenant listener (:8095), which does not serve this service at all.
func TestApplicationPlatformRouters_BackendIsTheInternalListener(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{"application-platform-routers.yml", "h2c://application-admin.application.svc.cluster.local:8096"},
		{"../../../dev/traefik/local/application-platform-routers.yml", "h2c://localhost:8096"},
	}
	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			cfg := loadApplicationPlatformConfig(t, tc.path)
			serviceName := cfg.HTTP.Routers[applicationPlatformRouterName].Service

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

// Guards against ApplicationPlatformAdminService being added as "just another
// router" to a file served on the public "web" entryPoint.
func TestRouters_PublicFilesNeverReferenceApplicationPlatformAdminService(t *testing.T) {
	for _, path := range []string{"routers.yml", "../../../dev/traefik/local/routers.yml"} {
		t.Run(path, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			if strings.Contains(string(data), "ApplicationPlatformAdminService") {
				t.Fatalf("%s (served on the public \"web\" entryPoint) references ApplicationPlatformAdminService - it must stay only in application-platform-routers.yml's internal-only entryPoint", path)
			}
		})
	}
}

// ApplicationPlatformService (VerifyApplicationOwnership, trusted system
// services only) is called by iam-admin before it binds a workload identity
// (docs/architecture/control-plane-architecture.md 2.3: Traefik's internal entryPoint). Its
// guard reads the X-Minerva-Principal-* headers only ForwardAuth sets, so
// production needs the same router the local copy has; without it the Binding
// RPCs fail with a 415 from whatever answers the unrouted path.
func TestApplicationPlatformRouters_TrustedServiceRouterIsInternalAndForwardAuthed(t *testing.T) {
	const name = "application-platform-trusted-api"
	for _, path := range applicationPlatformRoutersFiles {
		t.Run(path, func(t *testing.T) {
			cfg := loadApplicationPlatformConfig(t, path)
			r, ok := cfg.HTTP.Routers[name]
			if !ok {
				t.Fatalf("router %q not found", name)
			}
			if want := "PathPrefix(`/paas.application.v1.ApplicationPlatformService/`)"; r.Rule != want {
				t.Errorf("rule = %q, want %q", r.Rule, want)
			}
			if len(r.EntryPoints) != 1 || r.EntryPoints[0] != "internal" {
				t.Errorf("entryPoints = %v, want only internal", r.EntryPoints)
			}
			if len(r.Middlewares) != 1 || r.Middlewares[0] != "minerva-forwardauth-chain" {
				t.Errorf("middlewares = %v, want [minerva-forwardauth-chain]", r.Middlewares)
			}
			if r.Service != cfg.HTTP.Routers[applicationPlatformRouterName].Service {
				t.Errorf("service = %q, want the same backend as %s", r.Service, applicationPlatformRouterName)
			}
		})
	}
}
