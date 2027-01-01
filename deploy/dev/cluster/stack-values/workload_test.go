package stackvalues

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// `stack.sh workload` installs only the workload-cluster side of the stack onto a workload-only
// kind cluster (docs/todo/multi-cluster-helm-implementation-todo.md). releases-workload.tsv is its
// manifest: `release chart namespace [feature]`, a subset of releases.tsv in the same order.

const workloadManifestFile = "releases-workload.tsv"

type workloadRelease struct {
	release
	feature string
}

func loadWorkloadReleases(t *testing.T) []workloadRelease {
	t.Helper()
	raw, err := os.ReadFile(workloadManifestFile)
	if err != nil {
		t.Fatalf("read %s: %v", workloadManifestFile, err)
	}
	var out []workloadRelease
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 3 && len(f) != 4 {
			t.Fatalf("%s: want `release chart namespace [feature]`, got %q", workloadManifestFile, line)
		}
		w := workloadRelease{release: release{name: f[0], chart: f[1], namespace: f[2]}}
		if len(f) == 4 {
			w.feature = f[3]
		}
		out = append(out, w)
	}
	if len(out) == 0 {
		t.Fatalf("%s lists no release", workloadManifestFile)
	}
	return out
}

func TestWorkloadReleasesAreASubsetOfTheStackInTheSameOrder(t *testing.T) {
	// Arrange
	full := map[string]int{}
	byName := map[string]release{}
	for i, r := range loadReleases(t) {
		full[r.name] = i
		byName[r.name] = r
	}

	// Act / Assert
	last := -1
	for _, w := range loadWorkloadReleases(t) {
		r, ok := byName[w.name]
		if !ok {
			t.Errorf("%s names %q, which is not in %s", workloadManifestFile, w.name, manifestFile)
			continue
		}
		if r.chart != w.chart || r.namespace != w.namespace {
			t.Errorf("%s: %s is %s/%s here but %s/%s in %s", workloadManifestFile, w.name, w.chart, w.namespace, r.chart, r.namespace, manifestFile)
		}
		if full[w.name] <= last {
			t.Errorf("%s must follow the install order of %s: %q comes too early", workloadManifestFile, manifestFile, w.name)
		}
		last = full[w.name]
	}
}

func TestWorkloadManifestHasNoPlatformOnlyRelease(t *testing.T) {
	// Arrange: Platform-only releases (multi-cluster-helm-implementation-todo.md, release classification).
	platformOnly := []string{
		"postgres", "valkey", "nats", "clickhouse", "hydra", "iam-admin", "iam-authz", "project-admin",
		"storage-admin", "storage-controller", "storage-cell", "zot", "registry-admin", "application-admin",
		"application-webhook", "release-admin", "build-admin", "database-admin", "routing-admin",
		"pubsub-admin", "web-console",
	}
	have := map[string]bool{}
	for _, w := range loadWorkloadReleases(t) {
		have[w.name] = true
	}

	// Act / Assert
	for _, name := range platformOnly {
		if have[name] {
			t.Errorf("%s is Platform-only and must not be installed on a workload cluster", name)
		}
	}
}

func TestWorkloadManifestHasTheClusterReleases(t *testing.T) {
	// Arrange
	have := map[string]bool{}
	for _, w := range loadWorkloadReleases(t) {
		have[w.name] = true
	}

	// Act / Assert: ADR-0097, one release of each per workload cluster.
	for _, name := range []string{
		"paas-crds", "workload-rbac", "traefik", "flagger", "prometheus", "kube-state-metrics",
		"victorialogs", "log-collector", "iam-nodeagent", "orchestrator", "build-controller", "workload-auth", "routing-controller", "function",
	} {
		if !have[name] {
			t.Errorf("%s must be installed on every workload cluster", name)
		}
	}
}

func TestWorkloadManifestInstallsCRDsAndRBACBeforeTheControllers(t *testing.T) {
	// Arrange
	pos := map[string]int{}
	for i, w := range loadWorkloadReleases(t) {
		pos[w.name] = i
	}
	chain := []string{"traefik", "flagger"}
	controllers := []string{"orchestrator", "build-controller", "routing-controller"}

	// Act / Assert: the ingress and rollout stack precede every controller, and so do the CRDs and RBAC
	// (their relative order is free: the manifest installs workload-rbac first).
	for i := 1; i < len(chain); i++ {
		if pos[chain[i-1]] >= pos[chain[i]] {
			t.Errorf("%s must be installed before %s", chain[i-1], chain[i])
		}
	}
	for _, c := range controllers {
		for _, dep := range []string{"paas-crds", "workload-rbac", "flagger"} {
			if pos[dep] >= pos[c] {
				t.Errorf("%s must be installed before %s", dep, c)
			}
		}
	}
}

