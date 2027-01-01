package values

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/deploy/helmfile"
)

const (
	managementLB = "198.51.100.10/32"
	tenantLB     = "198.51.100.20/32"
	backupURL    = "https://s3.backup.test"
	examples     = "../../../examples/platform"
)

// renderCombined writes the values of one cluster that is Platform and workloads together.
func renderCombined(t *testing.T) string {
	t.Helper()
	return renderCombinedWith(t, "")
}

// renderCombinedWith is renderCombined with MINERVA_TRACING set to tracing.
func renderCombinedWith(t *testing.T, tracing string) string {
	t.Helper()
	out := t.TempDir()
	renderCombinedInto(t, out, tracing)
	return out
}

func renderCombinedInto(t *testing.T, out, tracing string) {
	t.Helper()
	openInputs(t)
	for _, pattern := range []string{"../wire/combined.sh", examples + "/*.yaml"} {
		files, err := filepath.Glob(pattern)
		if err != nil || len(files) == 0 {
			t.Fatalf("no input matches %s (%v)", pattern, err)
		}
		for _, f := range files {
			if _, err := os.ReadFile(f); err != nil {
				t.Fatal(err)
			}
		}
	}
	script := `set -euo pipefail
. ../wire/lib.sh
. ../wire/combined.sh
export MC_LB_MANAGEMENT=` + managementLB + ` MC_LB_TENANT=` + tenantLB + ` MC_BACKUP_ENDPOINT=` + backupURL + ` MC_BACKUP_REGION=ap-northeast-1
export MC_NODE_PUBLIC_IPS="203.0.113.1 203.0.113.2 203.0.113.3" MINERVA_TRACING=` + tracing + `
mc_render_combined "$1" ` + testDomain + ` ` + testRegistry + ` ` + testTag + ` arm64`
	if msg, err := exec.Command("bash", "-c", script, "bash", out).CombinedOutput(); err != nil {
		t.Fatalf("render the values: %v\n%s", err, msg)
	}
}

func combinedTemplate(t *testing.T, layers string, r helmfile.Release) string {
	t.Helper()
	args := []string{"template", r.Name, filepath.Join("../../../helm", r.Chart), "-n", r.Namespace}
	for _, name := range []string{"_global", r.Name} {
		for _, dir := range []string{"base", "shared", "platform/generated", "platform/values"} {
			file := filepath.Join(layers, dir, name+".yaml")
			if _, err := os.Stat(file); err == nil {
				args = append(args, "-f", file)
			}
		}
	}
	out, err := exec.Command("helm", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template %s: %v\n%s", r.Name, err, out)
	}
	return string(out)
}

type manifest struct {
	Kind     string
	Metadata struct{ Name string }
	Spec     map[string]any
	Data     map[string]string
}

func manifestsOf(t *testing.T, rendered string) []manifest {
	t.Helper()
	var all []manifest
	for dec := yaml.NewDecoder(strings.NewReader(rendered)); ; {
		var m manifest
		if err := dec.Decode(&m); err != nil {
			if err.Error() != "EOF" {
				t.Fatal(err)
			}
			return all
		}
		all = append(all, m)
	}
}

func combinedRelease(t *testing.T, name string) helmfile.Release {
	t.Helper()
	all := releasesOf(t, "releases.tsv")
	i := slices.IndexFunc(all, func(r helmfile.Release) bool { return r.Name == name })
	if i < 0 {
		t.Fatalf("no release %s", name)
	}
	return all[i]
}

// What runs once although the cluster has three nodes, and why losing its node is acceptable: it
// starts on another one. A workload that is not here must run at least twice.
var singletons = map[string]string{
	"function-trigger-dispatcher": "two would deliver each message twice",
	"valkey":                      "a cache; a second one would be a second, cold cache",
	"zot":                         "its state is in S3; more replicas shard, not replicate",
	"alertmanager-bridge":         "Alertmanager retries",
	"flagger":                     "a controller; traffic keeps its last weights",
	"kube-state-metrics":          "metrics of the moment",
	"prometheus":                  "one volume",
	"alertmanager":                "one volume",
	"victorialogs":                "one volume",
	"jaeger":                      "one volume",
	"database-backup-credentials": "renews long before the credentials expire",
	"k8s-oidc-proxy":              "serves public keys that are cached",
}

var tracingAddress = regexp.MustCompile(`(otel-collector|jaeger)[.\w-]*:\d+`)

