package traefik

import (
	"slices"
	"testing"
)

// Workload-cluster controllers (orchestrator, build-controller,
// database-backup-credentials) fetch their access tokens with client_credentials
// from Hydra. Dev reaches Hydra directly; production publishes only the token
// endpoint, by host and exact path, on the workload entryPoint. The client secret
// is the authentication, so there is no ForwardAuth.
func TestWorkloadHydraTokenRouter_ExposesOnlyTheTokenEndpointByHost(t *testing.T) {
	// Arrange
	cfg := loadRoutersConfigFile(t, "workload-platform-routers.yml")

	// Act
	r, ok := cfg.HTTP.Routers["workload-hydra-token"]

	// Assert
	if !ok {
		t.Fatal("router workload-hydra-token not found")
	}
	if want := "Host(`hydra.minerva.example`) && Path(`/oauth2/token`)"; r.Rule != want {
		t.Fatalf("rule = %q, want %q (exact path: introspection, revocation and admin stay unreachable)", r.Rule, want)
	}
	if !slices.Equal(r.EntryPoints, []string{"workload"}) {
		t.Errorf("entryPoints = %v, want [workload]", r.EntryPoints)
	}
	if hasForwardAuth(r.Middlewares) {
		t.Errorf("middlewares = %v, want no ForwardAuth (client credentials authenticate)", r.Middlewares)
	}
	if !slices.Contains(r.Middlewares, "minerva-strip-forwarded-principal-headers") ||
		!slices.Contains(r.Middlewares, "workload-hydra-token-ratelimit") {
		t.Errorf("middlewares = %v, want the principal-header strip and the token rate limit", r.Middlewares)
	}
	if rl := cfg.HTTP.Middlewares["workload-hydra-token-ratelimit"].RateLimit; rl == nil || rl.Average <= 0 {
		t.Error("token rate limit missing or not positive")
	}
	if svc := cfg.HTTP.Services[r.Service]; len(svc.LoadBalancer.Servers) != 1 ||
		svc.LoadBalancer.Servers[0].URL != "http://hydra-public.hydra.svc.cluster.local:4444" {
		t.Errorf("service %q = %+v, want Hydra public listener only", r.Service, svc)
	}
}
