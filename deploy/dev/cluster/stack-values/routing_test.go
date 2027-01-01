package stackvalues

// Invariants of the Routing Service releases (routing-admin, routing-controller;
// docs/todo/kind-stack-routing-implementation-todo.md). Same role as pubsub_test.go:
// the cross-chart wiring that a rendering test cannot see.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// kindIssuerName is the ClusterIssuer routing-controller asks for Certificates. Kind creates
// it in routing.sh (Pebble as the CA) with the production issuer's name and shape.
const kindIssuerName = "custom-domains-acme-http01"

func TestRoutingReleasesAreListedInTheirNamespace(t *testing.T) {
	for _, name := range []string{"routing-admin", "routing-controller"} {
		r, _ := execRelease(t, name)
		if r.chart != name || r.namespace != "routing" {
			t.Errorf("%s: chart %q namespace %q, want chart %q namespace routing (Traefik's routers.yml dials routing-admin.routing.svc)", name, r.chart, r.namespace, name)
		}
	}
}

func TestRoutingInstallOrder(t *testing.T) {
	pos := map[string]int{}
	for i, r := range loadReleases(t) {
		pos[r.name] = i
	}
	before := [][2]string{
		{"postgres", "routing-admin"},            // migrates its own database at startup
		{"hydra", "routing-admin"},               // client credentials for audit / notification
		{"audit-writer", "routing-admin"},        // events
		{"notification-worker", "routing-admin"}, // events
		{"iam-nodeagent", "routing-admin"},       // pkg/authz dials the node agent's socket first
		{"workload-rbac", "routing-admin"},       // the ClusterRoles both processes are bound to
		{"workload-rbac", "routing-controller"},
		{"paas-crds", "routing-controller"}, // watches CustomDomain
		{"traefik", "routing-controller"},   // its IngressRoutes and the acme-solver provider
		{"application-admin", "routing-admin"},
		{"routing-admin", "web-console"},
	}
	for _, p := range before {
		a, okA := pos[p[0]]
		b, okB := pos[p[1]]
		if !okA || !okB {
			t.Errorf("order %s -> %s: a release is missing from %s", p[0], p[1], manifestFile)
			continue
		}
		if a >= b {
			t.Errorf("%s must be installed before %s", p[0], p[1])
		}
	}
}

