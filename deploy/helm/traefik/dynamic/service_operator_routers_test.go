package traefik

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// loadServiceOperatorRoutersConfig loads service-operator-routers.yml - a
// separate dynamic-config file from routers.yml (mirrors
// loadPlatformAdminRoutersConfig's identical reasoning): ServiceOperatorService
// (ADR-0029) must never be reachable from the public "web" entryPoint, so it
// lives in its own file on the same internal-only entryPoint as
// platform-admin-routers.yml.
func loadServiceOperatorRoutersConfig(t *testing.T) routersConfig {
	t.Helper()
	data, err := os.ReadFile("service-operator-routers.yml")
	if err != nil {
		t.Fatalf("read service-operator-routers.yml: %v", err)
	}
	var cfg routersConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal service-operator-routers.yml: %v", err)
	}
	return cfg
}

// TestServiceOperatorRouters_RouterMatchesOnlyServiceOperatorServiceProcedurePaths
// mirrors TestPlatformAdminRouters_RouterMatchesOnlyIamPlatformAdminServiceProcedurePaths:
// the rule must scope to ServiceOperatorService's own procedure-path prefix
// (serviceoperatorv1connect.ServiceOperatorServiceName), never a broader
// "paas.serviceoperator.v1." package prefix.
func TestServiceOperatorRouters_RouterMatchesOnlyServiceOperatorServiceProcedurePaths(t *testing.T) {
	cfg := loadServiceOperatorRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["service-operator-project-api"]
	if !ok {
		t.Fatal(`router "service-operator-project-api" not found`)
	}
	const want = "PathPrefix(`/paas.serviceoperator.v1.ServiceOperatorService/`)"
	if r.Rule != want {
		t.Fatalf("rule = %q, want %q (ServiceOperatorService only)", r.Rule, want)
	}
}

// TestServiceOperatorRouters_RouterIsNotOnThePublicWebEntryPoint guards the
// same ADR-0022-shaped risk platform-admin-routers.yml guards: this router
// must be reachable only via the internal-only entryPoint, never "web".
func TestServiceOperatorRouters_RouterIsNotOnThePublicWebEntryPoint(t *testing.T) {
	cfg := loadServiceOperatorRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["service-operator-project-api"]
	if !ok {
		t.Fatal(`router "service-operator-project-api" not found`)
	}
	if len(r.EntryPoints) == 0 {
		t.Fatal("service-operator-project-api has no entryPoints set (Traefik would default to every configured entryPoint, including the public one)")
	}
	for _, ep := range r.EntryPoints {
		if ep == "web" {
			t.Fatalf("entryPoints = %v, must not include the public \"web\" entryPoint", r.EntryPoints)
		}
	}
}

// TestServiceOperatorRouters_RouterHasForwardAuthMiddleware guards the actual
// bug this file fixes: ServiceOperatorService's DescribeCatalog/
// OnProjectServiceEnabled handlers use pkg/caller, which reads the
// X-Minerva-Principal-* headers only ForwardAuth ever sets - without this
// middleware, every call fails closed with "caller: missing
// X-Minerva-Principal-Id header" regardless of caller identity.
func TestServiceOperatorRouters_RouterHasForwardAuthMiddleware(t *testing.T) {
	cfg := loadServiceOperatorRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["service-operator-project-api"]
	if !ok {
		t.Fatal(`router "service-operator-project-api" not found`)
	}
	found := false
	for _, mw := range r.Middlewares {
		if mw == "minerva-forwardauth-chain" {
			found = true
		}
	}
	if !found {
		t.Fatalf("middlewares = %v, want it to include \"minerva-forwardauth-chain\"", r.Middlewares)
	}
}

// TestServiceOperatorRouters_HasABackendService guards that the router
// references a service with a load-balancer target configured, the same
// sanity check TestPlatformAdminRouters_HasABackendService applies.
func TestServiceOperatorRouters_HasABackendService(t *testing.T) {
	cfg := loadServiceOperatorRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["service-operator-project-api"]
	if !ok {
		t.Fatal(`router "service-operator-project-api" not found`)
	}
	svc, ok := cfg.HTTP.Services[r.Service]
	if !ok {
		t.Fatalf("router references service %q, which has no http.services entry", r.Service)
	}
	if len(svc.LoadBalancer.Servers) == 0 || svc.LoadBalancer.Servers[0].URL == "" {
		t.Fatalf("service %q has no loadBalancer.servers[].url configured", r.Service)
	}
}

