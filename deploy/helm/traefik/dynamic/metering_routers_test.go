package traefik

import (
	"slices"
	"testing"
)

// Metering Service (docs/design/metering-service-design.md 6.1) exposes the
// tenant-facing MeteringService on the public "web" entryPoint, behind
// ForwardAuth like every other tenant API. UsageSourceService is deliberately
// not matched: it is reached only through the internal usage-source routers
// (usage_source_routers_test.go pins that).
const meteringTenantRouter = "web-console-metering-admin-api"

var meteringRouteFiles = []struct {
	name        string
	routersPath string
	wantURL     string
}{
	{"production", "routers.yml", "h2c://metering-admin.metering.svc.cluster.local:8123"},
	{"local", "../../../dev/traefik/local/routers.yml", "h2c://localhost:8123"},
}

func TestMeteringTenantRouter_IsPublicBehindForwardAuthAndScopedToMeteringService(t *testing.T) {
	for _, tc := range meteringRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.routersPath)
			r, ok := cfg.HTTP.Routers[meteringTenantRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", meteringTenantRouter, tc.routersPath)
			}
			if want := "PathPrefix(`/paas.metering.v1.MeteringService/`)"; r.Rule != want {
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
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantURL {
				t.Fatalf("service %q servers = %v, want [%s]", r.Service, svc.LoadBalancer.Servers, tc.wantURL)
			}
		})
	}
}
