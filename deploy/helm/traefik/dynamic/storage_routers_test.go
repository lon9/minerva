package traefik

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// Storage Service (docs/design/storage-service-design.md) adds three routes: the
// tenant-facing StorageService on the public "web" entryPoint behind
// ForwardAuth, its ServiceOperatorService on the internal entryPoint (told
// apart from the other implementers by Host), and the Operator/trusted-system
// StoragePlatformAdminService (ADR-0092) on the internal entryPoint only.
// storage-admin serves the latter two on its internal-only listener
// (STORAGE_ADMIN_SERVICE_OPERATOR_HTTP_ADDR, :8102), separate from its public
// StorageService listener (STORAGE_ADMIN_HTTP_ADDR, :8101).

const (
	storageTenantRouter          = "web-console-storage-admin-api"
	storageServiceOperatorRouter = "service-operator-storage-api"
	storagePlatformRouter        = "storage-platform-api"
)

var storageRouteFiles = []struct {
	name            string
	routersPath     string
	operatorPath    string
	platformPath    string
	wantOperatorHst string
	wantTenantURL   string
	wantInternalURL string
}{
	{"production", "routers.yml", "service-operator-routers.yml", "storage-platform-routers.yml", "storage-operator.traefik.svc.cluster.local",
		"h2c://storage-admin.storage.svc.cluster.local", "h2c://storage-admin.storage.svc.cluster.local:8102"},
	{"local", "../../../dev/traefik/local/routers.yml", "../../../dev/traefik/local/service-operator-routers.yml", "../../../dev/traefik/local/storage-platform-routers.yml", "storage-operator.localtest.me",
		"h2c://localhost:8101", "h2c://localhost:8102"},
}

func TestStorageTenantRouter_IsPublicBehindForwardAuthAndScopedToStorageService(t *testing.T) {
	for _, tc := range storageRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.routersPath)
			r, ok := cfg.HTTP.Routers[storageTenantRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", storageTenantRouter, tc.routersPath)
			}
			if want := "PathPrefix(`/paas.storage.v1.StorageService/`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q (never the broader paas.storage.v1 package, which would expose StoragePlatformAdminService)", r.Rule, want)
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

func TestStorageServiceOperatorRouter_IsHostScopedInternalOnly(t *testing.T) {
	for _, tc := range storageRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.operatorPath)
			r, ok := cfg.HTTP.Routers[storageServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", storageServiceOperatorRouter, tc.operatorPath)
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
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantInternalURL {
				t.Fatalf("service %q servers = %v, want [%s]", r.Service, svc.LoadBalancer.Servers, tc.wantInternalURL)
			}
		})
	}
}

// StoragePlatformAdminService lets a trusted system service mint credentials
// for its own system buckets (ADR-0092). It must be reachable only on the
// internal entryPoint, and only after ForwardAuth, which is what sets the
// X-Minerva-Principal-* headers the handler's trusted-service guard reads.
func TestStoragePlatformRouter_IsInternalOnlyBehindForwardAuth(t *testing.T) {
	for _, tc := range storageRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.platformPath)
			r, ok := cfg.HTTP.Routers[storagePlatformRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", storagePlatformRouter, tc.platformPath)
			}
			if want := "PathPrefix(`/paas.storage.v1.StoragePlatformAdminService/`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q", r.Rule, want)
			}
			if !slices.Equal(r.EntryPoints, []string{"internal"}) {
				t.Fatalf("entryPoints = %v, want only the internal-only entryPoint", r.EntryPoints)
			}
			if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
				t.Fatalf("middlewares = %v, want it to include minerva-forwardauth-chain", r.Middlewares)
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantInternalURL {
				t.Fatalf("service %q servers = %v, want [%s] (the internal listener, not the public StorageService one)", r.Service, svc.LoadBalancer.Servers, tc.wantInternalURL)
			}
		})
	}
}

func TestRouters_PublicFilesNeverReferenceStoragePlatformAdminService(t *testing.T) {
	for _, path := range []string{"routers.yml", "../../../dev/traefik/local/routers.yml"} {
		t.Run(path, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			if strings.Contains(string(data), "StoragePlatformAdminService") {
				t.Fatalf("%s (served on the public \"web\" entryPoint) references StoragePlatformAdminService - it must stay only in storage-platform-routers.yml's internal-only entryPoint", path)
			}
		})
	}
}
