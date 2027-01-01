package traefik

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// ADR-0097: controllers running in a workload cluster reach the Platform over
// a dedicated, externally reachable "workload" entryPoint. The internal
// entryPoint (loopback/VPN) and *.svc.cluster.local names are unreachable from
// another cluster. Only the RPCs those controllers actually call are exposed;
// the file must stay separate from routers.yml and the other platform files.

const (
	workloadEntryPoint            = "workload"
	workloadStoragePlatformRouter = "workload-storage-platform-api"
	workloadNotificationIngest    = "workload-notification-ingest-api"
	workloadApplicationPlatform   = "workload-application-platform-api"
	workloadStorageS3Router       = "workload-storage-s3"
	workloadStorageS3RateLimit    = "workload-storage-s3-ratelimit"
	workloadHydraJWKSRouter       = "workload-hydra-jwks"
	workloadHydraJWKSRateLimit    = "workload-hydra-jwks-ratelimit"
	workloadRegistryDeleteTag     = "workload-registry-delete-tag-api"
	workloadPubSubDispatcher      = "workload-pubsub-api"
)

var workloadRouteFiles = []struct {
	name           string
	path           string
	wantStorageURL string
	wantIngestURL  string
	wantAppURL     string
	wantJWKSURL    string
	publicRouters  string
}{
	{"production", "workload-platform-routers.yml",
		"h2c://storage-admin.storage.svc.cluster.local:8102",
		"h2c://notification-worker.notification.svc.cluster.local:9097",
		"h2c://application-admin.application.svc.cluster.local:8096",
		"http://hydra-public.hydra.svc.cluster.local:4444",
		"routers.yml"},
	{"local", "../../../dev/traefik/local/workload-platform-routers.yml",
		"h2c://localhost:8102",
		"h2c://localhost:9097",
		"h2c://localhost:8096",
		"http://localhost:4444",
		"../../../dev/traefik/local/routers.yml"},
}

func TestWorkloadPlatformRouters_AreOnlyOnTheWorkloadEntryPoint(t *testing.T) {
	for _, tc := range workloadRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			// Production adds the mTLS IamAuthzService route for the node agents
			// (workload_iam_authz_mtls_test.go) and the Hydra token endpoint
			// (workload_hydra_token_test.go) and the mTLS trace export (workload_otlp_mtls_test.go); the host-run dev stack does not.
			want := 5
			if tc.name == "production" {
				want = 11
			}
			if len(cfg.HTTP.Routers) != want {
				t.Fatalf("routers = %d, want exactly the %d surfaces workload clusters call (storage RPC, notification ingest, application platform, S3, Hydra JWKS, and in production the audit ingest, the registry tag deletion, the mTLS IAM Authz, the Hydra token endpoint, the mTLS OTLP trace export and the three PubSub methods of the trigger dispatcher)", len(cfg.HTTP.Routers), want)
			}
			for name, r := range cfg.HTTP.Routers {
				if !slices.Equal(r.EntryPoints, []string{workloadEntryPoint}) {
					t.Fatalf("router %q entryPoints = %v, want only [%s]", name, r.EntryPoints, workloadEntryPoint)
				}
				if strings.Contains(r.Rule, "ServiceOperatorService") {
					t.Fatalf("router %q rule = %q, must not expose ServiceOperator RPCs", name, r.Rule)
				}
				// The only IAM RPC allowed is the authorization check, and only
				// behind the mTLS router (a different test pins its TLS option).
				if strings.Contains(r.Rule, "paas.iam.v1") && (name != workloadIAMAuthzRouter || !strings.Contains(r.Rule, "IamAuthzService")) {
					t.Fatalf("router %q rule = %q, must not expose IAM RPCs other than the mTLS IamAuthzService route", name, r.Rule)
				}
				// Methods that answer for an arbitrary principal are not for
				// workload clusters; the route lists exact method paths only.
				for _, method := range []string{"ListEffectivePermissions", "CheckPermissionForPrincipals"} {
					if strings.Contains(r.Rule, method) {
						t.Fatalf("router %q rule = %q, must not expose IamAuthzService/%s", name, r.Rule, method)
					}
				}
				if strings.Contains(r.Rule, "PathPrefix(`/paas.iam.v1.IamAuthzService/`)") {
					t.Fatalf("router %q rule = %q, IamAuthzService must be routed by exact method path, not a service-wide prefix", name, r.Rule)
				}
			}
		})
	}
}

func TestWorkloadStoragePlatformRouter_IsBehindForwardAuth(t *testing.T) {
	for _, tc := range workloadRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[workloadStoragePlatformRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", workloadStoragePlatformRouter, tc.path)
			}
			if want := "PathPrefix(`/paas.storage.v1.StoragePlatformAdminService/`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q", r.Rule, want)
			}
			if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
				t.Fatalf("middlewares = %v, want it to include minerva-forwardauth-chain (it sets the principal headers the handler reads)", r.Middlewares)
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantStorageURL {
				t.Fatalf("service %q servers = %v, want [%s]", r.Service, svc.LoadBalancer.Servers, tc.wantStorageURL)
			}
		})
	}
}

