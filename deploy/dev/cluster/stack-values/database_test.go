package stackvalues

// Invariants of the Database Service releases (CloudNativePG operator, Barman
// Cloud plugin, database-admin, database-backup-credentials;
// docs/todo/kind-stack-database-implementation-todo.md). Same role as
// exec_platform_test.go: the cross-chart wiring that a rendering test cannot see.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestDatabaseReleasesAreListedInTheirNamespace(t *testing.T) {
	want := map[string]string{
		"cloudnative-pg":              "cnpg-system",
		"plugin-barman-cloud":         "cnpg-system",
		"database-admin":              "database",
		"database-backup-credentials": "database",
	}
	have := map[string]release{}
	for _, r := range loadReleases(t) {
		have[r.name] = r
	}
	for name, ns := range want {
		r, ok := have[name]
		if !ok {
			t.Errorf("%s is not in %s", name, manifestFile)
			continue
		}
		if r.chart != name || r.namespace != ns {
			t.Errorf("%s: chart %q namespace %q, want chart %q namespace %q", name, r.chart, r.namespace, name, ns)
		}
	}
}

// The Orchestrator registers its DatabaseReconciler only when the CNPG and Barman
// CRDs exist, and database-admin creates Databases it must reconcile.
func TestDatabaseInstallOrder(t *testing.T) {
	pos := map[string]int{}
	for i, r := range loadReleases(t) {
		pos[r.name] = i
	}
	before := [][2]string{
		{"cloudnative-pg", "plugin-barman-cloud"}, // the plugin's certificates and CRDs follow the operator
		{"plugin-barman-cloud", "orchestrator"},   // ObjectStore CRD before the Orchestrator watches it
		{"workload-rbac", "database-admin"},
		{"project-admin", "database-admin"},
		{"storage-admin", "database-backup-credentials"}, // creates sys-database-backups (ADR-0092)
		{"database-admin", "database-backup-credentials"},
		{"prometheus", "database-admin"}, // GetUsage reads it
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

// The Orchestrator creates an ObjectStore of this name in each Environment Namespace and
// database-backup-credentials writes the Secret it reads; a mismatch only shows when a
// backup runs.
func TestDatabaseBackupWiringAgrees(t *testing.T) {
	_, orch := execRelease(t, "orchestrator")
	_, creds := execRelease(t, "database-backup-credentials")

	if got := fmt.Sprint(lookupAny(orch, "database.enabled")); got != "true" {
		t.Errorf("orchestrator database.enabled = %q, want true", got)
	}
	if got := lookup(orch, "database.operatorNamespace"); got != "cnpg-system" {
		t.Errorf("orchestrator database.operatorNamespace = %q, want cnpg-system", got)
	}
	for _, pair := range [][2]string{
		{"database.backup.objectStore", "backup.objectStore"},
		{"database.backup.credentialsSecret", "backup.credentialsSecret"},
	} {
		a, b := lookup(orch, pair[0]), lookup(creds, pair[1])
		if a == "" || a != b {
			t.Errorf("orchestrator %s = %q, database-backup-credentials %s = %q: must be equal and set", pair[0], a, pair[1], b)
		}
	}
	if got := lookup(orch, "database.backup.endpointURL"); !strings.Contains(got, "paas-storage") {
		t.Errorf("orchestrator database.backup.endpointURL = %q, want the SeaweedFS S3 in paas-storage", got)
	}
}

// database-backup-credentials runs as database-admin's trusted ServiceAccount (the bucket is
// named after the verified service), so both read one Hydra client.
func TestDatabaseServicesShareOneHydraClient(t *testing.T) {
	_, admin := execRelease(t, "database-admin")
	_, creds := execRelease(t, "database-backup-credentials")
	for _, key := range []string{"hydra.clientSecretRef.name", "hydra.clientSecretRef.key", "hydra.tokenURL"} {
		a, b := lookup(admin, key), lookup(creds, key)
		if a == "" || a != b {
			t.Errorf("%s: database-admin %q vs database-backup-credentials %q, want equal and set", key, a, b)
		}
	}
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	name := lookup(admin, "hydra.clientSecretRef.name")
	if !strings.Contains(string(raw), "ensure_secret_if_absent database "+name+" ") {
		t.Errorf("stack.sh must create the placeholder Secret database/%s with ensure_secret_if_absent", name)
	}
}

// Unlike the application-execution admin services, Traefik's routers.yml dials database-admin
// with an explicit port, so the Service must keep serving exactly that port.
func TestDatabaseAdminServicePortsMatchTraefikRoutes(t *testing.T) {
	_, v := execRelease(t, "database-admin")
	routers, err := os.ReadFile(filepath.Join(helmChartsDir, "traefik", "dynamic", "routers.yml"))
	if err != nil {
		t.Fatal(err)
	}
	operator, err := os.ReadFile(filepath.Join(helmChartsDir, "traefik", "dynamic", "service-operator-routers.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		key, routes string
		file        []byte
	}{
		{"httpPort", "routers.yml", routers},
		{"serviceOperatorPort", "service-operator-routers.yml", operator},
	} {
		// An unset value renders chart defaults; read them from the chart.
		port := chartDefault(t, "database-admin", "service."+c.key)
		if v := lookup(v, "service."+c.key); v != "" {
			port = v
		}
		if want := "database-admin.database.svc.cluster.local:" + port; !strings.Contains(string(c.file), want) {
			t.Errorf("service.%s = %s, but %s does not route to %s", c.key, port, c.routes, want)
		}
	}
}

func chartDefault(t *testing.T, chart, path string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(helmChartsDir, chart, "values.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return lookup(v, path)
}

func TestDatabaseWiringAcrossPlatformCharts(t *testing.T) {
	_, tr := execRelease(t, "traefik")
	np, _ := tr["networkPolicy"].(map[string]any)
	from, _ := np["internalFrom"].([]any)
	seen := false
	for _, f := range from {
		m, _ := f.(map[string]any)
		sel, _ := m["namespaceSelector"].(map[string]any)
		ml, _ := sel["matchLabels"].(map[string]any)
		seen = seen || ml["kubernetes.io/metadata.name"] == "database"
	}
	if !seen {
		t.Error("traefik networkPolicy.internalFrom lacks namespace database")
	}

	_, rbac := execRelease(t, "workload-rbac")
	if got := fmt.Sprint(lookupAny(rbac, "components.database")); got != "true" {
		t.Errorf("workload-rbac components.database = %q, want true", got)
	}
	_, prom := execRelease(t, "prometheus")
	if got := fmt.Sprint(lookupAny(prom, "cloudnativePG.enabled")); got != "true" {
		t.Errorf("prometheus cloudnativePG.enabled = %q, want true (database-admin's GetUsage source)", got)
	}
}

func TestDatabaseAdminRecordsAuditEventsAndIsRegistered(t *testing.T) {
	_, v := execRelease(t, "database-admin")
	if got := lookup(v, "audit.writerAddr"); got != "audit-writer.audit.svc.cluster.local:9096" {
		t.Errorf("database-admin audit.writerAddr = %q", got)
	}
	if got := lookup(v, "audit.sourceService"); got != "database" {
		t.Errorf("database-admin audit.sourceService = %q, want database", got)
	}
	bootstrap, err := os.ReadFile("../bootstrap.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--service-name=database ", "--service-name=database\n"} {
		if strings.Contains(string(bootstrap), want) {
			return
		}
	}
	t.Error("bootstrap.sh does not register a trusted ServiceAccount with --service-name=database")
}

// The platform's GitHub App (ADR-0121) is optional on the Kind stack: stack.sh
// writes an application-admin overlay from $STATE_DIR/github-app.env. The overlay
// has to render, and the Secret it names has to be the one stack.sh provisions.
func TestGitHubAppOverlayRendersAndNamesTheProvisionedSecret(t *testing.T) {
	const secretName = "application-admin-github-app"
	script, err := os.ReadFile("../stack.sh")
	if err != nil {
		t.Fatal(err)
	}
	src := string(script)
	for _, want := range []string{"write_github_app_overlay()", "\n  write_github_app_overlay\n", secretName} {
		if !strings.Contains(src, want) {
			t.Errorf("stack.sh does not contain %q", want)
		}
	}

	overlay := filepath.Join(t.TempDir(), "github-app.yaml")
	body := fmt.Sprintf("githubApp:\n  appID: \"1\"\n  slug: s\n  clientID: c\n  installationsNamespace: paas-system\n  secretName: %s\n", secretName)
	if err := os.WriteFile(overlay, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("helm", "template", "application-admin", filepath.Join(helmChartsDir, "application-admin"),
		"-f", filepath.Join(".", "application-admin.yaml"), "-f", overlay)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), `secretName: "`+secretName+`"`) {
		t.Errorf("rendered chart does not mount %s", secretName)
	}
}

// `stack.sh up` inside bootstrap rolls Traefik and Hydra, and a kubectl port-forward whose
// Pod rolled keeps listening while every connection fails. An open TCP port therefore does
// not mean the forward works: ensure_forward has to ask for a real response and replace a
// listener that does not give one (found on the Kind stack: init-catalog hit "connection
// refused" on :8001 although :8001 was open when ensure_forward looked).
func TestBootstrapEnsureForwardChecksForARealResponseAndReplacesADeadListener(t *testing.T) {
	raw, err := os.ReadFile("../bootstrap.sh")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	start := strings.Index(src, "ensure_forward() {")
	if start < 0 {
		t.Fatal("bootstrap.sh has no ensure_forward")
	}
	body := src[start : start+strings.Index(src[start:], "\n}\n")]
	if strings.Contains(body, "/dev/tcp") {
		t.Error("ensure_forward still trusts an open TCP port")
	}
	for _, want := range []string{"curl", "ss -ltnp", "kill"} {
		if !strings.Contains(body, want) {
			t.Errorf("ensure_forward does not use %q (probe a response, stop the dead listener, reopen)", want)
		}
	}
}
