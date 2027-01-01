package traefik

import (
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The Node Agent of a workload cluster reaches the Platform's IAM Authz over
// gRPC through the workload entryPoint. IAM Authz has no caller authentication
// of its own and ForwardAuth cannot front it (it is the decision point), so the
// route is mutual TLS: only a client certificate signed by the Platform's
// workload-client CA gets through. These tests pin that posture.

const (
	workloadIAMAuthzRouter = "workload-iam-authz"
	// TLSOption object of the chart (templates/workload-mtls.yaml) in the release namespace.
	workloadIAMAuthzTLSOpt = "traefik-workload-iam-authz-mtls@kubernetescrd"
	workloadIAMAuthzFile   = "workload-platform-routers.yml"
)

type mtlsConfig struct {
	HTTP struct {
		Routers map[string]struct {
			Rule        string   `yaml:"rule"`
			Service     string   `yaml:"service"`
			Middlewares []string `yaml:"middlewares"`
			EntryPoints []string `yaml:"entryPoints"`
			TLS         *struct {
				Options string `yaml:"options"`
			} `yaml:"tls"`
		} `yaml:"routers"`
	} `yaml:"http"`
	// TLS material must not live in the file provider: Traefik does not re-read files a
	// certificate is rotated into. See TestWorkloadMTLSMaterialIsNotInTheFileProvider.
	TLS map[string]any `yaml:"tls"`
}

func loadMTLSConfig(t *testing.T) mtlsConfig {
	t.Helper()
	data, err := os.ReadFile(workloadIAMAuthzFile)
	if err != nil {
		t.Fatal(err)
	}
	var cfg mtlsConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestWorkloadIAMAuthzRouter_IsGRPCOnlyAndRequiresAClientCertificate(t *testing.T) {
	cfg := loadMTLSConfig(t)
	r, ok := cfg.HTTP.Routers[workloadIAMAuthzRouter]
	if !ok {
		t.Fatalf("router %q not found", workloadIAMAuthzRouter)
	}
	if want := "Host(`iam-authz.minerva.example`) && (Path(`/paas.iam.v1.IamAuthzService/CheckPermission`) || Path(`/paas.iam.v1.IamAuthzService/CheckPermissions`))"; r.Rule != want {
		t.Fatalf("rule = %q, want %q (exact paths of the two methods the node agent needs, never a service-wide prefix: ListEffectivePermissions and CheckPermissionForPrincipals query arbitrary principals and must stay unreachable from workload clusters)", r.Rule, want)
	}
	if !slices.Equal(r.EntryPoints, []string{workloadEntryPoint}) {
		t.Fatalf("entryPoints = %v, want only %q", r.EntryPoints, workloadEntryPoint)
	}
	if r.TLS == nil || r.TLS.Options != workloadIAMAuthzTLSOpt {
		t.Fatalf("tls = %+v, want options %q (a router without tls would serve plaintext)", r.TLS, workloadIAMAuthzTLSOpt)
	}
	for _, m := range r.Middlewares {
		if strings.Contains(m, "forwardauth") {
			t.Fatalf("middlewares = %v: ForwardAuth would call IAM Authz to authorize the call to IAM Authz", r.Middlewares)
		}
	}
	if !slices.Contains(r.Middlewares, "minerva-strip-forwarded-principal-headers") {
		t.Fatalf("middlewares = %v, want the principal-header strip", r.Middlewares)
	}
}

// A certificate or CA path in the file provider is read once: when cert-manager rotates the Secret,
// the mounted file changes but Traefik keeps serving (and verifying against) the old one until it
// restarts (verified on kind, 2026-11-08). The Kubernetes CRD provider watches Secrets, so the
// server certificate (TLSStore) and client CA (TLSOption) are chart objects, not file entries.
func TestWorkloadMTLSMaterialIsNotInTheFileProvider(t *testing.T) {
	cfg := loadMTLSConfig(t)
	if len(cfg.TLS) != 0 {
		t.Fatalf("%s has a top-level tls block %v: certificates and client CAs belong to templates/workload-mtls.yaml and the default TLSStore", workloadIAMAuthzFile, cfg.TLS)
	}
}

func TestWorkloadIAMAuthzService_IsTheGRPCListener(t *testing.T) {
	cfg := loadRoutersConfigFile(t, workloadIAMAuthzFile)
	r := cfg.HTTP.Routers[workloadIAMAuthzRouter]
	svc := cfg.HTTP.Services[r.Service]
	if len(svc.LoadBalancer.Servers) != 1 || svc.LoadBalancer.Servers[0].URL != "h2c://iam-authz.iam.svc.cluster.local:9095" {
		t.Fatalf("service %q servers = %v, want [h2c://iam-authz.iam.svc.cluster.local:9095]", r.Service, svc.LoadBalancer.Servers)
	}
}

func TestWorkloadIAMAuthzRouter_IsRateLimitedPerSource(t *testing.T) {
	cfg := loadRoutersConfigFile(t, workloadIAMAuthzFile)
	r := cfg.HTTP.Routers[workloadIAMAuthzRouter]
	for _, m := range r.Middlewares {
		if rl := cfg.HTTP.Middlewares[m].RateLimit; rl != nil && rl.Average > 0 {
			return
		}
	}
	t.Fatalf("middlewares = %v, want a rateLimit with a positive average", r.Middlewares)
}
