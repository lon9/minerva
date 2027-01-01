package stackvalues

// The workload observability releases (VictoriaLogs, the Fluent Bit collector,
// workloadobs-admin; docs/todo/kind-stack-exec-platform-implementation-todo.md,
// Phase 5). Each pair of charts names the other's Service in its own values, so a
// mismatch only shows up as an empty `minerva workloads logs`.

import (
	"os"
	"regexp"
	"testing"
)

func versionsEnv(t *testing.T, key string) string {
	t.Helper()
	raw, err := os.ReadFile("../versions.env")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^` + key + `=(\S+)$`).FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatalf("%s is not set in versions.env", key)
	}
	return m[1]
}

func TestObsReleasesAreListedInTheirNamespace(t *testing.T) {
	want := map[string]string{
		"victorialogs":      "monitoring", // workloadobs-admin's backends default to it
		"log-collector":     "monitoring",
		"workloadobs-admin": "workloadobs", // where Traefik's routers.yml sends it
	}
	for name, ns := range want {
		if r, _ := execRelease(t, name); r.chart != name || r.namespace != ns {
			t.Errorf("%s = chart %s in %s, want chart %s in %s", name, r.chart, r.namespace, name, ns)
		}
	}
}

func TestObsInstallOrder(t *testing.T) {
	pos := map[string]int{}
	for i, r := range loadReleases(t) {
		pos[r.name] = i
	}
	for _, p := range [][2]string{
		{"victorialogs", "log-collector"},   // the collector forwards to it
		{"prometheus", "workloadobs-admin"}, // both backends exist before the proxy
		{"victorialogs", "workloadobs-admin"},
		{"workload-rbac", "workloadobs-admin"}, // the proxy Role it is bound to
		{"project-admin", "workloadobs-admin"},
	} {
		a, okA := pos[p[0]]
		b, okB := pos[p[1]]
		if !okA || !okB || a >= b {
			t.Errorf("%s must be listed (and installed) before %s", p[0], p[1])
		}
	}
}

// Third-party images carry no default tag; the stack pins the one versions.env
// names (spike 15).
func TestObsThirdPartyImagesArePinnedToVersionsEnv(t *testing.T) {
	for release, key := range map[string]string{
		"victorialogs":  "VICTORIALOGS_VERSION",
		"log-collector": "FLUENT_BIT_VERSION",
	} {
		_, v := execRelease(t, release)
		if got, want := lookup(v, "image.tag"), versionsEnv(t, key); got != want {
			t.Errorf("%s image.tag = %q, want %q (%s)", release, got, want, key)
		}
	}
}

func TestObsCollectorForwardsToVictoriaLogs(t *testing.T) {
	vl, vlValues := execRelease(t, "victorialogs")
	_, collector := execRelease(t, "log-collector")

	service := lookup(vlValues, "service.name")
	if service == "" {
		service = "victorialogs" // chart default
	}
	if got, want := lookup(collector, "victorialogs.host"), service+"."+vl.namespace+".svc"; got != "" && got != want {
		t.Errorf("log-collector victorialogs.host = %q, want %q", got, want)
	}
}

// workloadobs-admin's service-proxy Role (workload-rbac) names the two backend
// Services; the process must be told the same ones.
func TestObsAdminReachesTheInstalledBackends(t *testing.T) {
	_, admin := execRelease(t, "workloadobs-admin")
	_, rbac := execRelease(t, "workload-rbac")
	vl, _ := execRelease(t, "victorialogs")
	prom, _ := execRelease(t, "prometheus")

	if got := lookup(admin, "backends.victoriaLogs.namespace"); got != "" && got != vl.namespace {
		t.Errorf("backends.victoriaLogs.namespace = %q, VictoriaLogs runs in %q", got, vl.namespace)
	}
	if got := lookup(admin, "backends.prometheus.namespace"); got != "" && got != prom.namespace {
		t.Errorf("backends.prometheus.namespace = %q, Prometheus runs in %q", got, prom.namespace)
	}
	if on, _ := lookupAny(rbac, "components.workloadobs").(bool); !on {
		t.Error("workload-rbac components.workloadobs must be true: the proxy Role is what lets workloadobs-admin read the backends")
	}
	if got := lookup(rbac, "monitoringNamespace"); got != "" && got != vl.namespace {
		t.Errorf("workload-rbac monitoringNamespace = %q, backends run in %q", got, vl.namespace)
	}
}

// A single-cluster stack must not use the in-cluster ServiceAccount token through
// a kubeconfig file it does not have.
func TestObsAdminStartsAsAPlaceholderHydraClient(t *testing.T) {
	r, v := execRelease(t, "workloadobs-admin")
	if got := lookup(v, "hydra.clientSecretRef.name"); got != "workloadobs-admin-hydra-client" {
		t.Fatalf("hydra.clientSecretRef.name = %q", got)
	}
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	want := regexp.MustCompile(`ensure_secret_if_absent\s+` + r.namespace + `\s+workloadobs-admin-hydra-client`)
	if !want.Match(raw) {
		t.Errorf("stack.sh must create the placeholder Secret %s/workloadobs-admin-hydra-client", r.namespace)
	}
}

func TestObsBootstrapRegistersWorkloadobs(t *testing.T) {
	raw, err := os.ReadFile("../bootstrap.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, re := range []string{
		`bootstrap_sa workloadobs-service\s+workloadobs-admin:workloadobs:workloadobs-admin-hydra-client`,
		`--service-name=workloadobs\s`,
		`init-catalog --service-name="\$svc"`,
	} {
		if !regexp.MustCompile(re).Match(raw) {
			t.Errorf("bootstrap.sh does not match %q", re)
		}
	}
	if !regexp.MustCompile(`for svc in [a-z ]*\bworkloadobs\b`).Match(raw) {
		t.Error("bootstrap.sh does not import the workloadobs permission catalog")
	}
}
