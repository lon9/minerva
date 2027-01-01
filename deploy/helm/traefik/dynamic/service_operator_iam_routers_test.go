package traefik

import "testing"

// iamServiceOperatorRouter is the fourth ServiceOperatorService implementer's
// router (IAM itself, ADR-0075: it declares its lifecycle and answers
// OnProjectDeleted like any other service), mirroring
// notificationServiceOperatorRouter's shape. Its backend is iam-admin's
// internal platform listener, which serves ServiceOperatorService beside
// IamPlatformAdminService.
const iamServiceOperatorRouter = "service-operator-iam-api"

var iamServiceOperatorRoutersFiles = []struct {
	name        string
	path        string
	wantHost    string
	wantBackend string
}{
	{"production", "service-operator-routers.yml", "iam-operator.traefik.svc.cluster.local", "h2c://iam-admin.iam.svc.cluster.local:8083"},
	{"local", "../../../dev/traefik/local/service-operator-routers.yml", "iam-operator.localtest.me", "h2c://localhost:8083"},
}

func TestServiceOperatorRouters_IAMRouterIsScopedByHostAndServiceOperatorPaths(t *testing.T) {
	for _, tc := range iamServiceOperatorRoutersFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[iamServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", iamServiceOperatorRouter, tc.path)
			}
			want := "Host(`" + tc.wantHost + "`) && PathPrefix(`/paas.serviceoperator.v1.ServiceOperatorService/`)"
			if r.Rule != want {
				t.Fatalf("rule = %q, want %q", r.Rule, want)
			}
		})
	}
}

// Only production's project router is a path-only fallback that needs
// out-ranking (see TestServiceOperatorRouters_NotificationRouterOutranksTheProjectRouter).
func TestServiceOperatorRouters_IAMRouterOutranksTheProjectRouter(t *testing.T) {
	cfg := loadRoutersConfigFile(t, "service-operator-routers.yml")
	iam, ok := cfg.HTTP.Routers[iamServiceOperatorRouter]
	if !ok {
		t.Fatalf("router %q not found", iamServiceOperatorRouter)
	}
	project, ok := cfg.HTTP.Routers["service-operator-project-api"]
	if !ok {
		t.Fatal("router \"service-operator-project-api\" not found")
	}
	if iam.Priority == nil {
		t.Fatal("iam router has no explicit priority")
	}
	projectPriority := len(project.Rule)
	if project.Priority != nil {
		projectPriority = *project.Priority
	}
	if *iam.Priority <= projectPriority {
		t.Fatalf("iam priority = %d, want > project's effective priority %d", *iam.Priority, projectPriority)
	}
}

func TestServiceOperatorRouters_IAMRouterIsInternalOnlyBehindForwardAuth(t *testing.T) {
	for _, tc := range iamServiceOperatorRoutersFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[iamServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", iamServiceOperatorRouter, tc.path)
			}
			if len(r.EntryPoints) == 0 {
				t.Fatal("no entryPoints set (Traefik would default to every entryPoint, including the public one)")
			}
			for _, ep := range r.EntryPoints {
				if ep == "web" {
					t.Fatalf("entryPoints = %v, must not include the public \"web\" entryPoint", r.EntryPoints)
				}
			}
			hasForwardAuth := false
			for _, mw := range r.Middlewares {
				if mw == "minerva-forwardauth-chain" {
					hasForwardAuth = true
				}
			}
			if !hasForwardAuth {
				t.Fatalf("middlewares = %v, want it to include \"minerva-forwardauth-chain\"", r.Middlewares)
			}
		})
	}
}

func TestServiceOperatorRouters_IAMRouterTargetsIAMAdminsInternalListener(t *testing.T) {
	for _, tc := range iamServiceOperatorRoutersFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[iamServiceOperatorRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", iamServiceOperatorRouter, tc.path)
			}
			svc, ok := cfg.HTTP.Services[r.Service]
			if !ok || len(svc.LoadBalancer.Servers) == 0 {
				t.Fatalf("router references service %q, which has no loadBalancer.servers", r.Service)
			}
			if got := svc.LoadBalancer.Servers[0].URL; got != tc.wantBackend {
				t.Fatalf("backend url = %q, want %q", got, tc.wantBackend)
			}
		})
	}
}