func TestWorkloadFeatureColumnIsKnown(t *testing.T) {
	// Arrange
	known := map[string]bool{"database": true}

	// Act / Assert
	for _, w := range loadWorkloadReleases(t) {
		if w.feature != "" && !known[w.feature] {
			t.Errorf("%s: unknown feature %q (want database)", w.name, w.feature)
		}
	}
}

func TestWorkloadCommandIsWiredIntoStackSh(t *testing.T) {
	// Arrange
	script := readClusterFile(t, "stack.sh")

	// Act / Assert
	if !regexp.MustCompile(`(?m)^\s*workload\) workload ;;`).MatchString(script) {
		t.Error("stack.sh must dispatch a `workload` command")
	}
	if strings.Count(script, `"$CLUSTER-control-plane"`) != 1 { // only the NODES definition
		t.Error("stack.sh must use the NODES array, not hard-coded node names, so a second cluster works")
	}
}

// A workload-only cluster pulls Application images from the Platform's zot NodePort, so its nodes
// need a hosts.toml and the credential provider (stack.sh) for the very host
// build-controller stamps into image references.
func TestWorkloadNodesCanPullFromThePlatformZot(t *testing.T) {
	// Arrange
	stack := readClusterFile(t, "stack.sh")
	build := readClusterFile(t, "stack-values/clusters/wl2/build-controller.yaml")

	// Act / Assert
	if !strings.Contains(build, "registryHost: minerva-dev-control-plane:30500") {
		t.Fatal("wl2 build-controller registryHost must be the Platform zot NodePort")
	}
	if !strings.Contains(stack, "PLATFORM_ZOT=${DEV_PLATFORM_ZOT:-minerva-dev-control-plane:30500}") ||
		!regexp.MustCompile(`(?m)^\s*wire_platform_registry\n`).MatchString(stack) {
		t.Error("stack.sh workload must write a hosts.toml for the Platform zot on every node")
	}
	if !strings.Contains(stack, `"$HERE/credential-provider.sh" "$CLUSTER"`) {
		t.Error("stack.sh workload must install the registry credential provider on the cluster's nodes")
	}
}

// zot advertises a single token realm and every cluster's kubelets follow it, so with workload
// clusters it must be the token NodePort the Platform exposes, not registry-admin's in-cluster name.
func TestRegistryRealmIsReachableFromWorkloadNodes(t *testing.T) {
	// Arrange
	stack := readClusterFile(t, "stack.sh")
	expose := readClusterFile(t, "platform-expose.yaml")

	// Act / Assert
	if !strings.Contains(expose, "nodePort: 30103") {
		t.Error("platform-expose.yaml must publish registry-admin's token listener on 30103")
	}
	if !strings.Contains(stack, "http://minerva-dev-control-plane:30103/token") ||
		!regexp.MustCompile(`(?m)^\s*write_registry_realm_overlays\n\s*load_images`).MatchString(stack) {
		t.Error("stack.sh up must overlay the zot and registry-admin realm with the token NodePort")
	}
	for _, f := range []string{"zot.yaml", "registry-admin.yaml"} {
		if !strings.Contains(readClusterFile(t, "stack-values/"+f), "172.16.0.0/12") {
			t.Errorf("%s must admit the docker network (kubelets of other clusters) in its NetworkPolicy", f)
		}
	}
}

func TestNodeAddressPoliciesRenderForZotAndRegistryAdmin(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	for _, name := range []string{"zot", "registry-admin"} {
		// Act
		out, err := exec.Command("helm", "template", name, filepath.Join(helmChartsDir, name), "-f", "_global.yaml", "-f", name+".yaml").CombinedOutput()

		// Assert
		if err != nil {
			t.Fatalf("helm template %s: %v\n%s", name, err, out)
		}
		if !strings.Contains(string(out), "cidr: \"172.16.0.0/12\"") {
			t.Errorf("%s: NetworkPolicy has no ipBlock for the docker network", name)
		}
	}
}

// The Environment egress rules deny private ranges, so a workload-only cluster must open the
// Platform's NodePorts for Environment Namespaces (workload-platform-egress.yaml), and the ports
// must be ones platform-expose.yaml actually publishes.
func TestWorkloadClusterOpensEgressToThePlatformNodePorts(t *testing.T) {
	// Arrange
	stack := readClusterFile(t, "stack.sh")
	policy := readClusterFile(t, "workload-platform-egress.yaml")
	expose := readClusterFile(t, "platform-expose.yaml")

	// Act / Assert
	if !strings.Contains(stack, `kubectl apply -f "$HERE/workload-platform-egress.yaml"`) {
		t.Error("stack.sh workload must apply workload-platform-egress.yaml")
	}
	for _, port := range []string{"30833", "30422", "30800", "30500", "30103"} {
		if !strings.Contains(policy, port) || !strings.Contains(expose, "nodePort: "+port) {
			t.Errorf("port %s must be both opened by the egress policy and published by platform-expose.yaml", port)
		}
	}
}

