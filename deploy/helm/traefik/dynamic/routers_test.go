// Package traefik holds Traefik's dynamic configuration for Web Console's
// same-origin routing decision (docs/design/web-console-design.md, 4.1章) and a
// test that guards its routing-precedence and security-relevant scoping
// decisions.
package traefik

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"
)

// Only the fields these tests assert on; routers.yml may carry more.
type routersConfig struct {
	HTTP struct {
		Routers map[string]struct {
			Rule        string   `yaml:"rule"`
			Service     string   `yaml:"service"`
			Middlewares []string `yaml:"middlewares"`
			Priority    *int     `yaml:"priority"`
			EntryPoints []string `yaml:"entryPoints"`
		} `yaml:"routers"`
		Services map[string]struct {
			LoadBalancer struct {
				Servers []struct {
					URL string `yaml:"url"`
				} `yaml:"servers"`
				PassHostHeader *bool `yaml:"passHostHeader"`
			} `yaml:"loadBalancer"`
		} `yaml:"services"`
		Middlewares map[string]struct {
			RateLimit *struct {
				Average         int `yaml:"average"`
				SourceCriterion struct {
					RequestHeaderName string `yaml:"requestHeaderName"`
				} `yaml:"sourceCriterion"`
			} `yaml:"rateLimit"`
		} `yaml:"middlewares"`
	} `yaml:"http"`
}

func loadRoutersConfig(t *testing.T) routersConfig {
	t.Helper()
	data, err := os.ReadFile("routers.yml")
	if err != nil {
		t.Fatalf("read routers.yml: %v", err)
	}
	var cfg routersConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal routers.yml: %v", err)
	}
	return cfg
}

// TestRouters_IamAdminAPIRouterMatchesOnlyIamAdminServiceProcedurePaths
// guards design doc 9章's requirement that browsers must never be able to
// reach IamAuthzService directly (it would let any authenticated user query
// any other principal's permissions): the router's rule must scope to
// IamAdminService's own procedure-path prefix
// ("paas.iam.v1.IamAdminService", proto/paas/iam/v1/iamv1connect's
// IamAdminServiceName), not the broader "paas.iam.v1." package prefix that
// would also match IamAuthzService if it were ever mounted on this origin.
func TestRouters_IamAdminAPIRouterMatchesOnlyIamAdminServiceProcedurePaths(t *testing.T) {
	cfg := loadRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["web-console-iam-admin-api"]
	if !ok {
		t.Fatal(`router "web-console-iam-admin-api" not found`)
	}
	const want = "PathPrefix(`/paas.iam.v1.IamAdminService/`)"
	if r.Rule != want {
		t.Fatalf("rule = %q, want %q (IamAdminService only, not the whole paas.iam.v1 package)", r.Rule, want)
	}
}

// TestRouters_IamAdminAPIRouterAppliesForwardAuthChain guards design doc
// 3's requirement that Control Plane API traffic never bypasses ForwardAuth
// even when served from Web Console's own origin.
func TestRouters_IamAdminAPIRouterAppliesForwardAuthChain(t *testing.T) {
	cfg := loadRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["web-console-iam-admin-api"]
	if !ok {
		t.Fatal(`router "web-console-iam-admin-api" not found`)
	}
	found := false
	for _, m := range r.Middlewares {
		if m == "minerva-forwardauth-chain" {
			found = true
		}
	}
	if !found {
		t.Fatalf("middlewares = %v, want it to include \"minerva-forwardauth-chain\"", r.Middlewares)
	}
}

// TestRouters_ProjectAdminAPIRouterMatchesOnlyProjectServiceProcedurePaths
// mirrors TestRouters_IamAdminAPIRouterMatchesOnlyIamAdminServiceProcedurePaths
// for Project Service (project-service-implementation-todo.md Phase 5): the
// router's rule must scope to ProjectService's own procedure-path prefix
// (proto/paas/project/v1/projectv1connect's ProjectServiceName), the same
// per-service scoping discipline used for IAM Admin.
func TestRouters_ProjectAdminAPIRouterMatchesOnlyProjectServiceProcedurePaths(t *testing.T) {
	cfg := loadRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["web-console-project-admin-api"]
	if !ok {
		t.Fatal(`router "web-console-project-admin-api" not found`)
	}
	const want = "PathPrefix(`/paas.project.v1.ProjectService/`)"
	if r.Rule != want {
		t.Fatalf("rule = %q, want %q", r.Rule, want)
	}
}

// TestRouters_ProjectAdminAPIRouterAppliesForwardAuthChain mirrors
// TestRouters_IamAdminAPIRouterAppliesForwardAuthChain: Project Service's
// Control Plane API traffic must never bypass ForwardAuth either, even
// though it is served from Web Console's own origin.
func TestRouters_ProjectAdminAPIRouterAppliesForwardAuthChain(t *testing.T) {
	cfg := loadRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["web-console-project-admin-api"]
	if !ok {
		t.Fatal(`router "web-console-project-admin-api" not found`)
	}
	found := false
	for _, m := range r.Middlewares {
		if m == "minerva-forwardauth-chain" {
			found = true
		}
	}
	if !found {
		t.Fatalf("middlewares = %v, want it to include \"minerva-forwardauth-chain\"", r.Middlewares)
	}
}