// TestServiceOperatorRouters_LocalProjectRouterIsScopedByHostAndServiceOperatorPaths
// guards the local-dev-only divergence from production documented in
// local/service-operator-routers.yml's header comment: production's project
// router stays path-only (TestServiceOperatorRouters_RouterMatchesOnlyServiceOperatorServiceProcedurePaths
// guards that), but the local copy has no "first implementer" history to
// preserve, so Project gets the exact same Host-scoped treatment as
// Audit/Notification there instead of being special-cased as a fallback
// (scripts/dev-bootstrap.sh registers it with operator-endpoint
// project-operator.localtest.me:8001 to match).
func TestServiceOperatorRouters_LocalProjectRouterIsScopedByHostAndServiceOperatorPaths(t *testing.T) {
	cfg := loadRoutersConfigFile(t, "../../../dev/traefik/local/service-operator-routers.yml")
	r, ok := cfg.HTTP.Routers["service-operator-project-api"]
	if !ok {
		t.Fatal(`router "service-operator-project-api" not found`)
	}
	want := "Host(`project-operator.localtest.me`) && PathPrefix(`/paas.serviceoperator.v1.ServiceOperatorService/`)"
	if r.Rule != want {
		t.Fatalf("rule = %q, want %q", r.Rule, want)
	}
}

// auditServiceOperatorRouter is the second ServiceOperatorService implementer's
// router (Audit Log Service). ServiceOperatorService's procedure paths are
// identical for every implementer, and IAM's InitializeServiceCatalog reaches
// each one by dialing its registered operator_endpoint, so the only thing that
// tells two backends apart at Traefik is the request's Host (the gRPC
// :authority): this router adds a Host matcher and an explicit priority so it
// always wins over the path-only project router.
const auditServiceOperatorRouter = "service-operator-audit-api"

// auditServiceOperatorRoutersFiles are the files that must each carry the audit
// router: the production config and its local-dev copy (which rewrites the host
// matcher and backend to loopback).
var auditServiceOperatorRoutersFiles = []struct {
	name         string
	path         string
	wantHost     string
	wantBackend  string
	projectRoute string
}{
	{"production", "service-operator-routers.yml", "audit-operator.traefik.svc.cluster.local", "h2c://audit-admin.audit.svc.cluster.local:8088", "service-operator-project-api"},
	{"local", "../../../dev/traefik/local/service-operator-routers.yml", "audit-operator.localtest.me", "h2c://localhost:8088", "service-operator-project-api"},
}

func loadRoutersConfigFile(t *testing.T, path string) routersConfig {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var cfg routersConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	return cfg
}

// TestServiceOperatorRouters_AuditRouterIsScopedByHostAndServiceOperatorPaths
// guards that the audit router matches ServiceOperatorService's procedure paths
// only for its own Host, so it cannot swallow the project router's traffic.
func TestServiceOperatorRouters_AuditRouterIsScopedByHostAndServiceOperatorPaths(t *testing.T) {
	for _, tc := range auditServiceOperatorRoutersFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[auditServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", auditServiceOperatorRouter, tc.path)
			}
			want := "Host(`" + tc.wantHost + "`) && PathPrefix(`/paas.serviceoperator.v1.ServiceOperatorService/`)"
			if r.Rule != want {
				t.Fatalf("rule = %q, want %q", r.Rule, want)
			}
		})
	}
}