// NotificationIngestService verifies the bearer token itself (ADR-0050:
// ingest-only audience, trusted_system_service claim), so it must not sit
// behind ForwardAuth, which would verify against the gateway audience and
// refuse an ingest token.
// build-controller mints one-repository GitHub installation tokens through the
// trusted-only ApplicationPlatformService. The rule must not also match the
// Operator-only ApplicationPlatformAdminService sharing the backend listener.
func TestWorkloadApplicationPlatformRouter_ExposesOnlyTheTrustedServiceBehindForwardAuth(t *testing.T) {
	for _, tc := range workloadRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[workloadApplicationPlatform]
			if !ok {
				t.Fatalf("router %q not found in %s", workloadApplicationPlatform, tc.path)
			}
			if want := "PathPrefix(`/paas.application.v1.ApplicationPlatformService/`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q (never ApplicationPlatformAdminService, which is Operator-only)", r.Rule, want)
			}
			if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
				t.Fatalf("middlewares = %v, want it to include minerva-forwardauth-chain (it sets the principal headers the trusted-service guard reads)", r.Middlewares)
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantAppURL {
				t.Fatalf("service %q servers = %v, want [%s]", r.Service, svc.LoadBalancer.Servers, tc.wantAppURL)
			}
		})
	}
}

func TestWorkloadNotificationIngestRouter_VerifiesTokenItself(t *testing.T) {
	for _, tc := range workloadRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[workloadNotificationIngest]
			if !ok {
				t.Fatalf("router %q not found in %s", workloadNotificationIngest, tc.path)
			}
			if want := "PathPrefix(`/paas.notification.v1.NotificationIngestService/`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q", r.Rule, want)
			}
			if !slices.Contains(r.Middlewares, "minerva-strip-forwarded-principal-headers") {
				t.Fatalf("middlewares = %v, want it to strip client-supplied principal headers", r.Middlewares)
			}
			if slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
				t.Fatalf("middlewares = %v, must not use ForwardAuth: the worker verifies the ingest-audience token itself", r.Middlewares)
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantIngestURL {
				t.Fatalf("service %q servers = %v, want [%s]", r.Service, svc.LoadBalancer.Servers, tc.wantIngestURL)
			}
		})
	}
}

// Each workload cluster has its own Hydra client, so a bearer token identifies
// the cluster. The ingest router has no ForwardAuth (and so no
// minerva-principal-ratelimit), so it carries its own limit keyed on the
// Authorization header; otherwise one cluster's controller could starve the
// others' deploy notifications.
func TestWorkloadNotificationIngestRouter_IsRateLimitedPerCredential(t *testing.T) {
	for _, tc := range workloadRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r := cfg.HTTP.Routers[workloadNotificationIngest]
			const name = "workload-notification-ingest-ratelimit"
			if !slices.Contains(r.Middlewares, name) {
				t.Fatalf("middlewares = %v, want %s", r.Middlewares, name)
			}
			rl := cfg.HTTP.Middlewares[name].RateLimit
			if rl == nil || rl.Average <= 0 {
				t.Fatalf("middleware %s has no rateLimit with a positive average", name)
			}
			if got := rl.SourceCriterion.RequestHeaderName; got != "Authorization" {
				t.Fatalf("sourceCriterion.requestHeaderName = %q, want Authorization (per cluster credential)", got)
			}
			if slices.Index(r.Middlewares, "minerva-strip-forwarded-principal-headers") > slices.Index(r.Middlewares, name) {
				t.Fatalf("middlewares = %v, want the principal-header strip first", r.Middlewares)
			}
		})
	}
}

