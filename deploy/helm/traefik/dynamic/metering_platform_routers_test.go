package traefik

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// MeteringPlatformAdminService (docs/design/metering-service-design.md 6.2) is the Operator-only
// surface of metering-admin. It has no CheckPermission guard: the handler admits an Operator
// only, read from the headers ForwardAuth sets, so its router lives on the internal entryPoint
// behind ForwardAuth and never in the public routers files (ADR-0022 shape).

const meteringPlatformRouter = "metering-platform-api"

var meteringPlatformFiles = []struct {
	name, path, wantURL string
}{
	{"production", "metering-platform-routers.yml", "h2c://metering-admin.metering.svc.cluster.local:8124"},
	{"local", "../../../dev/traefik/local/metering-platform-routers.yml", "h2c://localhost:8124"},
}

func TestMeteringPlatformRouter_IsInternalOnlyForwardAuthedAndScopedToItsOwnService(t *testing.T) {
	for _, tc := range meteringPlatformFiles {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			cfg := loadRoutersConfigFile(t, tc.path)

			// Act
			r, ok := cfg.HTTP.Routers[meteringPlatformRouter]

			// Assert
			if !ok {
				t.Fatalf("router %q not found in %s", meteringPlatformRouter, tc.path)
			}
			if want := "PathPrefix(`/paas.metering.v1.MeteringPlatformAdminService/`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q (never MeteringService or UsageSourceService)", r.Rule, want)
			}
			if !slices.Equal(r.EntryPoints, []string{"internal"}) {
				t.Fatalf("entryPoints = %v, want only [internal]", r.EntryPoints)
			}
			if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
				t.Fatalf("middlewares = %v, want it to include minerva-forwardauth-chain", r.Middlewares)
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantURL {
				t.Fatalf("service %q servers = %v, want [%s] (metering-admin's internal listener)", r.Service, svc.LoadBalancer.Servers, tc.wantURL)
			}
		})
	}
}

func TestRouters_PublicFilesNeverReferenceMeteringPlatformAdminService(t *testing.T) {
	for _, path := range []string{"routers.yml", "../../../dev/traefik/local/routers.yml"} {
		t.Run(path, func(t *testing.T) {
			// Arrange
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}

			// Act / Assert
			if strings.Contains(string(data), "MeteringPlatformAdminService") {
				t.Fatalf("%s (served on the public \"web\" entryPoint) references MeteringPlatformAdminService - it must stay only in metering-platform-routers.yml's internal-only entryPoint", path)
			}
		})
	}
}