func TestCombinedLayoutRendersEveryReleaseForProduction(t *testing.T) {
	layers := renderCombined(t)
	storageClass := regexp.MustCompile(`storageClass(?:Name)?: "?([a-zA-Z0-9_-]+)"?\s`)
	for _, r := range releasesOf(t, "releases.tsv") {
		t.Run(r.Name, func(t *testing.T) {
			t.Parallel()
			// Act
			out := combinedTemplate(t, layers, r)

			// Assert
			if r.Name != "jaeger" && r.Name != "otel-collector" {
				for line := range strings.Lines(out) {
					// Traefik's way in for workload clusters, which present a client certificate: it only
					// connects when one of them sends something.
					entrance := r.Name == "traefik" && strings.Contains(line, `url: "h2c://`)
					if l := strings.TrimSpace(line); !entrance && !strings.HasPrefix(l, "#") && tracingAddress.MatchString(l) {
						t.Errorf("points at a release that is not installed without tracing: %s", l)
					}
				}
			}
			// The servers' own mesh is plain NATS; WireGuard encrypts it between nodes.
			checked := regexp.MustCompile(`nats://nats-tenant-\d+\.nats-tenant-headless\S+:6222`).ReplaceAllString(out, "")
			for what, pattern := range kindOnly {
				for line := range strings.Lines(checked) {
					if trimmed := strings.TrimSpace(line); !strings.HasPrefix(trimmed, "#") && pattern.MatchString(line) {
						t.Errorf("%s survived: %s", what, trimmed)
						break
					}
				}
			}
			if strings.Contains(out, "REPLACE_ME") || strings.Contains(out, "backup.mc.example.com") {
				t.Error("a placeholder of the examples survived")
			}
			for _, m := range storageClass.FindAllStringSubmatch(out, -1) {
				if m[1] != "local-path" && m[1] != "longhorn" {
					t.Errorf("StorageClass %s", m[1])
				}
			}
			for _, m := range manifestsOf(t, out) {
				if m.Kind != "Deployment" && m.Kind != "StatefulSet" {
					continue
				}
				replicas, set := m.Spec["replicas"]
				if !set && strings.Contains(out, "kind: HorizontalPodAutoscaler") {
					continue
				}
				if n, _ := replicas.(int); n < 2 && singletons[m.Metadata.Name] == "" && singletons[r.Name] == "" {
					t.Errorf("%s %s runs %v times; one node's failure stops it", m.Kind, m.Metadata.Name, replicas)
				}
			}
		})
	}
}

// Tenant Pods and the web entryPoint share this cluster: whoever is trusted here chooses the client
// address the rate limits count.
func TestCombinedTraefikTrustsOnlyTheLoadBalancers(t *testing.T) {
	out := combinedTemplate(t, renderCombined(t), combinedRelease(t, "traefik"))

	for _, want := range []string{
		"--entryPoints.web.forwardedHeaders.trustedIPs=" + managementLB,
		"--entryPoints.apps.proxyProtocol.trustedIPs=" + tenantLB,
		"--entryPoints.appshttp.proxyProtocol.trustedIPs=" + tenantLB,
	} {
		if !strings.Contains(strings.ToLower(out), strings.ToLower(want)+"\n") {
			t.Errorf("Traefik lacks %s", want)
		}
	}
	for line := range strings.Lines(strings.ToLower(out)) {
		if strings.Contains(line, "--entrypoints.") && strings.Contains(line, "insecure=true") || strings.Contains(line, "trustedips=") && strings.Contains(line, "=10.") {
			t.Errorf("Traefik trusts more than the load balancers: %s", strings.TrimSpace(line))
		}
	}
	var ports []int
	for _, m := range manifestsOf(t, out) {
		if m.Kind == "Service" && m.Spec["type"] == "LoadBalancer" {
			t.Errorf("Service %s waits for a load balancer k3s does not make", m.Metadata.Name)
		}
		if m.Kind != "Deployment" {
			continue
		}
		pod := m.Spec["template"].(map[string]any)["spec"].(map[string]any)
		for _, p := range pod["containers"].([]any)[0].(map[string]any)["ports"].([]any) {
			if h, ok := p.(map[string]any)["hostPort"].(int); ok {
				ports = append(ports, h)
			}
		}
	}
	slices.Sort(ports)
	// Not 8001 (the Operators' API), 8002 (workload clusters) or 4222: nothing outside needs them.
	if !slices.Equal(ports, []int{80, 443, 8000}) {
		t.Errorf("the nodes open %v", ports)
	}
	if !strings.Contains(out, "apps-wildcard-tls") {
		t.Error("tenant applications have no wildcard certificate")
	}
}

