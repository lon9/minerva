package traefik

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// ManifestPlatformAdminService (ADR-0179 decision 5) is the Operator-only surface of
// manifest-admin. It has no CheckPermission guard: the handler admits an Operator
// only, read from the headers ForwardAuth sets, so its router lives on the internal entryPoint
// behind ForwardAuth and never in the public routers files (ADR-0022 shape).

const manifestPlatformRouter = "manifest-platform-api"

var manifestPlatformFiles = []struct {
	name, path, wantURL string
}{
	{"production", "manifest-platform-routers.yml", "h2c://manifest-admin.manifest.svc.cluster.local:8135"},
	{"local", "../../../dev/traefik/local/manifest-platform-routers.yml", "h2c://localhost:8135"},
}

func TestManifestPlatformRouter_IsInternalOnlyForwardAuthedAndScopedToItsOwnService(t *testing.T) {
	for _, tc := range manifestPlatformFiles {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			cfg := loadRoutersConfigFile(t, tc.path)

			// Act
			r, ok := cfg.HTTP.Routers[manifestPlatformRouter]

			// Assert
			if !ok {
				t.Fatalf("router %q not found in %s", manifestPlatformRouter, tc.path)
			}
			if want := "PathPrefix(`/paas.manifest.v1.ManifestPlatformAdminService/`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q (never ManifestService)", r.Rule, want)
			}
			if !slices.Equal(r.EntryPoints, []string{"internal"}) {
				t.Fatalf("entryPoints = %v, want only [internal]", r.EntryPoints)
			}
			if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
				t.Fatalf("middlewares = %v, want it to include minerva-forwardauth-chain", r.Middlewares)
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantURL {
				t.Fatalf("service %q servers = %v, want [%s] (manifest-admin's internal listener)", r.Service, svc.LoadBalancer.Servers, tc.wantURL)
			}
		})
	}
}

func TestRouters_PublicFilesNeverReferenceManifestPlatformAdminService(t *testing.T) {
	for _, path := range []string{"routers.yml", "../../../dev/traefik/local/routers.yml"} {
		t.Run(path, func(t *testing.T) {
			// Arrange
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}

			// Act / Assert
			if strings.Contains(string(data), "ManifestPlatformAdminService") {
				t.Fatalf("%s (served on the public \"web\" entryPoint) references ManifestPlatformAdminService - it must stay only in manifest-platform-routers.yml's internal-only entryPoint", path)
			}
		})
	}
}
