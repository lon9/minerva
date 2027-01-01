package traefik

import (
	"slices"
	"testing"
)

// KV Service (docs/design/kv-service-design.md) exposes the tenant-facing KVService on the
// public "web" entryPoint, behind ForwardAuth like every other tenant API. Its
// ServiceOperatorService has its own internal-only router (service-operator-routers.yml).
const kvTenantRouter = "web-console-kv-admin-api"

var kvRouteFiles = []struct {
	name        string
	routersPath string
	wantURL     string
}{
	{"production", "routers.yml", "h2c://kv-admin.kv.svc.cluster.local:8128"},
	{"local", "../../../dev/traefik/local/routers.yml", "h2c://localhost:8128"},
}

func TestKVTenantRouter_IsPublicBehindForwardAuthAndScopedToKVService(t *testing.T) {
	for _, tc := range kvRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.routersPath)
			r, ok := cfg.HTTP.Routers[kvTenantRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", kvTenantRouter, tc.routersPath)
			}
			if want := "PathPrefix(`/paas.kv.v1.KVService/`)"; r.Rule != want {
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

var kvOperatorRouteFiles = []struct {
	name, path, host, url string
}{
	{"production", "service-operator-routers.yml", "kv-operator.traefik.svc.cluster.local", "h2c://kv-admin.kv.svc.cluster.local:8129"},
	{"local", "../../../dev/traefik/local/service-operator-routers.yml", "kv-operator.localtest.me", "h2c://localhost:8129"},
}

func TestKVServiceOperatorRouter_IsHostScopedInternalOnlyAndOutranksProjectFallback(t *testing.T) {
	for _, tc := range kvOperatorRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers["service-operator-kv-api"]
			if !ok {
				t.Fatalf("router service-operator-kv-api not found in %s", tc.path)
			}
			if want := "Host(`" + tc.host + "`) && PathPrefix(`" + serviceOperatorPathPrefix + "`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q", r.Rule, want)
			}
			if !slices.Equal(r.EntryPoints, []string{"internal"}) {
				t.Fatalf("entryPoints = %v, want [internal]", r.EntryPoints)
			}
			if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
				t.Fatalf("middlewares = %v, want minerva-forwardauth-chain", r.Middlewares)
			}
			if r.Priority == nil || *r.Priority < 100 {
				t.Fatalf("priority = %v, want >= 100", r.Priority)
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.url {
				t.Fatalf("service %q servers = %v, want [%s]", r.Service, svc.LoadBalancer.Servers, tc.url)
			}
		})
	}
}