// Database WAL archives, log archives and image-build artifacts reach
// SeaweedFS from the workload clusters. S3 requests are SigV4-signed (no
// ForwardAuth, no buffering), and a cluster egresses from few NAT addresses, so
// the public route's 100 req/s per-IP limit (measured: caps at ~110 req/s) must
// not apply here. The limit is higher but still bounded, per source IP.
func TestWorkloadStorageS3Router_IsSigV4PassthroughWithItsOwnLimit(t *testing.T) {
	for _, tc := range workloadRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[workloadStorageS3Router]
			if !ok {
				t.Fatalf("router %q not found in %s", workloadStorageS3Router, tc.path)
			}
			if hasForwardAuth(r.Middlewares) {
				t.Fatalf("middlewares = %v, want no ForwardAuth (S3 requests are SigV4-signed)", r.Middlewares)
			}
			for _, m := range r.Middlewares {
				if strings.Contains(strings.ToLower(m), "buffering") {
					t.Fatalf("middleware %q would buffer uploads in Traefik memory", m)
				}
			}
			if !slices.Contains(r.Middlewares, workloadStorageS3RateLimit) {
				t.Fatalf("middlewares = %v, want %s", r.Middlewares, workloadStorageS3RateLimit)
			}
			if slices.Index(r.Middlewares, "minerva-strip-forwarded-principal-headers") > slices.Index(r.Middlewares, workloadStorageS3RateLimit) {
				t.Fatalf("middlewares = %v, want the principal-header strip first", r.Middlewares)
			}
			rl := cfg.HTTP.Middlewares[workloadStorageS3RateLimit].RateLimit
			if rl == nil || rl.Average <= 100 {
				t.Fatalf("middleware %s must allow more than the public route's 100 req/s", workloadStorageS3RateLimit)
			}
			if rl.Average > 4000 {
				t.Fatalf("average = %d, want below the ~5000 req/s backend saturation point", rl.Average)
			}
			if rl.SourceCriterion.RequestHeaderName != "" {
				t.Fatalf("sourceCriterion = %q: SigV4 Authorization differs per request, key on source IP", rl.SourceCriterion.RequestHeaderName)
			}
		})
	}
}

// workload-auth in a workload cluster verifies Application-bound tokens against
// Hydra's JWKS. Only that one document may be reachable: the token, admin and
// introspection endpoints stay internal. The key set is public by design, so no
// ForwardAuth, but client-supplied principal headers are stripped and it is
// rate limited per source IP.
func TestWorkloadHydraJWKSRouter_ExposesOnlyTheKeySet(t *testing.T) {
	for _, tc := range workloadRouteFiles {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, tc.path)
			r, ok := cfg.HTTP.Routers[workloadHydraJWKSRouter]
			if !ok {
				t.Fatalf("router %q not found in %s", workloadHydraJWKSRouter, tc.path)
			}
			if want := "Path(`/.well-known/jwks.json`)"; r.Rule != want {
				t.Fatalf("rule = %q, want %q (exact path, never PathPrefix: /oauth2/token and the admin API must stay unreachable)", r.Rule, want)
			}
			if hasForwardAuth(r.Middlewares) {
				t.Fatalf("middlewares = %v, want no ForwardAuth (the key set is public)", r.Middlewares)
			}
			if !slices.Contains(r.Middlewares, "minerva-strip-forwarded-principal-headers") || !slices.Contains(r.Middlewares, workloadHydraJWKSRateLimit) {
				t.Fatalf("middlewares = %v, want the principal-header strip and %s", r.Middlewares, workloadHydraJWKSRateLimit)
			}
			if rl := cfg.HTTP.Middlewares[workloadHydraJWKSRateLimit].RateLimit; rl == nil || rl.Average <= 0 {
				t.Fatalf("middleware %s has no rateLimit with a positive average", workloadHydraJWKSRateLimit)
			}
			svc := cfg.HTTP.Services[r.Service]
			if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != tc.wantJWKSURL {
				t.Fatalf("service %q servers = %v, want [%s] (Hydra public listener, not the admin 4445)", r.Service, svc.LoadBalancer.Servers, tc.wantJWKSURL)
			}
		})
	}
}

// The workload orchestrator records the Namespace, RoleBinding and NetworkPolicy changes it makes.
// Like notification ingest, audit-writer verifies the ingest-audience token itself (ADR-0050), so
// the route has no ForwardAuth and carries its own per-credential limit. Production only: the dev
// workload cluster reaches audit-writer through a NodePort.
func TestWorkloadAuditIngestRouter_VerifiesTokenItselfAndIsRateLimitedPerCredential(t *testing.T) {
	// Arrange
	cfg := loadRoutersConfigFile(t, "workload-platform-routers.yml")
	const name = "workload-audit-ingest-ratelimit"

	// Act
	r, ok := cfg.HTTP.Routers["workload-audit-ingest-api"]

	// Assert
	if !ok {
		t.Fatal("router workload-audit-ingest-api not found")
	}
	if want := "PathPrefix(`/paas.audit.v1.AuditIngestService/`)"; r.Rule != want {
		t.Fatalf("rule = %q, want %q (ingest only, never the query or platform admin API)", r.Rule, want)
	}
	if want := []string{"minerva-strip-forwarded-principal-headers", name}; !slices.Equal(r.Middlewares, want) {
		t.Fatalf("middlewares = %v, want %v (no ForwardAuth: it verifies the gateway audience)", r.Middlewares, want)
	}
	rl := cfg.HTTP.Middlewares[name].RateLimit
	if rl == nil || rl.Average <= 0 || rl.SourceCriterion.RequestHeaderName != "Authorization" {
		t.Fatalf("middleware %s = %+v, want a positive limit keyed on the Authorization header", name, rl)
	}
	svc := cfg.HTTP.Services[r.Service]
	if want := "h2c://audit-writer.audit.svc.cluster.local:9096"; len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != want {
		t.Fatalf("service %q servers = %v, want [%s]", r.Service, svc.LoadBalancer.Servers, want)
	}
}

