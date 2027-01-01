package traefik

import (
	"slices"
	"testing"
)

// The production counterpart of local/usage-source-routers.yml: metering-admin
// reads each source's UsageSourceService (ADR-0123) through Traefik's internal
// entryPoint with the source's Host, so that Host must route to the source's
// own listener and nothing else. storage-controller has a listener of its own
// (:8122); the others share their ServiceOperatorService listener.
func TestUsageSourceRouters_RouteEachSourceHostToItsListener(t *testing.T) {
	const usageProcedures = "PathPrefix(`/paas.metering.v1.UsageSourceService/`)"
	tests := []struct {
		name    string
		host    string
		backend string
	}{
		{"workloadobs", "workloadobs-usage", "h2c://workloadobs-admin.workloadobs.svc.cluster.local:8110"},
		{"build", "build-usage", "h2c://build-admin.build.svc.cluster.local:8098"},
		{"registry", "registry-usage", "h2c://registry-admin.registry.svc.cluster.local:8104"},
		{"storage", "storage-usage", "h2c://storage-controller.storage.svc.cluster.local:8122"},
		{"database", "database-usage", "h2c://database-admin.database.svc.cluster.local:8120"},
		{"application", "application-usage", "h2c://application-admin.application.svc.cluster.local:8096"},
	}
	cfg := loadRoutersConfigFile(t, "usage-source-routers.yml")
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, ok := cfg.HTTP.Routers["usage-source-"+tc.name]
			if !ok {
				t.Fatalf("router usage-source-%s not found", tc.name)
			}
			want := "Host(`" + tc.host + ".traefik.svc.cluster.local`) && " + usageProcedures
			if r.Rule != want {
				t.Errorf("rule = %q, want %q", r.Rule, want)
			}
			if !slices.Equal(r.EntryPoints, []string{"internal"}) {
				t.Errorf("entryPoints = %v, want [internal] only", r.EntryPoints)
			}
			if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
				t.Errorf("middlewares = %v, want minerva-forwardauth-chain (the sources decide from the stamped principal headers)", r.Middlewares)
			}
			svc, ok := cfg.HTTP.Services[r.Service]
			if !ok || len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.backend {
				t.Errorf("service %q = %+v, want single server %s", r.Service, svc, tc.backend)
			}
		})
	}
}
