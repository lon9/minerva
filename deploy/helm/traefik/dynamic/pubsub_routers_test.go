package traefik

import (
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// PubSub Service (docs/design/pubsub-service-design.md) adds three routes: the
// tenant-facing PubSubService on the public "web" entryPoint (same
// same-origin/ForwardAuth split as the other tenant services), its
// ServiceOperatorService on the internal entryPoint (told apart from the other
// implementers by Host), and the operator-only PubSubPlatformAdminService on
// the internal entryPoint in its own file.

const (
	pubsubTenantRouter          = "web-console-pubsub-admin-api"
	pubsubServiceOperatorRouter = "service-operator-pubsub-api"
	pubsubPlatformRouter        = "pubsub-platform-api"
)

var pubsubRouteFiles = []struct {
	name            string
	routersPath     string
	operatorPath    string
	platformPath    string
	wantOperatorHst string
	wantTenantURL   string
	wantOperatorURL string
}{
	{"production", "routers.yml", "service-operator-routers.yml", "pubsub-platform-routers.yml",
		"pubsub-operator.traefik.svc.cluster.local",
		"h2c://pubsub-admin.pubsub.svc.cluster.local:8113", "h2c://pubsub-admin.pubsub.svc.cluster.local:8114"},
	{"local", "../../../dev/traefik/local/routers.yml", "../../../dev/traefik/local/service-operator-routers.yml", "../../../dev/traefik/local/pubsub-platform-routers.yml",
		"pubsub-operator.localtest.me",
		"h2c://localhost:8113", "h2c://localhost:8114"},
}

func TestPubSubTenantRouter_IsPublicBehindForwardAuthAndScopedToPubSubService(t *testing.T) {
	for _, tc := range pubsubRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.routersPath)
			r, ok := cfg.HTTP.Routers[pubsubTenantRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", pubsubTenantRouter, tc.routersPath)
			}
			if want := "PathPrefix(`/paas.pubsub.v1.PubSubService/`)"; r.Rule != want {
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

func TestPubSubServiceOperatorRouter_IsHostScopedInternalOnlyAndOutranksProjectFallback(t *testing.T) {
	for _, tc := range pubsubRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.operatorPath)
			r, ok := cfg.HTTP.Routers[pubsubServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", pubsubServiceOperatorRouter, tc.operatorPath)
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

// PubSubPlatformAdminService has no CheckPermission guard (the handler admits
// trusted system services only), so its whole protection is the internal-only
// entryPoint plus ForwardAuth. It shares the ServiceOperatorService listener,
// so the rule must match only its own procedure paths.
func TestPubSubPlatformRouter_IsInternalOnlyForwardAuthedAndScopedToItsOwnService(t *testing.T) {
	for _, tc := range pubsubRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			data, err := os.ReadFile(tc.platformPath)
			if err != nil {
				t.Fatalf("read %s: %v", tc.platformPath, err)
			}
			var cfg routersConfig
			if err := yaml.Unmarshal(data, &cfg); err != nil {
				t.Fatalf("unmarshal %s: %v", tc.platformPath, err)
			}
			r, ok := cfg.HTTP.Routers[pubsubPlatformRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", pubsubPlatformRouter, tc.platformPath)
			}
			if want := "PathPrefix(`/paas.pubsub.v1.PubSubPlatformAdminService/`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q (never PubSubService or ServiceOperatorService)", r.Rule, want)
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

func TestRouters_PublicFilesNeverReferencePubSubPlatformAdminService(t *testing.T) {
	for _, path := range []string{"routers.yml", "../../../dev/traefik/local/routers.yml"} {
		t.Run(path, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			if strings.Contains(string(data), "PubSubPlatformAdminService") {
				t.Fatalf("%s (served on the public \"web\" entryPoint) references PubSubPlatformAdminService - it must stay only in pubsub-platform-routers.yml's internal-only entryPoint", path)
			}
		})
	}
}
