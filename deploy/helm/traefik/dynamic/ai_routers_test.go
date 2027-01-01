package traefik

import (
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// AI Service (docs/design/ai-service-design.md 5) adds three routes to ai-admin: the tenant-facing
// AiService on the public "web" entryPoint (same-origin/ForwardAuth split as the other tenant
// services), its ServiceOperatorService on the internal entryPoint (told apart from the other
// implementers by Host, and served from ai-admin's dedicated :8126 listener), and the
// Operator-only AiOperatorService on the internal entryPoint in its own file. AiOperatorService is
// mounted on ai-admin's main listener (:8125) next to AiService, so the only thing keeping it off
// the public entryPoint is that its router lives in ai-operator-routers.yml.

const (
	aiTenantRouter          = "web-console-ai-admin-api"
	aiServiceOperatorRouter = "service-operator-ai-api"
	aiOperatorRouter        = "ai-operator-api"
)

var aiRouteFiles = []struct {
	name            string
	routersPath     string
	operatorPath    string
	aiOperatorPath  string
	wantOperatorHst string
	wantMainURL     string
	wantOperatorURL string
}{
	{"production", "routers.yml", "service-operator-routers.yml", "ai-operator-routers.yml",
		"ai-operator.traefik.svc.cluster.local",
		"h2c://ai-admin.ai.svc.cluster.local:8125", "h2c://ai-admin.ai.svc.cluster.local:8126"},
	{"local", "../../../dev/traefik/local/routers.yml", "../../../dev/traefik/local/service-operator-routers.yml", "../../../dev/traefik/local/ai-operator-routers.yml",
		"ai-operator.localtest.me",
		"h2c://localhost:8125", "h2c://localhost:8126"},
}

func TestAITenantRouter_IsPublicBehindForwardAuthAndScopedToAiService(t *testing.T) {
	for _, tc := range aiRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.routersPath)
			r, ok := cfg.HTTP.Routers[aiTenantRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", aiTenantRouter, tc.routersPath)
			}
			if want := "PathPrefix(`/paas.ai.v1.AiService/`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q (never AiOperatorService or ServiceOperatorService)", r.Rule, want)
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
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantMainURL {
				t.Fatalf("service %q servers = %v, want [%s] (ai-admin's main listener, not the service-operator one)", r.Service, svc.LoadBalancer.Servers, tc.wantMainURL)
			}
		})
	}
}

func TestAIServiceOperatorRouter_IsHostScopedInternalOnlyAndOutranksProjectFallback(t *testing.T) {
	for _, tc := range aiRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.operatorPath)
			r, ok := cfg.HTTP.Routers[aiServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", aiServiceOperatorRouter, tc.operatorPath)
			}
			if want := "Host(`" + tc.wantOperatorHst + "`) && PathPrefix(`" + serviceOperatorPathPrefix + "`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q", r.Rule, want)
			}
			if !slices.Equal(r.EntryPoints, []string{"internal"}) {
				t.Fatalf("entryPoints = %v, want only [internal]", r.EntryPoints)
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

// AiOperatorService's handler admits an Operator (is_operator claim) only, read from the headers
// ForwardAuth sets, so its whole network protection is the internal-only entryPoint plus
// ForwardAuth. It shares ai-admin's main listener with AiService, so the rule must match only its
// own procedure paths.
func TestAIOperatorRouter_IsInternalOnlyForwardAuthedAndScopedToItsOwnService(t *testing.T) {
	for _, tc := range aiRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.aiOperatorPath)
			r, ok := cfg.HTTP.Routers[aiOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", aiOperatorRouter, tc.aiOperatorPath)
			}
			if want := "PathPrefix(`/paas.ai.v1.AiOperatorService/`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q (never AiService or ServiceOperatorService)", r.Rule, want)
			}
			if !slices.Equal(r.EntryPoints, []string{"internal"}) {
				t.Fatalf("entryPoints = %v, want only [internal]", r.EntryPoints)
			}
			if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
				t.Fatalf("middlewares = %v, want it to include minerva-forwardauth-chain", r.Middlewares)
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantMainURL {
				t.Fatalf("service %q servers = %v, want [%s] (the listener AiOperatorService is mounted on)", r.Service, svc.LoadBalancer.Servers, tc.wantMainURL)
			}
		})
	}
}

func TestRouters_PublicFilesNeverReferenceAiOperatorService(t *testing.T) {
	for _, path := range []string{"routers.yml", "../../../dev/traefik/local/routers.yml"} {
		t.Run(path, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			if strings.Contains(string(data), "AiOperatorService") {
				t.Fatalf("%s (served on the public \"web\" entryPoint) references AiOperatorService - it must stay only in ai-operator-routers.yml's internal-only entryPoint", path)
			}
		})
	}
}

// No router in any AI file may put AiOperatorService or ServiceOperatorService on "web", wherever
// it is defined.
func TestAIRouters_OperatorProceduresNeverOnWebEntryPoint(t *testing.T) {
	for _, tc := range aiRouteFiles {
		for _, path := range []string{tc.routersPath, tc.operatorPath, tc.aiOperatorPath} {
			t.Run(tc.name+"/"+path, func(t *testing.T) {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("read %s: %v", path, err)
				}
				var cfg routersConfig
				if err := yaml.Unmarshal(data, &cfg); err != nil {
					t.Fatalf("unmarshal %s: %v", path, err)
				}
				for name, r := range cfg.HTTP.Routers {
					exposesOperator := strings.Contains(r.Rule, "AiOperatorService") ||
						(strings.Contains(r.Rule, serviceOperatorPathPrefix) && strings.Contains(r.Rule, "ai-operator"))
					if exposesOperator && slices.Contains(r.EntryPoints, "web") {
						t.Fatalf("router %q in %s exposes an AI operator procedure on the public web entryPoint", name, path)
					}
				}
			})
		}
	}
}
