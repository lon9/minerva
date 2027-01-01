package traefik

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// notificationPlatformRoutersFiles are the production file and its
// local-dev copy (backend rewritten to localhost). Every invariant below
// holds for both, so the local copy cannot drift into a weaker setup than
// production.
var notificationPlatformRoutersFiles = []string{
	"notification-platform-routers.yml",
	"../../../dev/traefik/local/notification-platform-routers.yml",
}

const notificationPlatformRouterName = "notification-platform-api"

// loadNotificationPlatformConfig loads path and fails the test unless it
// defines the NotificationPlatformAdminService router.
func loadNotificationPlatformConfig(t *testing.T, path string) routersConfig {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var cfg routersConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	if _, ok := cfg.HTTP.Routers[notificationPlatformRouterName]; !ok {
		t.Fatalf("%s: router %q not found", path, notificationPlatformRouterName)
	}
	return cfg
}

// NotificationPlatformAdminService is Operator-only and lives behind the
// internal entryPoint's ForwardAuth (notification-service-design.md 7章):
// the router must match only its own procedure paths.
func TestNotificationPlatformRouters_RouterMatchesOnlyNotificationPlatformAdminServiceProcedurePaths(t *testing.T) {
	for _, path := range notificationPlatformRoutersFiles {
		t.Run(path, func(t *testing.T) {
			r := loadNotificationPlatformConfig(t, path).HTTP.Routers[notificationPlatformRouterName]

			const want = "PathPrefix(`/paas.notification.v1.NotificationPlatformAdminService/`)"
			if r.Rule != want {
				t.Fatalf("rule = %q, want %q (NotificationPlatformAdminService only, never the tenant NotificationService or ingest)", r.Rule, want)
			}
		})
	}
}

// The service has no CheckPermission guard; the internal-only entryPoint
// plus the is_operator claim are its whole protection, so a router on "web"
// would expose an Operator API to the internet.
func TestNotificationPlatformRouters_RouterIsNotOnThePublicWebEntryPoint(t *testing.T) {
	for _, path := range notificationPlatformRoutersFiles {
		t.Run(path, func(t *testing.T) {
			r := loadNotificationPlatformConfig(t, path).HTTP.Routers[notificationPlatformRouterName]

			if len(r.EntryPoints) == 0 {
				t.Fatal("no entryPoints set (Traefik would default to every configured entryPoint, the public one included)")
			}
			for _, ep := range r.EntryPoints {
				if ep != "internal" {
					t.Fatalf("entryPoints = %v, want only the internal-only entryPoint", r.EntryPoints)
				}
			}
		})
	}
}

// Only ForwardAuth sets the X-Minerva-Principal-* headers the handler's
// is_operator guard reads: without it every call fails closed with
// Unauthenticated, whoever is calling.
func TestNotificationPlatformRouters_RouterHasForwardAuthMiddleware(t *testing.T) {
	for _, path := range notificationPlatformRoutersFiles {
		t.Run(path, func(t *testing.T) {
			r := loadNotificationPlatformConfig(t, path).HTTP.Routers[notificationPlatformRouterName]

			found := false
			for _, mw := range r.Middlewares {
				if mw == "minerva-forwardauth-chain" {
					found = true
				}
			}
			if !found {
				t.Fatalf("middlewares = %v, want it to include %q", r.Middlewares, "minerva-forwardauth-chain")
			}
		})
	}
}

// The backend is notification-admin's listener dedicated to
// NotificationPlatformAdminService (NOTIFICATION_ADMIN_PLATFORM_HTTP_ADDR,
// :8091), not its main listener (:8089): the main one does not serve this
// service at all.
func TestNotificationPlatformRouters_BackendIsTheDedicatedPlatformListener(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{"notification-platform-routers.yml", "h2c://notification-admin.notification.svc.cluster.local:8091"},
		{"../../../dev/traefik/local/notification-platform-routers.yml", "h2c://localhost:8091"},
	}
	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			cfg := loadNotificationPlatformConfig(t, tc.path)
			serviceName := cfg.HTTP.Routers[notificationPlatformRouterName].Service

			svc, ok := cfg.HTTP.Services[serviceName]
			if !ok {
				t.Fatalf("router references service %q, which has no http.services entry", serviceName)
			}
			if len(svc.LoadBalancer.Servers) != 1 {
				t.Fatalf("service %q has %d servers, want exactly 1", serviceName, len(svc.LoadBalancer.Servers))
			}
			if got := svc.LoadBalancer.Servers[0].URL; got != tc.want {
				t.Fatalf("backend url = %q, want %q", got, tc.want)
			}
		})
	}
}

// Guards against NotificationPlatformAdminService being added as "just
// another router" to a file served on the public "web" entryPoint.
func TestRouters_PublicFilesNeverReferenceNotificationPlatformAdminService(t *testing.T) {
	for _, path := range []string{"routers.yml", "../../../dev/traefik/local/routers.yml"} {
		t.Run(path, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			if strings.Contains(string(data), "NotificationPlatformAdminService") {
				t.Fatalf("%s (served on the public \"web\" entryPoint) references NotificationPlatformAdminService - it must stay only in notification-platform-routers.yml's internal-only entryPoint", path)
			}
		})
	}
}
