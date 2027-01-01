package traefik

import (
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The Container Registry's public ingress (docs/design/container-registry-design.md,
// "registry.<domain>のTraefik IngressRoute"). docker/containerd speak the
// registry token flow themselves (401 + WWW-Authenticate -> realm), so unlike
// every other public route this one must NOT sit behind the JWT ForwardAuth
// (ADR-0002): authentication is registry-admin's /token endpoint (Basic /
// access token -> short-lived bearer) plus zot's own bearer verification.

const (
	registryTokenRouter = "registry-token"
	registryZotRouter   = "registry-zot"
	registryRateLimit   = "minerva-registry-ratelimit"
)

var registryIngressFiles = []struct {
	name      string
	path      string
	wantHost  string
	wantToken string
	wantZot   string
}{
	{"production", "registry-ingress-routers.yml", "registry.minerva.example",
		"http://registry-admin.registry.svc.cluster.local:8103",
		"http://zot.registry.svc.cluster.local:5000"},
	{"local", "../../../dev/traefik/local/registry-ingress-routers.yml", "registry.localtest.me",
		"http://localhost:8103",
		"http://localhost:5000"},
}

type rateLimitMiddleware struct {
	RateLimit *struct {
		Average int `yaml:"average"`
		Burst   int `yaml:"burst"`
	} `yaml:"rateLimit"`
}

func loadRegistryMiddlewares(t *testing.T, path string) map[string]rateLimitMiddleware {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc struct {
		HTTP struct {
			Middlewares map[string]rateLimitMiddleware `yaml:"middlewares"`
		} `yaml:"http"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	return doc.HTTP.Middlewares
}

func hasForwardAuth(middlewares []string) bool {
	return slices.Contains(middlewares, "minerva-forwardauth-chain") || slices.Contains(middlewares, "minerva-iam-forwardauth")
}

func TestRegistryIngress_TokenRouterIsHostScopedPublicAndNotForwardAuthed(t *testing.T) {
	for _, tc := range registryIngressFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[registryTokenRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", registryTokenRouter, tc.path)
			}
			if want := "Host(`" + tc.wantHost + "`) && Path(`/token`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q", r.Rule, want)
			}
			if !slices.Equal(r.EntryPoints, []string{"web"}) {
				t.Fatalf("entryPoints = %v, want [web]", r.EntryPoints)
			}
			if hasForwardAuth(r.Middlewares) {
				t.Fatalf("middlewares = %v, want no ForwardAuth (the token endpoint authenticates docker clients itself)", r.Middlewares)
			}
			if !slices.Contains(r.Middlewares, registryRateLimit) {
				t.Fatalf("middlewares = %v, want %s (credential brute-force guard)", r.Middlewares, registryRateLimit)
			}
			if r.Priority == nil || *r.Priority < 100 {
				t.Fatalf("priority = %v, want an explicit priority >= 100 so /token outranks the zot catch-all", r.Priority)
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantToken {
				t.Fatalf("service %q servers = %v, want [%s]", r.Service, svc.LoadBalancer.Servers, tc.wantToken)
			}
		})
	}
}

func TestRegistryIngress_ZotRouterIsHostScopedAndLeavesAuthToZot(t *testing.T) {
	for _, tc := range registryIngressFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[registryZotRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", registryZotRouter, tc.path)
			}
			if want := "Host(`" + tc.wantHost + "`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q", r.Rule, want)
			}
			if !slices.Equal(r.EntryPoints, []string{"web"}) {
				t.Fatalf("entryPoints = %v, want [web]", r.EntryPoints)
			}
			if hasForwardAuth(r.Middlewares) {
				t.Fatalf("middlewares = %v, want no ForwardAuth (zot verifies the bearer token itself)", r.Middlewares)
			}
			if !slices.Contains(r.Middlewares, registryRateLimit) {
				t.Fatalf("middlewares = %v, want %s", r.Middlewares, registryRateLimit)
			}
			for _, m := range r.Middlewares {
				if strings.Contains(strings.ToLower(m), "buffering") {
					t.Fatalf("middleware %q would buffer blob uploads in Traefik memory", m)
				}
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantZot {
				t.Fatalf("service %q servers = %v, want [%s]", r.Service, svc.LoadBalancer.Servers, tc.wantZot)
			}
		})
	}
}

func TestRegistryIngress_ZotRouterRanksBelowTokenRouter(t *testing.T) {
	for _, tc := range registryIngressFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			token := cfg.HTTP.Routers[registryTokenRouter]
			zot := cfg.HTTP.Routers[registryZotRouter]
			if token.Priority == nil {
				t.Fatalf("token router has no explicit priority")
			}
			if zot.Priority != nil && *zot.Priority >= *token.Priority {
				t.Fatalf("zot priority %d must be below token priority %d", *zot.Priority, *token.Priority)
			}
		})
	}
}

func TestRegistryIngress_RateLimitMiddlewareIsDefined(t *testing.T) {
	for _, tc := range registryIngressFiles {
		t.Run(tc.name, func(t *testing.T) {
			mw, ok := loadRegistryMiddlewares(t, tc.path)[registryRateLimit]
			if !ok || mw.RateLimit == nil {
				t.Fatalf("middleware %q with rateLimit not defined in %s", registryRateLimit, tc.path)
			}
			if mw.RateLimit.Average <= 0 || mw.RateLimit.Burst < mw.RateLimit.Average {
				t.Fatalf("rateLimit = %+v, want average > 0 and burst >= average", *mw.RateLimit)
			}
		})
	}
}

// The public ForwardAuth routers.yml must never absorb registry traffic: the
// registry ingress stays in its own file so ForwardAuth cannot be applied to it
// (it would break docker's token flow) by merging.
func TestRegistryIngress_NotMergedIntoPublicRoutersFile(t *testing.T) {
	for _, path := range []string{"routers.yml", "../../../dev/traefik/local/routers.yml"} {
		cfg := loadRoutersConfigFile(t, path)
		for _, name := range []string{registryTokenRouter, registryZotRouter} {
			if _, ok := cfg.HTTP.Routers[name]; ok {
				t.Fatalf("router %q must live in the registry ingress file, not %s", name, path)
			}
		}
	}
}
