package traefik

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// SecretPlatformService returns secret values (ADR-0156), so its router must
// match only its own paths, on the internal entryPoint, behind ForwardAuth.
func TestSecretPlatformRouters(t *testing.T) {
	for path, backend := range map[string]string{
		"secret-platform-routers.yml":                            "h2c://secret-admin.secret.svc.cluster.local:8131",
		"../../../dev/traefik/local/secret-platform-routers.yml": "h2c://localhost:8131",
	} {
		t.Run(path, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var cfg routersConfig
			if err := yaml.Unmarshal(data, &cfg); err != nil {
				t.Fatal(err)
			}
			r := cfg.HTTP.Routers["secret-platform-api"]
			if r.Rule != "PathPrefix(`/paas.secret.v1.SecretPlatformService/`)" {
				t.Errorf("rule = %q", r.Rule)
			}
			if len(r.EntryPoints) != 1 || r.EntryPoints[0] != "internal" {
				t.Errorf("entryPoints = %v, want only internal", r.EntryPoints)
			}
			if len(r.Middlewares) != 1 || r.Middlewares[0] != "minerva-forwardauth-chain" {
				t.Errorf("middlewares = %v", r.Middlewares)
			}
			servers := cfg.HTTP.Services[r.Service].LoadBalancer.Servers
			if len(servers) != 1 || servers[0].URL != backend {
				t.Errorf("backend = %v, want %s", servers, backend)
			}
		})
	}
}

func TestRouters_PublicFilesNeverReferenceSecretPlatformService(t *testing.T) {
	for _, path := range []string{"routers.yml", "../../../dev/traefik/local/routers.yml"} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "SecretPlatformService") {
			t.Errorf("%s is served on the public entryPoint and references SecretPlatformService", path)
		}
	}
}
