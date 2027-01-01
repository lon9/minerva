package stackvalues

// Invariants of the PubSub Service releases (nats-tenant, pubsub-admin;
// docs/todo/kind-stack-pubsub-implementation-todo.md). Same role as database_test.go:
// the cross-chart wiring that a rendering test cannot see.
//
// nats-tenant is the Tenant NATS (operator mode, one Account per Project) and is a
// different cluster from `nats`, which carries the control plane's own events.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestPubSubReleasesAreListedInTheirNamespace(t *testing.T) {
	for name, ns := range map[string]string{"nats-tenant": "nats-tenant", "pubsub-admin": "pubsub"} {
		r, _ := execRelease(t, name)
		if r.chart != name || r.namespace != ns {
			t.Errorf("%s: chart %q namespace %q, want chart %q namespace %q", name, r.chart, r.namespace, name, ns)
		}
	}
}

func TestPubSubInstallOrder(t *testing.T) {
	pos := map[string]int{}
	for i, r := range loadReleases(t) {
		pos[r.name] = i
	}
	before := [][2]string{
		{"nats-tenant", "pubsub-admin"}, // it dials the Tenant NATS and pushes Accounts at startup
		{"postgres", "pubsub-admin"},    // migrates its own database at startup
		{"hydra", "pubsub-admin"},       // client credentials for audit / notification
		{"audit-writer", "pubsub-admin"},
		{"notification-worker", "pubsub-admin"},
		{"iam-nodeagent", "pubsub-admin"}, // pkg/authz dials the node agent's socket first
		{"pubsub-admin", "web-console"},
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

// natsTenantBootstrapFlags are the flags stack.sh gives `scripts/pubsub-dev-nats -production`,
// the only thing that creates the operator-mode Secrets both releases mount.
func natsTenantBootstrapFlags(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	var line string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.Contains(l, "pubsub-dev-nats") && strings.Contains(l, "-production") {
			line = l
		}
	}
	if line == "" {
		t.Fatal("stack.sh does not run scripts/pubsub-dev-nats -production, so nobody creates the Tenant NATS auth and system creds Secrets")
	}
	flags := map[string]string{}
	for _, m := range regexp.MustCompile(`(-[a-z-]+)[ =]([^\s\\)]+)`).FindAllStringSubmatch(line, -1) {
		flags[m[1]] = m[2]
	}
	return flags
}

// The Secrets are created by name from flags and mounted by name from values; a mismatch
// leaves a Pod stuck in ContainerCreating (auth) or pubsub-admin unable to dial NATS (creds).
func TestPubSubSecretNamesMatchTheBootstrapScript(t *testing.T) {
	flags := natsTenantBootstrapFlags(t)
	tenant, tv := execRelease(t, "nats-tenant")
	admin, av := execRelease(t, "pubsub-admin")

	for flag, want := range map[string]string{
		"-auth-secret":      lookup(tv, "authSecretName"),
		"-creds-secret":     lookup(av, "config.systemCredsSecretRef.name"),
		"-tenant-namespace": tenant.namespace,
		"-namespace":        admin.namespace,
	} {
		if want == "" || flags[flag] != want {
			t.Errorf("stack.sh passes %s %q to pubsub-dev-nats, values/releases say %q", flag, flags[flag], want)
		}
	}
	if got := lookup(av, "config.systemCredsSecretRef.key"); got != "sys.creds" {
		t.Errorf("config.systemCredsSecretRef.key = %q, want sys.creds (the key pubsub-dev-nats writes)", got)
	}
	// The signing seeds live in the namespace the script was told about; pubsub-admin's Role is created there.
	if ns := lookup(av, "config.keyNamespace"); ns != "" && ns != admin.namespace {
		t.Errorf("config.keyNamespace = %q, but pubsub-dev-nats writes the seeds to %q", ns, admin.namespace)
	}
	if ref := lookup(av, "config.operatorKeyRef"); ref != "" && ref != "operator" {
		t.Errorf("config.operatorKeyRef = %q, but pubsub-dev-nats creates the signing key as Secret operator", ref)
	}
}

// pubsub-admin pushes Accounts through nats-tenant's Service, not the core `nats`.
func TestPubSubAdminDialsTheTenantNATS(t *testing.T) {
	tenant, _ := execRelease(t, "nats-tenant")
	_, av := execRelease(t, "pubsub-admin")
	want := fmt.Sprintf("nats://nats-tenant.%s.svc.cluster.local:4222", tenant.namespace)
	if got := lookup(av, "config.natsURL"); got != want {
		t.Errorf("config.natsURL = %q, want %q (the Tenant NATS Service, not the core nats)", got, want)
	}
	if got := lookup(av, "config.publicNATSURL"); got == "" {
		t.Error("config.publicNATSURL is empty: issued credentials would carry no endpoint")
	}
}

// A Stream cannot have more replicas than the cluster has servers, and pubsub-admin's
// default is 3 (R3). Kind runs one server, so the two numbers must be set together.
func TestPubSubStreamReplicasFitTheTenantCluster(t *testing.T) {
	_, tv := execRelease(t, "nats-tenant")
	_, av := execRelease(t, "pubsub-admin")
	servers := fmt.Sprint(lookupAny(tv, "replicas"))
	streams := fmt.Sprint(lookupAny(av, "config.natsReplicas"))
	if servers != streams {
		t.Errorf("nats-tenant replicas = %s but pubsub-admin config.natsReplicas = %s: Streams would fail to create", servers, streams)
	}
}

// nats-tenant's NetworkPolicy admits the replicas' cluster and monitor ports, and the client
// port, only from adminFrom; pubsub-admin lives in another namespace, so the default
// (same-namespace podSelector) would lock it out.
func TestPubSubAdminIsAdmittedByTheTenantNATS(t *testing.T) {
	admin, _ := execRelease(t, "pubsub-admin")
	_, tv := execRelease(t, "nats-tenant")
	list, _ := lookupAny(tv, "networkPolicy.adminFrom").([]any)
	found := false
	for _, e := range list {
		s := fmt.Sprint(e)
		if strings.Contains(s, admin.namespace) && strings.Contains(s, "pubsub-admin") {
			found = true
		}
	}
	if !found {
		t.Errorf("nats-tenant networkPolicy.adminFrom does not admit app=pubsub-admin in namespace %s", admin.namespace)
	}
}

// Postgres and Traefik's internal entryPoint admit only the namespaces they list.
func TestPubSubNamespaceIsAdmittedByPostgresAndTraefik(t *testing.T) {
	for _, c := range []struct{ release, key string }{
		{"postgres", "networkPolicy.clientFrom"},
		{"traefik", "networkPolicy.internalFrom"},
	} {
		_, v := execRelease(t, c.release)
		list, _ := lookupAny(v, c.key).([]any)
		found := false
		for _, e := range list {
			if strings.Contains(fmt.Sprint(e), "pubsub") {
				found = true
			}
		}
		if !found {
			t.Errorf("%s %s does not admit the pubsub namespace", c.release, c.key)
		}
	}
}

func TestPubSubDatabaseSecretIsItsOwnRole(t *testing.T) {
	_, v := execRelease(t, "pubsub-admin")
	if got := lookup(v, "config.databaseURLSecretRef.name"); got != "pubsub-database" {
		t.Errorf("config.databaseURLSecretRef.name = %q, want pubsub-database", got)
	}
	if got := lookup(v, "config.databaseURLSecretRef.key"); got != "url" {
		t.Errorf("config.databaseURLSecretRef.key = %q, want url", got)
	}
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `ensure_secret pubsub pubsub-database "url=$(pg_dsn pubsub)"`) {
		t.Error("stack.sh does not create pubsub/pubsub-database from the generated pubsub role")
	}
}

