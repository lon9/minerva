package traefik

import (
	"slices"
	"testing"
)

// Workload Observability Service (docs/design/workload-observability-design.md) adds the same two
// routes as Application Service: the tenant-facing WorkloadObservabilityService on the public
// "web" entryPoint behind ForwardAuth, and its ServiceOperatorService on the
// internal entryPoint, told apart from the other implementers by Host.

const (
	workloadobsTenantRouter          = "web-console-workloadobs-admin-api"
	workloadobsServiceOperatorRouter = "service-operator-workloadobs-api"
)

var workloadobsRouteFiles = []struct {
	name            string
	routersPath     string
	operatorPath    string
	wantOperatorHst string
	wantTenantURL   string
	wantOperatorURL string
}{
	{"production", "routers.yml", "service-operator-routers.yml", "workloadobs-operator.traefik.svc.cluster.local",
		"h2c://workloadobs-admin.workloadobs.svc.cluster.local", "h2c://workloadobs-admin.workloadobs.svc.cluster.local:8110"},
	{"local", "../../../dev/traefik/local/routers.yml", "../../../dev/traefik/local/service-operator-routers.yml", "workloadobs-operator.localtest.me",
		"h2c://localhost:8109", "h2c://localhost:8110"},
}

func TestWorkloadobsTenantRouter_IsPublicBehindForwardAuthAndScopedToWorkloadObservabilityService(t *testing.T) {
	for _, tc := range workloadobsRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.routersPath)
			r, ok := cfg.HTTP.Routers[workloadobsTenantRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", workloadobsTenantRouter, tc.routersPath)
			}
			if want := "PathPrefix(`/paas.workloadobs.v1.WorkloadObservabilityService/`)"; r.Rule != want {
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

func TestWorkloadobsServiceOperatorRouter_IsHostScopedInternalOnlyAndOutranksProjectFallback(t *testing.T) {
	for _, tc := range workloadobsRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.operatorPath)
			r, ok := cfg.HTTP.Routers[workloadobsServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", workloadobsServiceOperatorRouter, tc.operatorPath)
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
