package traefik

import (
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Routing Service (docs/design/routing-service-design.md) adds three routes: the
// tenant-facing RoutingService on the public "web" entryPoint (same
// same-origin/ForwardAuth split as the other tenant services), its
// ServiceOperatorService on the internal entryPoint (told apart from the other
// implementers by Host), and the operator-only RoutingPlatformAdminService on
// the internal entryPoint in its own file.

const (
	routingTenantRouter          = "web-console-routing-admin-api"
	routingServiceOperatorRouter = "service-operator-routing-api"
	routingPlatformRouter        = "routing-platform-api"
)

var routingRouteFiles = []struct {
	name            string
	routersPath     string
	operatorPath    string
	platformPath    string
	wantOperatorHst string
	wantTenantURL   string
	wantOperatorURL string
}{
	{"production", "routers.yml", "service-operator-routers.yml", "routing-platform-routers.yml",
		"routing-operator.traefik.svc.cluster.local",
		"h2c://routing-admin.routing.svc.cluster.local:8111", "h2c://routing-admin.routing.svc.cluster.local:8112"},
	{"local", "../../../dev/traefik/local/routers.yml", "../../../dev/traefik/local/service-operator-routers.yml", "../../../dev/traefik/local/routing-platform-routers.yml",
		"routing-operator.localtest.me",
		"h2c://localhost:8111", "h2c://localhost:8112"},
}

func TestRoutingTenantRouter_IsPublicBehindForwardAuthAndScopedToRoutingService(t *testing.T) {
	for _, tc := range routingRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.routersPath)
			r, ok := cfg.HTTP.Routers[routingTenantRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", routingTenantRouter, tc.routersPath)
			}
			if want := "PathPrefix(`/paas.routing.v1.RoutingService/`)"; r.Rule != want {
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

func TestRoutingServiceOperatorRouter_IsHostScopedInternalOnlyAndOutranksProjectFallback(t *testing.T) {
	for _, tc := range routingRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.operatorPath)
			r, ok := cfg.HTTP.Routers[routingServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", routingServiceOperatorRouter, tc.operatorPath)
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

// RoutingPlatformAdminService has no CheckPermission guard (the handler admits
// trusted system services only), so its whole protection is the internal-only
// entryPoint plus ForwardAuth. It shares the ServiceOperatorService listener,
// so the rule must match only its own procedure paths.
func TestRoutingPlatformRouter_IsInternalOnlyForwardAuthedAndScopedToItsOwnService(t *testing.T) {
	for _, tc := range routingRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			data, err := os.ReadFile(tc.platformPath)
			if err != nil {
				t.Fatalf("read %s: %v", tc.platformPath, err)
			}
			var cfg routersConfig
			if err := yaml.Unmarshal(data, &cfg); err != nil {
				t.Fatalf("unmarshal %s: %v", tc.platformPath, err)
			}
			r, ok := cfg.HTTP.Routers[routingPlatformRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", routingPlatformRouter, tc.platformPath)
			}
			if want := "PathPrefix(`/paas.routing.v1.RoutingPlatformAdminService/`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q (never RoutingService or ServiceOperatorService)", r.Rule, want)
			}
			if !slices.Equal(r.EntryPoints, []string{"internal"}) {
				t.Fatalf("entryPoints = %v, want only [internal]", r.EntryPoints)
			}
			if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
				t.Fatalf("middlewares = %v, want it to include minerva-forwardauth-chain", r.Middlewares)
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantOperatorURL {
				t.Fatalf("service %q servers = %v, want [%s]", r.Service, svc.LoadBalancer.Servers, tc.wantOperatorURL)
			}
		})
	}
}

func TestRouters_PublicFilesNeverReferenceRoutingPlatformAdminService(t *testing.T) {
	for _, path := range []string{"routers.yml", "../../../dev/traefik/local/routers.yml"} {
		t.Run(path, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			if strings.Contains(string(data), "RoutingPlatformAdminService") {
				t.Fatalf("%s (served on the public \"web\" entryPoint) references RoutingPlatformAdminService - it must stay only in routing-platform-routers.yml's internal-only entryPoint", path)
			}
		})
	}
}
