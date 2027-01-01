package traefik

import (
	"slices"
	"testing"
)

// Application Service (docs/design/application-execution-design.md) adds two routes:
// the tenant-facing ApplicationService on the public "web" entryPoint (same
// same-origin/ForwardAuth split as the other tenant services), and its
// ServiceOperatorService on the internal entryPoint, told apart from the other
// implementers by Host (the gRPC :authority) like audit and notification.

const (
	applicationTenantRouter          = "web-console-application-admin-api"
	applicationServiceOperatorRouter = "service-operator-application-api"
	serviceOperatorPathPrefix        = "/paas.serviceoperator.v1.ServiceOperatorService/"
)

var applicationRouteFiles = []struct {
	name            string
	routersPath     string
	operatorPath    string
	wantOperatorHst string
	wantTenantURL   string
	wantOperatorURL string
}{
	{"production", "routers.yml", "service-operator-routers.yml", "application-operator.traefik.svc.cluster.local",
		"h2c://application-admin.application.svc.cluster.local", "h2c://application-admin.application.svc.cluster.local:8096"},
	{"local", "../../../dev/traefik/local/routers.yml", "../../../dev/traefik/local/service-operator-routers.yml", "application-operator.localtest.me",
		"h2c://localhost:8095", "h2c://localhost:8096"},
}

func TestApplicationTenantRouter_IsPublicBehindForwardAuthAndScopedToApplicationService(t *testing.T) {
	for _, tc := range applicationRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.routersPath)
			r, ok := cfg.HTTP.Routers[applicationTenantRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", applicationTenantRouter, tc.routersPath)
			}
			if want := "PathPrefix(`/paas.application.v1.ApplicationService/`)"; r.Rule != want {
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

func TestApplicationServiceOperatorRouter_IsHostScopedInternalOnlyAndOutranksProjectFallback(t *testing.T) {
	for _, tc := range applicationRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.operatorPath)
			r, ok := cfg.HTTP.Routers[applicationServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", applicationServiceOperatorRouter, tc.operatorPath)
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