// TestServiceOperatorRouters_AuditRouterOutranksTheProjectRouter guards the
// silent-misrouting risk in production: its project router is path-only, so
// it also matches audit's requests, and Traefik would pick it whenever its
// default priority (rule length) beat the audit router's. The audit router
// must set an explicit priority above the project router's effective one.
// Local has no such fallback to out-rank - all three routers there are
// Host-scoped peers (TestServiceOperatorRouters_LocalProjectRouterIsScopedByHostAndServiceOperatorPaths
// guards that one instead), so this only runs against production.
func TestServiceOperatorRouters_AuditRouterOutranksTheProjectRouter(t *testing.T) {
	for _, tc := range auditServiceOperatorRoutersFiles {
		if tc.name != "production" {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			audit, ok := cfg.HTTP.Routers[auditServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", auditServiceOperatorRouter, tc.path)
			}
			project, ok := cfg.HTTP.Routers[tc.projectRoute]
			if !ok {
				t.Fatalf("router %q not found in %s", tc.projectRoute, tc.path)
			}
			if audit.Priority == nil {
				t.Fatal("audit router has no explicit priority")
			}
			projectPriority := len(project.Rule)
			if project.Priority != nil {
				projectPriority = *project.Priority
			}
			if *audit.Priority <= projectPriority {
				t.Fatalf("audit priority = %d, want > project's effective priority %d", *audit.Priority, projectPriority)
			}
		})
	}
}

// TestServiceOperatorRouters_AuditRouterIsInternalOnlyBehindForwardAuth guards
// the same two invariants as the project router: never the public "web"
// entryPoint (ADR-0029), and always ForwardAuth (the only source of the
// X-Minerva-Principal-* headers DescribeCatalog's caller guard reads).
func TestServiceOperatorRouters_AuditRouterIsInternalOnlyBehindForwardAuth(t *testing.T) {
	for _, tc := range auditServiceOperatorRoutersFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[auditServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", auditServiceOperatorRouter, tc.path)
			}
			if len(r.EntryPoints) == 0 {
				t.Fatal("no entryPoints set (Traefik would default to every entryPoint, including the public one)")
			}
			for _, ep := range r.EntryPoints {
				if ep == "web" {
					t.Fatalf("entryPoints = %v, must not include the public \"web\" entryPoint", r.EntryPoints)
				}
			}
			hasForwardAuth := false
			for _, mw := range r.Middlewares {
				if mw == "minerva-forwardauth-chain" {
					hasForwardAuth = true
				}
			}
			if !hasForwardAuth {
				t.Fatalf("middlewares = %v, want it to include \"minerva-forwardauth-chain\"", r.Middlewares)
			}
		})
	}
}

// TestServiceOperatorRouters_AuditRouterTargetsTheInternalListener guards that
// the backend is audit-admin's internal-only listener (:8088), which serves
// ServiceOperatorService - never its main listener (:8086), which does not.
func TestServiceOperatorRouters_AuditRouterTargetsTheInternalListener(t *testing.T) {
	for _, tc := range auditServiceOperatorRoutersFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[auditServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", auditServiceOperatorRouter, tc.path)
			}
			svc, ok := cfg.HTTP.Services[r.Service]
			if !ok || len(svc.LoadBalancer.Servers) == 0 {
				t.Fatalf("router references service %q, which has no loadBalancer.servers", r.Service)
			}
			if got := svc.LoadBalancer.Servers[0].URL; got != tc.wantBackend {
				t.Fatalf("backend url = %q, want %q", got, tc.wantBackend)
			}
		})
	}
}

// notificationServiceOperatorRouter is the third ServiceOperatorService
// implementer's router (Notification Service), mirroring
// auditServiceOperatorRouter's shape exactly.
const notificationServiceOperatorRouter = "service-operator-notification-api"

var notificationServiceOperatorRoutersFiles = []struct {
	name         string
	path         string
	wantHost     string
	wantBackend  string
	projectRoute string
}{
	{"production", "service-operator-routers.yml", "notification-operator.traefik.svc.cluster.local", "h2c://notification-worker.notification.svc.cluster.local:8092", "service-operator-project-api"},
	{"local", "../../../dev/traefik/local/service-operator-routers.yml", "notification-operator.localtest.me", "h2c://localhost:8092", "service-operator-project-api"},
}