func TestPublicRouterFiles_NeverUseTheWorkloadEntryPoint(t *testing.T) {
	for _, tc := range workloadRouteFiles {
		t.Run(tc.publicRouters, func(t *testing.T) {
			data, err := os.ReadFile(tc.publicRouters)
			if err != nil {
				t.Fatalf("read %s: %v", tc.publicRouters, err)
			}
			if strings.Contains(string(data), "- "+workloadEntryPoint) {
				t.Fatalf("%s references the %q entryPoint; keep it in the dedicated file", tc.publicRouters, workloadEntryPoint)
			}
		})
	}
}

func TestLocalStaticConfig_DeclaresTheWorkloadEntryPoint(t *testing.T) {
	data, err := os.ReadFile("../../../dev/traefik/local/traefik-static.yml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "\n  "+workloadEntryPoint+":\n") {
		t.Fatalf("../../../dev/traefik/local/traefik-static.yml does not declare the %q entryPoint", workloadEntryPoint)
	}
}

// build-controller removes the tag a deleted Build pushed. Only that method is routed: the rest of
// RegistryService stays on the public web entryPoint. Production only; the dev stack's workload
// cluster uses the web NodePort for it.
func TestWorkloadRegistryRouter_ExposesOnlyDeleteTagBehindForwardAuth(t *testing.T) {
	// Arrange
	cfg := loadRoutersConfigFile(t, "workload-platform-routers.yml")

	// Act
	r, ok := cfg.HTTP.Routers[workloadRegistryDeleteTag]

	// Assert
	if !ok {
		t.Fatalf("router %q not found", workloadRegistryDeleteTag)
	}
	if want := "Path(`/paas.registry.v1.RegistryService/DeleteTag`)"; r.Rule != want {
		t.Fatalf("rule = %q, want %q", r.Rule, want)
	}
	if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
		t.Fatalf("middlewares = %v, want minerva-forwardauth-chain (RegistryService authorizes the forwarded principal)", r.Middlewares)
	}
	svc := cfg.HTTP.Services[r.Service]
	web := loadRoutersConfigFile(t, "routers.yml")
	webSvc := web.HTTP.Services[web.HTTP.Routers["web-console-registry-admin-api"].Service]
	if len(svc.LoadBalancer.Servers) != 1 || len(webSvc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != webSvc.LoadBalancer.Servers[0].URL {
		t.Fatalf("servers = %v, want the backend of the web RegistryService router %v", svc.LoadBalancer.Servers, webSvc.LoadBalancer.Servers)
	}
}

// The trigger dispatcher is an ordinary PubSub subscriber (ADR-0110) that runs in a workload
// cluster. It calls three methods; the rest of PubSubService (topic and subscription management,
// publishing) stays on the web entryPoint. Production only: the dev workload cluster's dispatcher
// uses the same chart file inside the Platform cluster.
func TestWorkloadPubSubRouter_ExposesOnlyTheDispatchersMethodsBehindForwardAuth(t *testing.T) {
	// Arrange
	cfg := loadRoutersConfigFile(t, "workload-platform-routers.yml")

	// Act
	r, ok := cfg.HTTP.Routers[workloadPubSubDispatcher]

	// Assert
	if !ok {
		t.Fatalf("router %q not found", workloadPubSubDispatcher)
	}
	want := "Path(`/paas.pubsub.v1.PubSubService/ListTopics`) || Path(`/paas.pubsub.v1.PubSubService/ListSubscriptions`) || Path(`/paas.pubsub.v1.PubSubService/IssueCredentials`)"
	if r.Rule != want {
		t.Fatalf("rule = %q, want %q", r.Rule, want)
	}
	if !slices.Contains(r.Middlewares, "minerva-forwardauth-chain") {
		t.Fatalf("middlewares = %v, want minerva-forwardauth-chain (PubSubService authorizes the forwarded principal)", r.Middlewares)
	}
	svc := cfg.HTTP.Services[r.Service]
	web := loadRoutersConfigFile(t, "routers.yml")
	webSvc := web.HTTP.Services[web.HTTP.Routers["web-console-pubsub-admin-api"].Service]
	if len(svc.LoadBalancer.Servers) != 1 || len(webSvc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != webSvc.LoadBalancer.Servers[0].URL {
		t.Fatalf("servers = %v, want the backend of the web PubSubService router %v", svc.LoadBalancer.Servers, webSvc.LoadBalancer.Servers)
	}
}