// TestRouters_NotificationAdminAPIRouterMatchesOnlyNotificationServiceProcedurePaths
// mirrors TestRouters_IamAdminAPIRouterMatchesOnlyIamAdminServiceProcedurePaths
// for Notification Service's tenant-facing NotificationService
// (notification-service-design.md 7章): the router's rule must scope to
// NotificationService's own procedure-path prefix
// (notificationv1connect.NotificationServiceName), never the broader
// "paas.notification.v1." package prefix that would also match the
// Operator-only NotificationPlatformAdminService if it were ever mounted on
// this same public origin (that service belongs only on the internal
// entryPoint - notification-platform-routers.yml,
// TestRouters_PublicFilesNeverReferenceNotificationPlatformAdminService).
func TestRouters_NotificationAdminAPIRouterMatchesOnlyNotificationServiceProcedurePaths(t *testing.T) {
	cfg := loadRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["web-console-notification-admin-api"]
	if !ok {
		t.Fatal(`router "web-console-notification-admin-api" not found`)
	}
	const want = "PathPrefix(`/paas.notification.v1.NotificationService/`)"
	if r.Rule != want {
		t.Fatalf("rule = %q, want %q (NotificationService only, not the whole paas.notification.v1 package)", r.Rule, want)
	}
}

// TestRouters_NotificationAdminAPIRouterAppliesForwardAuthChain mirrors
// TestRouters_IamAdminAPIRouterAppliesForwardAuthChain: Notification
// Service's tenant Control Plane API traffic must never bypass ForwardAuth
// either, even though it is served from Web Console's own origin.
func TestRouters_NotificationAdminAPIRouterAppliesForwardAuthChain(t *testing.T) {
	cfg := loadRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["web-console-notification-admin-api"]
	if !ok {
		t.Fatal(`router "web-console-notification-admin-api" not found`)
	}
	found := false
	for _, m := range r.Middlewares {
		if m == "minerva-forwardauth-chain" {
			found = true
		}
	}
	if !found {
		t.Fatalf("middlewares = %v, want it to include \"minerva-forwardauth-chain\"", r.Middlewares)
	}
}

// TestRouters_StaticRouterIsACatchAll guards design doc 4.1章's decision
// that everything not matching a Connect procedure path (including SPA
// deep links) is a static asset request.
func TestRouters_StaticRouterIsACatchAll(t *testing.T) {
	cfg := loadRoutersConfig(t)
	r, ok := cfg.HTTP.Routers["web-console-static"]
	if !ok {
		t.Fatal(`router "web-console-static" not found`)
	}
	const want = "PathPrefix(`/`)"
	if r.Rule != want {
		t.Fatalf("rule = %q, want %q (a catch-all for everything not routed to a Control Plane Service)", r.Rule, want)
	}
}

// TestRouters_APIRouterOutranksStaticCatchAll guards the property that
// makes the same-origin split actually work: the API router's priority
// must exceed the static catch-all's, so it wins regardless of Traefik's
// default rule-length priority heuristic (which this repo does not want to
// depend on implicitly for a security-relevant routing decision).
func TestRouters_APIRouterOutranksStaticCatchAll(t *testing.T) {
	cfg := loadRoutersConfig(t)
	static, ok := cfg.HTTP.Routers["web-console-static"]
	if !ok {
		t.Fatal(`router "web-console-static" not found`)
	}
	if static.Priority == nil {
		t.Fatal("web-console-static has no explicit priority set")
	}
	for _, routerName := range []string{"web-console-iam-admin-api", "web-console-project-admin-api", "web-console-notification-admin-api"} {
		api, ok := cfg.HTTP.Routers[routerName]
		if !ok {
			t.Fatalf("router %q not found", routerName)
		}
		if api.Priority == nil {
			t.Fatalf("%s has no explicit priority set", routerName)
		}
		if *api.Priority <= *static.Priority {
			t.Fatalf("%s priority = %d, static priority = %d; want api > static", routerName, *api.Priority, *static.Priority)
		}
	}
}

// TestRouters_BothRoutersHaveNonEmptyServiceBackends guards that neither
// router references a service without a load-balancer target configured.
func TestRouters_BothRoutersHaveNonEmptyServiceBackends(t *testing.T) {
	cfg := loadRoutersConfig(t)
	for _, routerName := range []string{"web-console-iam-admin-api", "web-console-project-admin-api", "web-console-notification-admin-api", "web-console-static"} {
		r, ok := cfg.HTTP.Routers[routerName]
		if !ok {
			t.Fatalf("router %q not found", routerName)
		}
		svc, ok := cfg.HTTP.Services[r.Service]
		if !ok {
			t.Fatalf("router %q references service %q, which has no http.services entry", routerName, r.Service)
		}
		if len(svc.LoadBalancer.Servers) == 0 || svc.LoadBalancer.Servers[0].URL == "" {
			t.Fatalf("service %q has no loadBalancer.servers[].url configured", r.Service)
		}
	}
}