func TestCombinedTenantsReachNeitherTheClusterNorItsNodes(t *testing.T) {
	layers := renderCombined(t)
	var values struct {
		Config struct {
			EgressDenyCIDRs  []string `yaml:"egressDenyCIDRs"`
			EgressPortLimits []struct {
				CIDR  string
				Ports []int
			} `yaml:"egressPortLimits"`
			AppsBaseDomain string `yaml:"appsBaseDomain"`
		}
		Database struct {
			RequireAntiAffinity bool `yaml:"requireAntiAffinity"`
		}
	}
	raw, err := os.ReadFile(filepath.Join(layers, "platform/values/orchestrator.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(raw, &values); err != nil {
		t.Fatal(err)
	}

	// 10.0.0.0/8 holds k3s' Pod and Service ranges; the last is the cloud metadata service.
	for _, cidr := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16"} {
		if !slices.Contains(values.Config.EgressDenyCIDRs, cidr) {
			t.Errorf("tenants reach %s", cidr)
		}
	}
	if len(values.Config.EgressPortLimits) != 3 {
		t.Errorf("node addresses with limited ports: %v", values.Config.EgressPortLimits)
	}
	for _, l := range values.Config.EgressPortLimits {
		if !slices.Equal(l.Ports, []int{80, 443}) {
			t.Errorf("tenants reach %v on %s", l.Ports, l.CIDR)
		}
	}
	if !values.Database.RequireAntiAffinity {
		t.Error("an HA Database may put its instances on one node")
	}
	if values.Config.AppsBaseDomain != "apps."+testDomain {
		t.Errorf("appsBaseDomain %s", values.Config.AppsBaseDomain)
	}
}

func TestCombinedLayoutTurnsOnWhatTheSplitPlatformLeavesToItsWorkloadClusters(t *testing.T) {
	layers := renderCombined(t)

	if out := combinedTemplate(t, layers, combinedRelease(t, "function")); !strings.Contains(out, "name: function-trigger-dispatcher") || !strings.Contains(out, "name: function-admin") {
		t.Error("function: want both function-admin and the trigger dispatcher")
	}
	nats := combinedTemplate(t, layers, combinedRelease(t, "nats-tenant"))
	for _, client := range []string{"paas.dev/project-id", "function-trigger-dispatcher"} {
		if !strings.Contains(nats, client) {
			t.Errorf("nats-tenant does not admit %s, which connects to it directly here", client)
		}
	}
	project := combinedTemplate(t, layers, combinedRelease(t, "project-admin"))
	if strings.Contains(project, "DEFAULT_CLUSTER_UNUSED") {
		t.Error("project-admin takes no Projects on the only cluster")
	}
	if !strings.Contains(project, "arm64") {
		t.Error("project-admin has the wrong architecture for the default cluster")
	}
}

func TestCombinedStoresUseTheStorageClassOfTheirKind(t *testing.T) {
	layers := renderCombined(t)
	// A store with its own replicas stays on the node's disk; one with a single copy needs a volume
	// that outlives its node.
	for release, class := range map[string]string{
		"postgres": "local-path", "nats": "local-path", "nats-tenant": "local-path", "clickhouse": "local-path",
		"prometheus": "longhorn", "victorialogs": "longhorn", "jaeger": "longhorn",
	} {
		out := combinedTemplate(t, layers, combinedRelease(t, release))
		found := regexp.MustCompile(`storageClass(?:Name)?: "?([a-z-]+)"?\s`).FindAllStringSubmatch(out, -1)
		if len(found) == 0 {
			t.Errorf("%s names no StorageClass", release)
		}
		for _, f := range found {
			if f[1] != class {
				t.Errorf("%s is on %s, want %s", release, f[1], class)
			}
		}
	}
}

// Without the Collector nobody listens at the address, and every exporter would retry and log errors forever.
func TestCombinedServicesExportTracesOnlyWhenTracingIsOn(t *testing.T) {
	for _, tc := range []struct {
		tracing string
		want    bool
	}{{"", false}, {"1", true}} {
		t.Run("MINERVA_TRACING="+tc.tracing, func(t *testing.T) {
			// Arrange
			layers := renderCombinedWith(t, tc.tracing)

			for _, r := range []struct{ release, exports string }{
				{"iam-admin", "OTEL_EXPORTER_OTLP_ENDPOINT"}, {"function", "OTEL_EXPORTER_OTLP_ENDPOINT"}, {"traefik", "--tracing.otlp"},
			} {
				// Act
				out := combinedTemplate(t, layers, combinedRelease(t, r.release))

				// Assert
				if got := strings.Contains(out, r.exports); got != tc.want {
					t.Errorf("%s has %s: %v, want %v", r.release, r.exports, got, tc.want)
				}
			}
		})
	}
}