// database-backup-credentials in a workload cluster has its own Hydra client, registered in the
// service group `database` with no service name, so the backup bucket (named after the group,
// ADR-0092) stays one for every cluster and audit tells the clusters apart.
func TestWorkloadDatabaseBackupCredentialsHasItsOwnClusterClient(t *testing.T) {
	// Arrange
	bootstrap := readClusterFile(t, "bootstrap.sh")
	stack := readClusterFile(t, "stack.sh")

	// Act / Assert
	for _, want := range []string{
		`bootstrap_workload_sa "$wl" "database-backup-credentials-${wl#minerva-dev-}"`,
		`register --service-account="$SA_ID" --service-group=database`,
	} {
		if !strings.Contains(bootstrap, want) {
			t.Errorf("bootstrap.sh: missing %s", want)
		}
	}
	if strings.Contains(bootstrap, `"database:database-admin-hydra-client:database-backup-credentials"`) {
		t.Error("bootstrap.sh still copies the Platform's database-admin client into workload clusters")
	}
	if !strings.Contains(stack, `"$OVERLAYS/clusters/$CLUSTER_ID/$name"/*.yaml`) {
		t.Error("stack.sh must layer the workload cluster's own client id overlays after the shared ones")
	}
}

func TestWorkloadBuildControllerHasItsOwnClusterClient(t *testing.T) {
	// Arrange
	bootstrap := readClusterFile(t, "bootstrap.sh")

	// Act / Assert
	for _, want := range []string{
		`bootstrap_workload_sa "$wl" "build-controller-${wl#minerva-dev-}"`,
		// The name is how Application Service tells the cluster apart (DES-02, IMP-09).
		`--service-name="build-${wl#minerva-dev-}" --service-group=build`,
		`config.registryToken.clientID=$client_id`,
	} {
		if !strings.Contains(bootstrap, want) {
			t.Errorf("bootstrap.sh: missing %s", want)
		}
	}
	if strings.Contains(bootstrap, "share_secrets_with_workload_clusters") {
		t.Error("bootstrap.sh still copies the Platform's build client into workload clusters")
	}
	values := readClusterFile(t, "stack-values/clusters/wl2/build-controller.yaml")
	if strings.Contains(values, "sourceService") {
		t.Error("wl2's build-controller must keep the chart's default notification source")
	}
}

// On a workload cluster the function release is the trigger dispatcher alone (ADR-0110): it reaches
// the Platform's PubSub API and Hydra on NodePorts, and its ServiceAccount is workload-rbac's there
// (serviceAccounts.create), so the chart must not create it again.
func TestWorkloadClusterInstallsTheTriggerDispatcherOnly(t *testing.T) {
	// Arrange
	overlay := readClusterFile(t, "stack-values/clusters/wl2/function.yaml")
	expose := readClusterFile(t, "platform-expose.yaml")
	script := readClusterFile(t, "stack.sh")

	// Act
	out, err := exec.Command("helm", "template", "function", "../../../helm/function", "-n", "function",
		"-f", "function.yaml", "-f", "clusters/wl2/function.yaml").CombinedOutput()

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	rendered := string(out)
	if strings.Contains(rendered, "function-admin") {
		t.Error("function-admin is rendered on a workload cluster")
	}
	if strings.Contains(rendered, "kind: ServiceAccount") {
		t.Error("workload-rbac already creates the dispatcher's ServiceAccount on wl2")
	}
	for _, want := range []string{"minerva-dev-control-plane:30802", "http://minerva-dev-control-plane:30444/oauth2/token"} {
		if !strings.Contains(overlay, want) || !strings.Contains(rendered, want) {
			t.Errorf("the dispatcher is not pointed at %s", want)
		}
	}
	for _, port := range []string{"nodePort: 30802", "nodePort: 30444"} {
		if !strings.Contains(expose, port) {
			t.Errorf("platform-expose.yaml publishes no %s", port)
		}
	}
	// Until bootstrap.sh stores the cluster's own client, the Pod needs a Secret to start.
	if !regexp.MustCompile(`(?m)^workload\(\) \{(?:\n.*)*?\n  ensure_secret_if_absent function function-trigger-dispatcher-hydra-client `).MatchString(script) {
		t.Error("stack.sh workload must create the placeholder Secret function/function-trigger-dispatcher-hydra-client")
	}
}

// A workload-only cluster has no project-admin, so the capacity rules would raise "no capacity
// metrics" there for good, and its alerts must say which cluster they come from (ADR-0146).
func TestWorkloadClusterPrometheusNamesItselfAndLeavesTheCapacityRulesOut(t *testing.T) {
	raw, err := os.ReadFile("clusters/wl2/prometheus.yaml")
	if err != nil {
		t.Fatalf("read the wl2 prometheus values: %v", err)
	}

	for _, want := range []string{"clusterID: wl2", "platformAlerts:\n  enabled: false"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("clusters/wl2/prometheus.yaml has no %q:\n%s", want, raw)
		}
	}
}