// pubsub-admin's Hydra client is the ServiceAccount bootstrap.sh registers as the trusted
// system service `pubsub`, with an operator endpoint IAM can reach (its internal listener).
func TestPubSubHydraClientIsRegisteredAsThePubSubService(t *testing.T) {
	_, v := execRelease(t, "pubsub-admin")
	name := lookup(v, "hydra.clientSecretRef.name")
	raw, err := os.ReadFile("../bootstrap.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	if name == "" || !strings.Contains(script, "pubsub-admin:pubsub:"+name) {
		t.Errorf("bootstrap.sh does not write the Secret pubsub/%s for pubsub-admin", name)
	}
	if !strings.Contains(script, "--service-name=pubsub ") || !strings.Contains(script, `--operator-endpoint="pubsub-$OPERATOR_HOST_SUFFIX"`) {
		t.Error("bootstrap.sh does not register the trusted system service `pubsub` with its operator endpoint")
	}
	if !regexp.MustCompile(`for svc in [^;\n]*\bpubsub\b`).MatchString(script) {
		t.Error("bootstrap.sh does not pull pubsub's permission catalog into IAM")
	}
	// audit-writer compares source_service with the registered service_name.
	if got := lookup(v, "audit.sourceService"); got != "pubsub" {
		t.Errorf("audit.sourceService = %q, want pubsub", got)
	}
	if got := lookup(v, "notification.sourceService"); got != "pubsub" {
		t.Errorf("notification.sourceService = %q, want pubsub", got)
	}
	if got := lookup(v, "audit.writerAddr"); got != "audit-writer.audit.svc.cluster.local:9096" {
		t.Errorf("audit.writerAddr = %q, want audit-writer's ingest listener", got)
	}
	if got := lookup(v, "notification.workerAddr"); got != "notification-worker.notification.svc.cluster.local:9097" {
		t.Errorf("notification.workerAddr = %q, want notification-worker's listener", got)
	}
}

// IAM pulls the permission catalog and the Operator surface through "<name>-operator".
func TestPubSubIsRoutable(t *testing.T) {
	values, err := os.ReadFile(filepath.Join(helmChartsDir, "traefik", "values.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^\s+- pubsub\s*$`).Match(values) {
		t.Error("traefik operatorServices does not list pubsub")
	}
}

func TestPubSubImageIsBuilt(t *testing.T) {
	raw, err := os.ReadFile("../../../../mk/image.mk")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^IMAGE_SERVICES :=.*\bpubsub-admin\b`).Match(raw) {
		t.Error("mk/image.mk IMAGE_SERVICES does not include pubsub-admin, so stack.sh cannot build its image")
	}
}
