package traefik

import (
	"slices"
	"strings"
	"testing"
)

const hydraPublicFile = "hydra-public-routers.yml"

// SEC-016: the device grant's endpoints are reachable without any token, so
// they carry the login flow's per-client-IP limit.
func TestHydraPublicRouters_TheDeviceEndpointsAreRateLimited(t *testing.T) {
	cfg := loadRoutersConfigFile(t, hydraPublicFile)
	device, ok := cfg.HTTP.Routers["hydra-device"]
	if !ok {
		t.Fatal("router hydra-device not found")
	}
	if !slices.Contains(device.Middlewares, loginRateLimitMiddleware) {
		t.Fatalf("middlewares = %v, want %s", device.Middlewares, loginRateLimitMiddleware)
	}
	rest := cfg.HTTP.Routers["hydra-public"]
	if device.Priority == nil || rest.Priority == nil || *device.Priority <= *rest.Priority {
		t.Fatalf("priority = %v, want above hydra-public's %v, or the unlimited router answers", device.Priority, rest.Priority)
	}
}

func TestHydraPublicRouters_OnlyThePublicListenerOnItsOwnHost(t *testing.T) {
	cfg := loadRoutersConfigFile(t, hydraPublicFile)
	for name, r := range cfg.HTTP.Routers {
		if !strings.HasPrefix(r.Rule, "Host(`hydra.minerva.example`) && ") {
			t.Errorf("%s: rule %q must be bound to the hydra host", name, r.Rule)
		}
		if !slices.Equal(r.EntryPoints, []string{"web"}) {
			t.Errorf("%s: entryPoints = %v, want [web]", name, r.EntryPoints)
		}
		if strings.Contains(r.Rule, "/admin") {
			t.Errorf("%s: rule %q must not route the admin API", name, r.Rule)
		}
		if !slices.Contains(r.Middlewares, "minerva-strip-forwarded-principal-headers") {
			t.Errorf("%s: middlewares = %v, want the principal headers stripped", name, r.Middlewares)
		}
	}
	for name, svc := range cfg.HTTP.Services {
		for _, s := range svc.LoadBalancer.Servers {
			if s.URL != "http://hydra-public.hydra.svc.cluster.local:4444" {
				t.Errorf("%s: backend = %q, want Hydra's public listener", name, s.URL)
			}
		}
	}
}
