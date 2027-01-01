package stackvalues

// Invariants of the Metering Service release (metering-admin;
// docs/todo/kind-stack-metering-implementation-todo.md). Same role as database_test.go:
// the cross-chart wiring that a rendering test cannot see.
//
// metering-admin keeps its hourly rows in Postgres (db/metering), not ClickHouse;
// ClickHouse in this stack belongs to the Audit Log Service.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// meteringSources are the usage sources metering-admin collects from, and the release
// that serves each one's UsageSourceService.
var meteringSources = map[string]string{
	"workloadobs": "workloadobs-admin",
	"build":       "build-admin",
	"registry":    "registry-admin",
	"storage":     "storage-controller",
	"database":    "database-admin",
	"application": "application-admin",
}

func TestMeteringReleaseIsListedInItsNamespace(t *testing.T) {
	r, _ := execRelease(t, "metering-admin")
	if r.chart != "metering-admin" || r.namespace != "metering" {
		t.Errorf("metering-admin: chart %q namespace %q, want chart metering-admin namespace metering", r.chart, r.namespace)
	}
}

func TestMeteringInstallOrder(t *testing.T) {
	pos := map[string]int{}
	for i, r := range loadReleases(t) {
		pos[r.name] = i
	}
	before := [][2]string{
		{"postgres", "metering-admin"},      // db/metering and its migration Job
		{"hydra", "metering-admin"},         // client credentials
		{"project-admin", "metering-admin"}, // resolves a Project's Organization
		{"prometheus", "metering-admin"},    // the snapshot sources read it
		{"traefik", "metering-admin"},       // every source and platform RPC goes through it
		{"audit-writer", "metering-admin"},
		{"metering-admin", "web-console"},
	}
	for _, rel := range meteringSources {
		before = append(before, [2]string{rel, "metering-admin"})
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

// Each source address is Traefik's internal entryPoint under the source's own Host
// (usage-source-routers.yml routes by Host because every source serves the same procedure
// paths); a raw Service address would be refused by the source's trusted-caller check.
func TestMeteringSourcesUseTheInternalEntryPointHosts(t *testing.T) {
	_, v := execRelease(t, "metering-admin")
	routers, err := os.ReadFile(filepath.Join(helmChartsDir, "traefik", "dynamic", "usage-source-routers.yml"))
	if err != nil {
		t.Fatal(err)
	}
	const internalPort = "8001" // traefik-internal's port, as the other admin services dial it
	for source := range meteringSources {
		addr := lookup(v, "sources."+source)
		if addr == "" {
			t.Errorf("metering-admin sources.%s is empty: its meters would not be collected", source)
			continue
		}
		host, port, ok := strings.Cut(addr, ":")
		if !ok || port != internalPort {
			t.Errorf("sources.%s = %q, want <host>:%s (Traefik's internal entryPoint)", source, addr, internalPort)
		}
		if !strings.Contains(string(routers), "Host(`"+host+"`)") {
			t.Errorf("sources.%s host %q has no router in usage-source-routers.yml", source, host)
		}
	}
}

// The Hosts above are only names: something must resolve them to the Traefik pods
// (the way <name>-operator does for operatorServices).
func TestMeteringUsageSourceHostsResolveToTraefik(t *testing.T) {
	routers, err := os.ReadFile(filepath.Join(helmChartsDir, "traefik", "dynamic", "usage-source-routers.yml"))
	if err != nil {
		t.Fatal(err)
	}
	values, err := os.ReadFile(filepath.Join(helmChartsDir, "traefik", "values.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	hosts := regexp.MustCompile("Host\\(`([a-z]+)-usage\\.traefik\\.svc\\.cluster\\.local`\\)").FindAllStringSubmatch(string(routers), -1)
	if len(hosts) == 0 {
		t.Fatal("usage-source-routers.yml has no Host rule")
	}
	for _, m := range hosts {
		if !regexp.MustCompile(`(?m)^usageSources:(?:\n\s+- .*)*\n\s+- ` + m[1] + `\s*$`).Match(values) {
			t.Errorf("traefik values usageSources does not list %q, so %s-usage.traefik.svc.cluster.local does not resolve", m[1], m[1])
		}
	}
}

// IAM pulls the permission catalog and the Operator surface through "<name>-operator".
func TestMeteringOperatorEndpointIsRoutable(t *testing.T) {
	values, err := os.ReadFile(filepath.Join(helmChartsDir, "traefik", "values.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^\s+- metering\s*$`).Match(values) {
		t.Error("traefik operatorServices does not list metering")
	}
	routers, err := os.ReadFile(filepath.Join(helmChartsDir, "traefik", "dynamic", "service-operator-routers.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(routers), "metering-operator.traefik.svc.cluster.local") {
		t.Error("service-operator-routers.yml has no Host router for metering-operator")
	}
}

// metering-admin's Hydra client is the ServiceAccount bootstrap.sh registers as the trusted
// system service `metering` (the only caller the usage sources admit), with an
// operator endpoint IAM can reach.
func TestMeteringHydraClientIsRegisteredAsTheMeteringService(t *testing.T) {
	_, v := execRelease(t, "metering-admin")
	name := lookup(v, "hydra.clientSecretRef.name")
	raw, err := os.ReadFile("../bootstrap.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	if name == "" || !strings.Contains(script, "metering-admin:metering:"+name) {
		t.Errorf("bootstrap.sh does not write the Secret metering/%s for metering-admin", name)
	}
	if !strings.Contains(script, "--service-name=metering ") || !strings.Contains(script, `--operator-endpoint="metering-$OPERATOR_HOST_SUFFIX"`) {
		t.Error("bootstrap.sh does not register the trusted system service `metering` with its operator endpoint")
	}
	if !regexp.MustCompile(`for svc in [^;\n]*\bmetering\b`).MatchString(script) {
		t.Error("bootstrap.sh does not pull metering's permission catalog into IAM")
	}
	if got := lookup(v, "audit.sourceService"); got != "metering" {
		t.Errorf("audit.sourceService = %q, want metering (audit-writer compares it with the registered service_name)", got)
	}
}

// Postgres and Traefik's internal entryPoint admit only the namespaces they list.
func TestMeteringNamespaceIsAdmittedByPostgresAndTraefik(t *testing.T) {
	for _, c := range []struct{ release, key string }{
		{"postgres", "networkPolicy.clientFrom"},
		{"traefik", "networkPolicy.internalFrom"},
	} {
		_, v := execRelease(t, c.release)
		list, _ := lookupAny(v, c.key).([]any)
		found := false
		for _, e := range list {
			if strings.Contains(fmt.Sprint(e), "metering") {
				found = true
			}
		}
		if !found {
			t.Errorf("%s %s does not admit the metering namespace", c.release, c.key)
		}
	}
}

func TestMeteringMigrationReadsItsOwnDatabaseSecret(t *testing.T) {
	_, v := execRelease(t, "metering-admin")
	if got := lookup(v, "database.urlSecretRef.name"); got != "metering-database" {
		t.Errorf("database.urlSecretRef.name = %q, want metering-database", got)
	}
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `ensure_secret metering metering-database "url=$(pg_dsn metering)"`) {
		t.Error("stack.sh does not create metering/metering-database from the generated metering role")
	}
}

func TestMeteringImageIsBuilt(t *testing.T) {
	raw, err := os.ReadFile("../../../../mk/image.mk")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^IMAGE_SERVICES :=.*\bmetering-admin\b`).Match(raw) {
		t.Error("mk/image.mk IMAGE_SERVICES does not include metering-admin, so stack.sh cannot build its image")
	}
}

// metering-admin's /metrics is scraped by Pod annotation on the tenant HTTP port, not at a fixed
// Service address: a stack that does not install it then has no target to sit at up == 0.
func TestMeteringIsScrapedByPodAnnotationOnItsHTTPPort(t *testing.T) {
	deployment, err := os.ReadFile(filepath.Join(helmChartsDir, "metering-admin", "templates", "deployment.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`paas.dev/scrape: "true"`, `paas.dev/scrape-port: "{{ .Values.service.httpPort }}"`} {
		if !strings.Contains(string(deployment), want) {
			t.Errorf("the metering-admin Deployment lacks %s", want)
		}
	}
	prom, err := os.ReadFile(filepath.Join(helmChartsDir, "prometheus", "values.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(prom), "job: metering-admin") {
		t.Error("the Prometheus chart still has a static metering-admin target")
	}
}
