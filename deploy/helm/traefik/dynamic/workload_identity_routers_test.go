package traefik

import (
	"os"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

const workloadIdentityRouter = "workload-identity-exchange-api"

// TestWorkloadIdentityRouters_RouterHasNoForwardAuthMiddleware guards the
// reason this router exists: ExchangeWorkloadIdentityToken is how a Pod gets
// its first Bearer token (ADR-0063/0067), so ForwardAuth would reject every
// caller. The projected ServiceAccountToken in the request body is verified by
// IAM Admin itself.
func TestWorkloadIdentityRouters_RouterHasNoForwardAuthMiddleware(t *testing.T) {
	cfg := loadRoutersConfigFile(t, "workload-identity-routers.yml")
	r, ok := cfg.HTTP.Routers[workloadIdentityRouter]
	if !ok {
		t.Fatalf("router %q not found", workloadIdentityRouter)
	}
	if slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
		t.Fatalf("middlewares = %v, must not include minerva-forwardauth-chain", r.Middlewares)
	}
}

// TestWorkloadIdentityRouters_RuleIsExactlyTheExchangeProcedure guards that the
// unauthenticated route can never widen to the rest of IamWorkloadIdentityService
// or to IamAdminService: only the one Bearer-less procedure is exposed.
func TestWorkloadIdentityRouters_RuleIsExactlyTheExchangeProcedure(t *testing.T) {
	cfg := loadRoutersConfigFile(t, "workload-identity-routers.yml")
	r, ok := cfg.HTTP.Routers[workloadIdentityRouter]
	if !ok {
		t.Fatalf("router %q not found", workloadIdentityRouter)
	}
	want := "Path(`/paas.iam.v1.IamWorkloadIdentityService/ExchangeWorkloadIdentityToken`)"
	if r.Rule != want {
		t.Fatalf("rule = %q, want %q", r.Rule, want)
	}
}

func TestWorkloadIdentityRouters_RouterIsOnTheWebEntryPointAndOutranksTheStaticCatchAll(t *testing.T) {
	cfg := loadRoutersConfigFile(t, "workload-identity-routers.yml")
	r, ok := cfg.HTTP.Routers[workloadIdentityRouter]
	if !ok {
		t.Fatalf("router %q not found", workloadIdentityRouter)
	}
	if !slices.Equal(r.EntryPoints, []string{"web"}) {
		t.Fatalf("entryPoints = %v, want [web]", r.EntryPoints)
	}
	static := loadRoutersConfig(t).HTTP.Routers["web-console-static"]
	if r.Priority == nil || static.Priority == nil || *r.Priority <= *static.Priority {
		t.Fatalf("priority = %v, want an explicit priority above web-console-static's %v", r.Priority, static.Priority)
	}
}

func TestWorkloadIdentityRouters_ServiceTargetsIAMAdminPublicListener(t *testing.T) {
	cfg := loadRoutersConfigFile(t, "workload-identity-routers.yml")
	r := cfg.HTTP.Routers[workloadIdentityRouter]
	svc, ok := cfg.HTTP.Services[r.Service]
	if !ok || len(svc.LoadBalancer.Servers) == 0 {
		t.Fatalf("service %q has no backend", r.Service)
	}
	// The public listener (IAM_ADMIN_HTTP_ADDR), not the internal :8083 platform listener.
	if got := svc.LoadBalancer.Servers[0].URL; got != "h2c://iam-admin.iam.svc.cluster.local" {
		t.Fatalf("backend = %q, want h2c://iam-admin.iam.svc.cluster.local", got)
	}
}

// TestWorkloadIdentityRouters_RouteIsRateAndConcurrencyLimited guards the
// compensation for dropping ForwardAuth: an unauthenticated route that costs a
// DB lookup and a Hydra call per request must be throttled at the edge.
func TestWorkloadIdentityRouters_RouteIsRateAndConcurrencyLimited(t *testing.T) {
	data, err := os.ReadFile("workload-identity-routers.yml")
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		HTTP struct {
			Middlewares map[string]map[string]any `yaml:"middlewares"`
		} `yaml:"http"`
	}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	cfg := loadRoutersConfigFile(t, "workload-identity-routers.yml")
	r := cfg.HTTP.Routers[workloadIdentityRouter]

	kinds := map[string]bool{}
	for _, name := range r.Middlewares {
		mw, ok := raw.HTTP.Middlewares[name]
		if !ok {
			t.Fatalf("router references middleware %q which the file does not define", name)
		}
		for kind := range mw {
			kinds[kind] = true
		}
	}
	for _, want := range []string{"rateLimit", "inFlightReq"} {
		if !kinds[want] {
			t.Errorf("router middlewares lack a %s middleware (have %v)", want, kinds)
		}
	}
}

// TestWorkloadIdentityRouters_LocalCopyMatchesProductionExceptBackend guards
// that the local-dev copy keeps the production security properties (exact
// rule, no ForwardAuth, throttling) and differs only by pointing at localhost.
func TestWorkloadIdentityRouters_LocalCopyMatchesProductionExceptBackend(t *testing.T) {
	prod := loadRoutersConfigFile(t, "workload-identity-routers.yml")
	local := loadRoutersConfigFile(t, "../../../dev/traefik/local/workload-identity-routers.yml")

	pr, lr := prod.HTTP.Routers[workloadIdentityRouter], local.HTTP.Routers[workloadIdentityRouter]
	if lr.Rule != pr.Rule {
		t.Errorf("local rule = %q, want %q", lr.Rule, pr.Rule)
	}
	if !slices.Equal(lr.EntryPoints, pr.EntryPoints) {
		t.Errorf("local entryPoints = %v, want %v", lr.EntryPoints, pr.EntryPoints)
	}
	if !slices.Equal(lr.Middlewares, pr.Middlewares) {
		t.Errorf("local middlewares = %v, want %v", lr.Middlewares, pr.Middlewares)
	}
	if slices.Contains(lr.Middlewares, "minerva-forwardauth-chain") {
		t.Error("local router must not include minerva-forwardauth-chain")
	}
	svc, ok := local.HTTP.Services[lr.Service]
	if !ok || len(svc.LoadBalancer.Servers) == 0 {
		t.Fatalf("local service %q has no backend", lr.Service)
	}
	if got := svc.LoadBalancer.Servers[0].URL; got != "h2c://localhost:8081" {
		t.Errorf("local backend = %q, want h2c://localhost:8081", got)
	}
}
