package traefik

import (
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Function Service (docs/design/function-design.md) routes: the tenant-facing FunctionService on
// the public "web" entryPoint, its ServiceOperatorService on the internal entryPoint (told
// apart by Host), and FunctionPlatformService / FunctionPlatformAdminService on the internal
// entryPoint in their own file. The local dev config had all of them; the chart did not, so
// the Web Console, the CLI and iam-admin's VerifyFunctionOwnership could not reach function-admin
// on the Kind stack.

const (
	functionTenantRouter          = "web-console-function-admin-api"
	functionServiceOperatorRouter = "service-operator-function-api"
	functionTenantURL             = "h2c://function-admin.function.svc.cluster.local:8115"
	functionOperatorURL           = "h2c://function-admin.function.svc.cluster.local:8116"
)

func TestFunctionTenantRouter_IsPublicBehindForwardAuthAndScopedToFunctionService(t *testing.T) {
	cfg := loadRoutersConfigFile(t, "routers.yml")
	r, ok := cfg.HTTP.Routers[functionTenantRouter]
	if !ok {
		t.Fatalf("router %q not found in routers.yml", functionTenantRouter)
	}
	if want := "PathPrefix(`/paas.function.v1.FunctionService/`)"; r.Rule != want {
		t.Fatalf("rule = %q, want %q", r.Rule, want)
	}
	if !slices.Equal(r.EntryPoints, []string{"web"}) {
		t.Fatalf("entryPoints = %v, want [web]", r.EntryPoints)
	}
	if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
		t.Fatalf("middlewares = %v, want it to include minerva-forwardauth-chain", r.Middlewares)
	}
	if r.Priority == nil || *r.Priority < 100 {
		t.Fatalf("priority = %v, want an explicit priority >= 100", r.Priority)
	}
	svc := cfg.HTTP.Services[r.Service]
	if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != functionTenantURL {
		t.Fatalf("service %q servers = %v, want [%s]", r.Service, svc.LoadBalancer.Servers, functionTenantURL)
	}
}

func TestFunctionServiceOperatorRouter_IsHostScopedInternalOnly(t *testing.T) {
	cfg := loadRoutersConfigFile(t, "service-operator-routers.yml")
	r, ok := cfg.HTTP.Routers[functionServiceOperatorRouter]
	if !ok {
		t.Fatalf("router %q not found in service-operator-routers.yml", functionServiceOperatorRouter)
	}
	if want := "Host(`function-operator.traefik.svc.cluster.local`) && PathPrefix(`" + serviceOperatorPathPrefix + "`)"; r.Rule != want {
		t.Fatalf("rule = %q, want %q", r.Rule, want)
	}
	if len(r.EntryPoints) == 0 || slices.Contains(r.EntryPoints, "web") {
		t.Fatalf("entryPoints = %v, must be set and must not include the public web entryPoint", r.EntryPoints)
	}
	if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
		t.Fatalf("middlewares = %v, want it to include minerva-forwardauth-chain", r.Middlewares)
	}
	if r.Priority == nil || *r.Priority < 100 {
		t.Fatalf("priority = %v, want an explicit priority >= 100", r.Priority)
	}
	svc := cfg.HTTP.Services[r.Service]
	if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != functionOperatorURL {
		t.Fatalf("service %q servers = %v, want [%s]", r.Service, svc.LoadBalancer.Servers, functionOperatorURL)
	}
}

// Neither platform service has a CheckPermission guard (the handlers admit trusted system
// services, and for the admin service the Operator), so the whole protection is the
// internal-only entryPoint plus ForwardAuth.
func TestFunctionPlatformRouters_AreInternalOnlyForwardAuthedAndScopedToTheirOwnService(t *testing.T) {
	data, err := os.ReadFile("function-platform-routers.yml")
	if err != nil {
		t.Fatal(err)
	}
	var cfg routersConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	for router, rule := range map[string]string{
		"function-platform-trusted-api": "PathPrefix(`/paas.function.v1.FunctionPlatformService/`)",
		"function-platform-admin-api":   "PathPrefix(`/paas.function.v1.FunctionPlatformAdminService/`)",
	} {
		r, ok := cfg.HTTP.Routers[router]
		if !ok {
			t.Errorf("router %q not found", router)
			continue
		}
		if r.Rule != rule {
			t.Errorf("%s rule = %q, want %q", router, r.Rule, rule)
		}
		if !slices.Equal(r.EntryPoints, []string{"internal"}) {
			t.Errorf("%s entryPoints = %v, want only [internal]", router, r.EntryPoints)
		}
		if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
			t.Errorf("%s middlewares = %v, want it to include minerva-forwardauth-chain", router, r.Middlewares)
		}
		svc := cfg.HTTP.Services[r.Service]
		if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != functionOperatorURL {
			t.Errorf("%s service %q servers = %v, want [%s]", router, r.Service, svc.LoadBalancer.Servers, functionOperatorURL)
		}
	}
}

func TestRouters_PublicFileNeverReferencesFunctionPlatformServices(t *testing.T) {
	data, err := os.ReadFile("routers.yml")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "FunctionPlatform") {
		t.Fatal("routers.yml (served on the public \"web\" entryPoint) references a Function platform service; it must stay in function-platform-routers.yml")
	}
}
