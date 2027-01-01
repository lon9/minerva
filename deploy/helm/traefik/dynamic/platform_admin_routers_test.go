package traefik

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// loadPlatformAdminRoutersConfig loads platform-admin-routers.yml - a
// separate dynamic-config file from routers.yml (ADR-0022 Decision 3):
// IamPlatformAdminService must never be reachable from the public "web"
// entryPoint routers.yml's routers are exposed through, so it lives in its
// own file on its own entryPoint rather than as another router alongside
// the public ones.
func loadPlatformAdminRoutersConfig(t *testing.T) routersConfig {
	t.Helper()
	data, err := os.ReadFile("platform-admin-routers.yml")
	if err != nil {
		t.Fatalf("read platform-admin-routers.yml: %v", err)
	}
	var cfg routersConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal platform-admin-routers.yml: %v", err)
	}
	return cfg
}

// TestPlatformAdminRouters_RouterMatchesOnlyIamPlatformAdminServiceProcedurePaths
// mirrors TestRouters_IamAdminAPIRouterMatchesOnlyIamAdminServiceProcedurePaths:
// the rule must scope to IamPlatformAdminService's own procedure-path prefix
// (iamv1connect.IamPlatformAdminServiceName), not a broader "paas.iam.v1."
// package prefix that would also match IamAdminService/IamAuthzService.
func TestPlatformAdminRouters_RouterMatchesOnlyIamPlatformAdminServiceProcedurePaths(t *testing.T) {
	cfg := loadPlatformAdminRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["iam-platform-admin-api"]
	if !ok {
		t.Fatal(`router "iam-platform-admin-api" not found`)
	}
	const want = "PathPrefix(`/paas.iam.v1.IamPlatformAdminService/`)"
	if r.Rule != want {
		t.Fatalf("rule = %q, want %q (IamPlatformAdminService only)", r.Rule, want)
	}
}

// TestPlatformAdminRouters_RouterIsNotOnThePublicWebEntryPoint guards
// ADR-0022's core risk ("Ingress/ルーティング設定が誤って公開Traefik route
// に...乗せてしまうと、この特権サーフェス全体が露出する"): this router must
// be reachable only via a distinct, internal-only entryPoint, never "web" -
// the same entryPoint routers.yml's public IAM Admin/Project Service/static
// routers use.
func TestPlatformAdminRouters_RouterIsNotOnThePublicWebEntryPoint(t *testing.T) {
	cfg := loadPlatformAdminRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["iam-platform-admin-api"]
	if !ok {
		t.Fatal(`router "iam-platform-admin-api" not found`)
	}
	if len(r.EntryPoints) == 0 {
		t.Fatal("iam-platform-admin-api has no entryPoints set (Traefik would default to every configured entryPoint, including the public one)")
	}
	for _, ep := range r.EntryPoints {
		if ep == "web" {
			t.Fatalf("entryPoints = %v, must not include the public \"web\" entryPoint", r.EntryPoints)
		}
	}
}

// TestPlatformAdminRouters_RouterHasForwardAuthMiddleware guards ADR-0023
// Decision 1: this surface must require ForwardAuth (AuthN, individual
// accountability) even though it still has no CheckPermission (AuthZ) guard
// (ADR-0022 Decision 1, unchanged).
func TestPlatformAdminRouters_RouterHasForwardAuthMiddleware(t *testing.T) {
	cfg := loadPlatformAdminRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["iam-platform-admin-api"]
	if !ok {
		t.Fatal(`router "iam-platform-admin-api" not found`)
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

// TestPlatformAdminRouters_HasABackendService guards that the router
// references a service with a load-balancer target configured, the same
// sanity check TestRouters_BothRoutersHaveNonEmptyServiceBackends applies
// to the public routers.
func TestPlatformAdminRouters_HasABackendService(t *testing.T) {
	cfg := loadPlatformAdminRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["iam-platform-admin-api"]
	if !ok {
		t.Fatal(`router "iam-platform-admin-api" not found`)
	}
	svc, ok := cfg.HTTP.Services[r.Service]
	if !ok {
		t.Fatalf("router references service %q, which has no http.services entry", r.Service)
	}
	if len(svc.LoadBalancer.Servers) == 0 || svc.LoadBalancer.Servers[0].URL == "" {
		t.Fatalf("service %q has no loadBalancer.servers[].url configured", r.Service)
	}
}

// TestRouters_PublicFileNeverReferencesIamPlatformAdminService guards
// against ADR-0022's exact accident scenario: someone adding
// IamPlatformAdminService as "just another router" inside the public
// routers.yml instead of platform-admin-routers.yml's separate entryPoint.
func TestRouters_PublicFileNeverReferencesIamPlatformAdminService(t *testing.T) {
	data, err := os.ReadFile("routers.yml")
	if err != nil {
		t.Fatalf("read routers.yml: %v", err)
	}
	if strings.Contains(string(data), "IamPlatformAdminService") {
		t.Fatal("routers.yml (served on the public \"web\" entryPoint) references IamPlatformAdminService - it must stay only in platform-admin-routers.yml's internal-only entryPoint")
	}
}