func TestServiceOperatorRouters_NotificationRouterIsScopedByHostAndServiceOperatorPaths(t *testing.T) {
	for _, tc := range notificationServiceOperatorRoutersFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[notificationServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", notificationServiceOperatorRouter, tc.path)
			}
			want := "Host(`" + tc.wantHost + "`) && PathPrefix(`/paas.serviceoperator.v1.ServiceOperatorService/`)"
			if r.Rule != want {
				t.Fatalf("rule = %q, want %q", r.Rule, want)
			}
		})
	}
}

// Only production's project router is still a path-only fallback that needs
// out-ranking - see TestServiceOperatorRouters_AuditRouterOutranksTheProjectRouter's
// doc comment; local's project router is a Host-scoped peer instead
// (TestServiceOperatorRouters_LocalProjectRouterIsScopedByHostAndServiceOperatorPaths).
func TestServiceOperatorRouters_NotificationRouterOutranksTheProjectRouter(t *testing.T) {
	for _, tc := range notificationServiceOperatorRoutersFiles {
		if tc.name != "production" {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			notification, ok := cfg.HTTP.Routers[notificationServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", notificationServiceOperatorRouter, tc.path)
			}
			project, ok := cfg.HTTP.Routers[tc.projectRoute]
			if !ok {
				t.Fatalf("router %q not found in %s", tc.projectRoute, tc.path)
			}
			if notification.Priority == nil {
				t.Fatal("notification router has no explicit priority")
			}
			projectPriority := len(project.Rule)
			if project.Priority != nil {
				projectPriority = *project.Priority
			}
			if *notification.Priority <= projectPriority {
				t.Fatalf("notification priority = %d, want > project's effective priority %d", *notification.Priority, projectPriority)
			}
		})
	}
}

func TestServiceOperatorRouters_NotificationRouterIsInternalOnlyBehindForwardAuth(t *testing.T) {
	for _, tc := range notificationServiceOperatorRoutersFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[notificationServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", notificationServiceOperatorRouter, tc.path)
			}
			if len(r.EntryPoints) == 0 {
				t.Fatal("no entryPoints set (Traefik would default to every entryPoint, including the public one)")
			}
			for _, ep := range r.EntryPoints {
				if ep == "web" {
					t.Fatalf("entryPoints = %v, must not include the public \"web\" entryPoint", r.EntryPoints)
				}
			}
			hasForwardAuth := false
			for _, mw := range r.Middlewares {
				if mw == "minerva-forwardauth-chain" {
					hasForwardAuth = true
				}
			}
			if !hasForwardAuth {
				t.Fatalf("middlewares = %v, want it to include \"minerva-forwardauth-chain\"", r.Middlewares)
			}
		})
	}
}

func TestServiceOperatorRouters_NotificationRouterTargetsTheServiceOperatorListener(t *testing.T) {
	for _, tc := range notificationServiceOperatorRoutersFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[notificationServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", notificationServiceOperatorRouter, tc.path)
			}
			svc, ok := cfg.HTTP.Services[r.Service]
			if !ok || len(svc.LoadBalancer.Servers) == 0 {
				t.Fatalf("router references service %q, which has no loadBalancer.servers", r.Service)
			}
			if got := svc.LoadBalancer.Servers[0].URL; got != tc.wantBackend {
				t.Fatalf("backend url = %q, want %q", got, tc.wantBackend)
			}
		})
	}
}

// TestRouters_PublicFileNeverReferencesServiceOperatorService mirrors
// TestRouters_PublicFileNeverReferencesIamPlatformAdminService: guards
// against someone adding ServiceOperatorService as "just another router"
// inside the public routers.yml instead of this file's internal-only
// entryPoint.
func TestRouters_PublicFileNeverReferencesServiceOperatorService(t *testing.T) {
	data, err := os.ReadFile("routers.yml")
	if err != nil {
		t.Fatalf("read routers.yml: %v", err)
	}
	if strings.Contains(string(data), "ServiceOperatorService") {
		t.Fatal("routers.yml (served on the public \"web\" entryPoint) references ServiceOperatorService - it must stay only in service-operator-routers.yml's internal-only entryPoint")
	}
}
