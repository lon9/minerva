package traefik

import (
	"slices"
	"testing"
)

// Container Registry (docs/design/container-registry-design.md) exposes its
// ServiceOperatorService (OnProjectDeleted, DescribeCatalog) on the internal
// entryPoint, told apart from the other implementers by Host. registry-admin
// serves it on its internal-only listener
// (REGISTRY_ADMIN_SERVICE_OPERATOR_HTTP_ADDR, :8104), never on the token
// endpoint's :8103 or the tenant RegistryService's :8105.

const registryServiceOperatorRouter = "service-operator-registry-api"

var registryRouteFiles = []struct {
	name            string
	operatorPath    string
	wantOperatorHst string
	wantInternalURL string
}{
	{"production", "service-operator-routers.yml", "registry-operator.traefik.svc.cluster.local",
		"h2c://registry-admin.registry.svc.cluster.local:8104"},
	{"local", "../../../dev/traefik/local/service-operator-routers.yml", "registry-operator.localtest.me",
		"h2c://localhost:8104"},
}

func TestRegistryServiceOperatorRouter_IsHostScopedInternalOnly(t *testing.T) {
	for _, tc := range registryRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.operatorPath)
			r, ok := cfg.HTTP.Routers[registryServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", registryServiceOperatorRouter, tc.operatorPath)
			}
			if want := "Host(`" + tc.wantOperatorHst + "`) && PathPrefix(`" + serviceOperatorPathPrefix + "`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q", r.Rule, want)
			}
			if !slices.Equal(r.EntryPoints, []string{"internal"}) {
				t.Fatalf("entryPoints = %v, want only the internal-only entryPoint", r.EntryPoints)
			}
			if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
				t.Fatalf("middlewares = %v, want it to include minerva-forwardauth-chain", r.Middlewares)
			}
			if r.Priority == nil || *r.Priority < 100 {
				t.Fatalf("priority = %v, want an explicit priority >= 100 (above the project path-only fallback)", r.Priority)
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantInternalURL {
				t.Fatalf("service %q servers = %v, want [%s]", r.Service, svc.LoadBalancer.Servers, tc.wantInternalURL)
			}
		})
	}
}

// The tenant-facing RegistryService (repository/tag list and delete, served on
// registry-admin's REGISTRY_ADMIN_API_HTTP_ADDR, :8105) is what the Web Console
// and CLI call. Unlike the token endpoint (:8103, which does its own Basic /
// bearer auth for docker clients and is routed by the registry ingress, not
// here), it sits on the public "web" entryPoint behind ForwardAuth.

const registryTenantRouter = "web-console-registry-admin-api"

var registryTenantRouteFiles = []struct {
	name          string
	routersPath   string
	wantTenantURL string
}{
	{"production", "routers.yml", "h2c://registry-admin.registry.svc.cluster.local:8105"},
	{"local", "../../../dev/traefik/local/routers.yml", "h2c://localhost:8105"},
}

func TestRegistryTenantRouter_IsPublicBehindForwardAuthAndScopedToRegistryService(t *testing.T) {
	for _, tc := range registryTenantRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.routersPath)
			r, ok := cfg.HTTP.Routers[registryTenantRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", registryTenantRouter, tc.routersPath)
			}
			if want := "PathPrefix(`/paas.registry.v1.RegistryService/`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q (never the broader paas.registry.v1 package, which would also match the ServiceOperatorService)", r.Rule, want)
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