// `wire.sh values` renders over what the last run left, which also holds lines the operator added.
func TestCombinedTracingCanBeSwitchedOffAndOnAgainInTheSameDirectory(t *testing.T) {
	// Arrange
	layers := t.TempDir()
	file := filepath.Join(layers, "platform/values/iam-nodeagent.yaml")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("image: {tag: patched}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, step := range []struct {
		tracing string
		lines   int
	}{{"1", 1}, {"1", 1}, {"", 0}, {"1", 1}} {
		// Act
		renderCombinedInto(t, layers, step.tracing)

		// Assert
		for _, release := range []string{"iam-admin", "function", "project-admin"} {
			raw, err := os.ReadFile(filepath.Join(layers, "platform/values", release+".yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Count(string(raw), "otlpEndpoint:"); got != step.lines {
				t.Errorf("MINERVA_TRACING=%q: %s has %d otlpEndpoint lines, want %d", step.tracing, release, got, step.lines)
			}
		}
		if raw, _ := os.ReadFile(file); !strings.Contains(string(raw), "tag: patched") {
			t.Errorf("MINERVA_TRACING=%q: the operator's own line is gone:\n%s", step.tracing, raw)
		}
	}
}

// Longhorn enforces a volume's size, and the dev stack's 1 and 2 GiB filled up within hours.
func TestCombinedMonitoringVolumesAreNotTheDevStacks(t *testing.T) {
	layers := renderCombined(t)
	for release, size := range map[string]string{"prometheus": "50Gi", "victorialogs": "20Gi", "jaeger": "10Gi"} {
		out := combinedTemplate(t, layers, combinedRelease(t, release))
		if !regexp.MustCompile(`storage: "?` + size + `"?\s`).MatchString(out) {
			t.Errorf("%s does not ask for %s", release, size)
		}
	}
}

func TestCombinedPrometheusWatchesEveryBackup(t *testing.T) {
	out := combinedTemplate(t, renderCombined(t), combinedRelease(t, "prometheus"))
	for _, job := range []string{"etcd-snapshot", "backup-replicator"} {
		if !strings.Contains(out, job) {
			t.Errorf("no alert watches %s", job)
		}
	}
}

func TestCombinedSeaweedFSValuesAreTheProductionExamples(t *testing.T) {
	layers := renderCombined(t)
	for file, chart := range map[string]string{"seaweedfs.yaml": "seaweedfs", "seaweedfs-meta.yaml": "postgres"} {
		path := filepath.Join(layers, "platform", file)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if regexp.MustCompile(`REPLACE_ME|minerva\.example`).Match(raw) {
			t.Errorf("%s keeps a placeholder", file)
		}
		out, err := exec.Command("helm", "template", "r", "../../../helm/"+chart, "-n", "paas-storage", "-f", path).CombinedOutput()
		if err != nil {
			t.Errorf("%s: %v\n%s", file, err, out)
		}
		// All of these keep their own replicas. A claim without a class would get the default one, Longhorn.
		claims := strings.Count(string(out), "accessModes:")
		if chart == "seaweedfs" && (claims == 0 || strings.Count(string(out), `storageClassName: "local-path"`) != claims) {
			t.Errorf("%s: not every one of the %d claims is on local-path", file, claims)
		}
	}
}

func TestCombinedRenderRefusesTrustingMoreThanALoadBalancer(t *testing.T) {
	for name, lb := range map[string]string{
		"nothing": "", "everyone": "0.0.0.0/0", "the Pod range": "10.42.0.0/16", "a Pod": "10.42.1.7/32",
		"a range holding the Pods": "10.0.0.0/8", "a node": "203.0.113.2/32", "a range holding a node": "203.0.113.0/24",
		"not an address": "lb.example.com",
	} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command("bash", "-c", `set -euo pipefail; . ../wire/lib.sh; . ../wire/combined.sh; mc_check_load_balancers "$1" "203.0.113.1 203.0.113.2"`, "bash", lb)
			if out, err := cmd.CombinedOutput(); err == nil {
				t.Errorf("accepted %q\n%s", lb, out)
			}
		})
	}
}

