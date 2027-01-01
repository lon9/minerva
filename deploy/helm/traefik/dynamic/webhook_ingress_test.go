package traefik

import (
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The Git push webhook receiver's public ingress (ADR-0084). Git hosts cannot
// present a Minerva JWT, so unlike every other public route this one must NOT
// sit behind the JWT ForwardAuth (ADR-0002): application-webhook authenticates
// each request by the Application's own webhook secret. It shares the console/
// API origin (no Host rule) but is never mounted on the tenant "apps" entryPoint.

const (
	webhookRouter    = "application-webhook"
	webhookRateLimit = "minerva-webhook-ratelimit"
	webhookBodyLimit = "minerva-webhook-bodylimit"
	// webhookMaxBody mirrors services/application/webhook.DefaultMaxBodyBytes (1 MiB).
	webhookMaxBody = 1 << 20
)

var webhookIngressFiles = []struct {
	name    string
	path    string
	wantURL string
}{
	{"production", "webhook-ingress-routers.yml",
		"http://application-webhook.paas-system.svc.cluster.local:8108"},
	{"local", "../../../dev/traefik/local/webhook-ingress-routers.yml", "http://localhost:8108"},
}

type webhookMiddlewares struct {
	RateLimit *struct {
		Average int `yaml:"average"`
		Burst   int `yaml:"burst"`
	} `yaml:"rateLimit"`
	Buffering *struct {
		MaxRequestBodyBytes int64 `yaml:"maxRequestBodyBytes"`
	} `yaml:"buffering"`
}

func loadWebhookMiddlewares(t *testing.T, path string) map[string]webhookMiddlewares {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc struct {
		HTTP struct {
			Middlewares map[string]webhookMiddlewares `yaml:"middlewares"`
		} `yaml:"http"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	return doc.HTTP.Middlewares
}

func TestWebhookIngress_RouterIsPathScopedPublicAndNotForwardAuthed(t *testing.T) {
	for _, tc := range webhookIngressFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[webhookRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", webhookRouter, tc.path)
			}
			if want := "PathPrefix(`/webhooks/git/`) || Path(`/webhooks/github-app`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q", r.Rule, want)
			}
			if !slices.Equal(r.EntryPoints, []string{"web"}) {
				t.Fatalf("entryPoints = %v, want [web] (never the tenant apps entryPoint)", r.EntryPoints)
			}
			if hasForwardAuth(r.Middlewares) {
				t.Fatalf("middlewares = %v, want no ForwardAuth (Git hosts cannot present a JWT)", r.Middlewares)
			}
			for _, want := range []string{"minerva-strip-forwarded-principal-headers", webhookRateLimit, webhookBodyLimit} {
				if !slices.Contains(r.Middlewares, want) {
					t.Fatalf("middlewares = %v, want %s", r.Middlewares, want)
				}
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantURL {
				t.Fatalf("service %q servers = %v, want [%s]", r.Service, svc.LoadBalancer.Servers, tc.wantURL)
			}
		})
	}
}

func TestWebhookIngress_RateLimitAndBodyLimitAreDefined(t *testing.T) {
	for _, tc := range webhookIngressFiles {
		t.Run(tc.name, func(t *testing.T) {
			mws := loadWebhookMiddlewares(t, tc.path)
			rl, ok := mws[webhookRateLimit]
			if !ok || rl.RateLimit == nil {
				t.Fatalf("middleware %q with rateLimit not defined in %s", webhookRateLimit, tc.path)
			}
			if rl.RateLimit.Average <= 0 || rl.RateLimit.Burst < rl.RateLimit.Average {
				t.Fatalf("rateLimit = %+v, want average > 0 and burst >= average", *rl.RateLimit)
			}
			bl, ok := mws[webhookBodyLimit]
			if !ok || bl.Buffering == nil {
				t.Fatalf("middleware %q with buffering not defined in %s", webhookBodyLimit, tc.path)
			}
			if bl.Buffering.MaxRequestBodyBytes != webhookMaxBody {
				t.Fatalf("maxRequestBodyBytes = %d, want %d (the receiver's default body cap)", bl.Buffering.MaxRequestBodyBytes, webhookMaxBody)
			}
		})
	}
}

// The webhook ingress stays in its own file so ForwardAuth cannot be applied to
// it by merging, and so no ForwardAuth router file ever absorbs the path.
func TestWebhookIngress_NotMergedIntoOtherRouterFiles(t *testing.T) {
	for _, path := range []string{"routers.yml", "../../../dev/traefik/local/routers.yml"} {
		cfg := loadRoutersConfigFile(t, path)
		for name, r := range cfg.HTTP.Routers {
			if name == webhookRouter || strings.Contains(r.Rule, "/webhooks/") {
				t.Fatalf("router %q must live in the webhook ingress file, not %s", name, path)
			}
		}
	}
}