// routing-controller silently defaults to the production issuer's name; Kind must say it,
// and the issuer routing.sh creates must carry exactly that name.
func TestRoutingControllerUsesTheIssuerKindCreates(t *testing.T) {
	_, v := execRelease(t, "routing-controller")
	if got := lookup(v, "issuerName"); got != kindIssuerName {
		t.Errorf("issuerName = %q, want %q", got, kindIssuerName)
	}
	script, err := os.ReadFile("../routing.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), "metadata: {name: "+kindIssuerName+"}") {
		t.Errorf("routing.sh does not create ClusterIssuer %s", kindIssuerName)
	}
	prod, err := os.ReadFile(filepath.Join("..", "..", "..", "cluster", "cert-manager", "custom-domains-clusterissuer.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prod), "name: "+kindIssuerName) {
		t.Errorf("the production issuer is no longer named %s: Kind's copy would drift", kindIssuerName)
	}
}

// The Pebble issuer and the CoreDNS rewrite exist before routing-controller starts asking for
// Certificates, so stack.sh must run routing.sh; it does so after cert-manager and Traefik.
func TestStackScriptPreparesTheIssuer(t *testing.T) {
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^\s*(bash\s+)?"\$HERE/routing\.sh"`).Match(raw) {
		t.Error("stack.sh does not run routing.sh, so no ClusterIssuer " + kindIssuerName + " exists")
	}
}

// DNS verification asks ROUTING_DNS_RESOLVERS, and the platform base domain is where
// routing-probe lives; both must point at what routing.sh serves.
func TestRoutingAdminDNSWiring(t *testing.T) {
	_, v := execRelease(t, "routing-admin")
	if list, _ := lookupAny(v, "config.dnsResolvers").([]any); len(list) == 0 {
		t.Error("config.dnsResolvers is empty: the process refuses to start without a resolver")
	}
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`APPS_DOMAIN=\$\{APPS_DOMAIN:-([^}]+)\}`).FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatal("stack.sh does not default APPS_DOMAIN")
	}
	if got := lookup(v, "config.appsBaseDomain"); got != m[1] {
		t.Errorf("config.appsBaseDomain = %q, want stack.sh's APPS_DOMAIN default %q", got, m[1])
	}
}

func TestRoutingAdminDatabaseSecretIsItsOwnRole(t *testing.T) {
	_, v := execRelease(t, "routing-admin")
	if got := lookup(v, "config.databaseURLSecretRef.name"); got != "routing-database" {
		t.Errorf("config.databaseURLSecretRef.name = %q, want routing-database", got)
	}
	if got := lookup(v, "config.databaseURLSecretRef.key"); got != "url" {
		t.Errorf("config.databaseURLSecretRef.key = %q, want url", got)
	}
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `ensure_secret routing routing-database "url=$(pg_dsn routing)"`) {
		t.Error("stack.sh does not create routing/routing-database from the generated routing role")
	}
}

// routing-admin's Hydra client is the ServiceAccount bootstrap.sh registers as the trusted
// system service `routing`, with an operator endpoint IAM can reach (its internal listener).
func TestRoutingHydraClientIsRegisteredAsTheRoutingService(t *testing.T) {
	_, v := execRelease(t, "routing-admin")
	name := lookup(v, "hydra.clientSecretRef.name")
	raw, err := os.ReadFile("../bootstrap.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	if name == "" || !strings.Contains(script, "routing-admin:routing:"+name) {
		t.Errorf("bootstrap.sh does not write the Secret routing/%s for routing-admin", name)
	}
	if !strings.Contains(script, "--service-name=routing ") || !strings.Contains(script, `--operator-endpoint="routing-$OPERATOR_HOST_SUFFIX"`) {
		t.Error("bootstrap.sh does not register the trusted system service `routing` with its operator endpoint")
	}
	if !regexp.MustCompile(`for svc in [^;\n]*\brouting\b`).MatchString(script) {
		t.Error("bootstrap.sh does not pull routing's permission catalog into IAM")
	}
	// audit-writer compares source_service with the registered service_name.
	if got := lookup(v, "audit.sourceService"); got != "routing" {
		t.Errorf("audit.sourceService = %q, want routing", got)
	}
	if got := lookup(v, "notification.sourceService"); got != "routing" {
		t.Errorf("notification.sourceService = %q, want routing", got)
	}
	if got := lookup(v, "audit.writerAddr"); got != "audit-writer.audit.svc.cluster.local:9096" {
		t.Errorf("audit.writerAddr = %q, want audit-writer's ingest listener", got)
	}
	if got := lookup(v, "notification.workerAddr"); got != "notification-worker.notification.svc.cluster.local:9097" {
		t.Errorf("notification.workerAddr = %q, want notification-worker's listener", got)
	}
}

// Postgres and Traefik's internal entryPoint admit only the namespaces they list.
func TestRoutingNamespaceIsAdmittedByPostgresAndTraefik(t *testing.T) {
	for _, c := range []struct{ release, key string }{
		{"postgres", "networkPolicy.clientFrom"},
		{"traefik", "networkPolicy.internalFrom"},
	} {
		_, v := execRelease(t, c.release)
		list, _ := lookupAny(v, c.key).([]any)
		found := false
		for _, e := range list {
			if strings.Contains(strings.ReplaceAll(strings.TrimSpace(fmt.Sprint(e)), " ", ""), "kubernetes.io/metadata.name:routing") {
				found = true
			}
		}
		if !found {
			t.Errorf("%s %s does not admit the routing namespace", c.release, c.key)
		}
	}
}

// workload-rbac binds the ClusterRoles of both processes only when routing is enabled.
func TestWorkloadRBACEnablesRouting(t *testing.T) {
	_, v := execRelease(t, "workload-rbac")
	if got := lookupAny(v, "components.routing"); got != true {
		t.Errorf("components.routing = %v, want true: routing-controller would have no rights", got)
	}
}

func TestRoutingImagesAreBuilt(t *testing.T) {
	raw, err := os.ReadFile("../../../../mk/image.mk")
	if err != nil {
		t.Fatal(err)
	}
	for _, svc := range []string{"routing-admin", "routing-controller"} {
		if !regexp.MustCompile(`(?m)^IMAGE_SERVICES :=.*\b` + svc + `\b`).Match(raw) {
			t.Errorf("mk/image.mk IMAGE_SERVICES does not include %s", svc)
		}
	}
}