func TestCombinedPostgresBackupsAreSignedForTheBucketsRegion(t *testing.T) {
	layers := renderCombined(t)
	for _, file := range []string{"platform/generated/postgres.yaml", "platform/seaweedfs-meta.yaml"} {
		raw, err := os.ReadFile(filepath.Join(layers, file))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `region: "ap-northeast-1"`) {
			t.Errorf("%s does not name the region", file)
		}
	}
}

// Pod traffic to a node leaves with a node's address, so trusting the nodes' private network would let a
// tenant choose the address it is counted by.
func TestCombinedRenderRefusesTrustingTheNodesPrivateNetwork(t *testing.T) {
	for _, which := range []string{"MC_LB_MANAGEMENT", "MC_LB_TENANT"} {
		t.Run(which, func(t *testing.T) {
			script := `set -euo pipefail; . ../wire/lib.sh; . ../wire/combined.sh
export MC_LB_MANAGEMENT=10.0.0.9/32 MC_LB_TENANT=10.0.0.10/32 MC_BACKUP_ENDPOINT=` + backupURL + `
export MC_NODE_PUBLIC_IPS=203.0.113.1 MC_NODE_PRIVATE_IPS="10.0.0.3 10.0.0.4 10.0.0.5"
export ` + which + `=10.0.0.0/24
mc_render_combined "$1" ` + testDomain + ` ` + testRegistry + ` ` + testTag + ` amd64`
			out, err := exec.Command("bash", "-c", script, "bash", t.TempDir()).CombinedOutput()
			if err == nil || !strings.Contains(string(out), "10.0.0.3") {
				t.Errorf("rendered, or refused for another reason: %v\n%s", err, out)
			}
		})
	}
}

// The dev stack copies its self-signed CA into a Secret for function-admin. Here the certificate is
// publicly trusted and nothing makes that Secret, so a Pod that mounts it never starts.
func TestCombinedFunctionAdminTrustsTheSystemRoots(t *testing.T) {
	out := combinedTemplate(t, renderCombined(t), combinedRelease(t, "function"))
	if strings.Contains(out, "function-invoke-ca") {
		t.Error("function-admin mounts the dev stack's CA Secret")
	}
	if !strings.Contains(out, "traefik.traefik.svc.cluster.local:443") {
		t.Error("function-admin has no address to invoke Functions at")
	}
}

// Tenants reach S3 through the Pods behind the seaweedfs-s3 Service. With the gateway apart from the
// filer the dev stack's label admits nothing, and every tenant Database's backup hangs.
func TestCombinedTenantsMayReachThePodsThatServeS3(t *testing.T) {
	layers := renderCombined(t)
	out, err := exec.Command("helm", "template", "seaweedfs", "../../../helm/seaweedfs", "-n", "paas-storage",
		"-f", filepath.Join(layers, "platform", "seaweedfs.yaml")).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var want string
	for _, m := range manifestsOf(t, string(out)) {
		if m.Kind == "Service" && m.Metadata.Name == "seaweedfs-s3" {
			want, _ = m.Spec["selector"].(map[string]any)["app.kubernetes.io/name"].(string)
		}
	}
	if want == "" {
		t.Fatal("no selector on the seaweedfs-s3 Service")
	}
	orchestrator := combinedTemplate(t, layers, combinedRelease(t, "orchestrator"))
	if !regexp.MustCompile(`app\.kubernetes\.io/name["=:\\ ]+` + want).MatchString(orchestrator) {
		t.Errorf("the orchestrator does not admit %s:\n%s", want, regexp.MustCompile(`(?m)^.*STORAGE_POD.*\n.*$`).FindString(orchestrator))
	}
}

// Without the operator nobody promotes a standby: with its one Pod and a primary on the same node,
// that node's failure stopped the Platform until the Pod had started elsewhere.
func TestCombinedDatabaseOperatorSurvivesANode(t *testing.T) {
	layers := renderCombined(t)
	for _, name := range []string{"cloudnative-pg", "plugin-barman-cloud"} {
		found := false
		for _, m := range manifestsOf(t, combinedTemplate(t, layers, combinedRelease(t, name))) {
			if m.Kind != "Deployment" {
				continue
			}
			found = true
			raw, err := yaml.Marshal(m.Spec)
			if err != nil {
				t.Fatal(err)
			}
			if m.Spec["replicas"] != 2 || !strings.Contains(string(raw), "podAntiAffinity") || !strings.Contains(string(raw), "--leader-elect") {
				t.Errorf("%s %s: want 2 leader-elected replicas on different nodes", name, m.Metadata.Name)
			}
		}
		if !found {
			t.Errorf("%s has no Deployment", name)
		}
	}
}
