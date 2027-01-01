package stackvalues

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// kube-clusters.tsv lists the Platform services that reach the workload clusters; kube-clusters.sh
// mints their tokens and wires kubeClusters (docs/todo/multi-cluster-helm-implementation-todo.md).

type kubeClusterRow struct{ release, namespace, serviceAccount string }

func loadKubeClusterRows(t *testing.T) []kubeClusterRow {
	t.Helper()
	raw, err := os.ReadFile("kube-clusters.tsv")
	if err != nil {
		t.Fatalf("read kube-clusters.tsv: %v", err)
	}
	var out []kubeClusterRow
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 3 {
			t.Fatalf("kube-clusters.tsv: want `release namespace serviceaccount`, got %q", line)
		}
		out = append(out, kubeClusterRow{f[0], f[1], f[2]})
	}
	if len(out) == 0 {
		t.Fatal("kube-clusters.tsv lists no release")
	}
	return out
}

func TestKubeClusterRowsMatchTheStackAndTheCharts(t *testing.T) {
	// Arrange
	byName := map[string]release{}
	for _, r := range loadReleases(t) {
		byName[r.name] = r
	}
	rbac := ""
	templates, _ := filepath.Glob("../../../helm/workload-rbac/templates/*.yaml")
	for _, f := range templates {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		rbac += string(b)
	}

	for _, row := range loadKubeClusterRows(t) {
		// Act
		r, ok := byName[row.release]
		values, err := os.ReadFile(filepath.Join("..", "..", "..", "helm", r.chart, "values.yaml"))

		// Assert
		if !ok {
			t.Errorf("%s is not in %s", row.release, manifestFile)
			continue
		}
		if r.namespace != row.namespace {
			t.Errorf("%s runs in %s, kube-clusters.tsv says %s", row.release, r.namespace, row.namespace)
		}
		if err != nil || !strings.Contains(string(values), "\nkubeClusters:") {
			t.Errorf("chart %s has no kubeClusters value to set", r.chart)
		}
		if !strings.Contains(rbac, "name: "+row.serviceAccount+"\n") {
			t.Errorf("workload-rbac defines no ServiceAccount %s", row.serviceAccount)
		}
	}
}

func TestWorkloadOnlyClusterBindsThePlatformServicesAsOidcUsers(t *testing.T) {
	// Arrange
	b, err := os.ReadFile("clusters/wl2/workload-rbac.yaml")
	if err != nil {
		t.Fatal(err)
	}

	// Act / Assert: the Platform's token is trusted by the apiserver, so the rights go to a User.
	if !strings.Contains(string(b), "mode: oidcUser") {
		t.Error("clusters/wl2/workload-rbac.yaml must set platformIdentity.mode: oidcUser")
	}
	if !strings.Contains(string(b), "create: true") {
		t.Error("clusters/wl2/workload-rbac.yaml must set serviceAccounts.create: true (the JWKS proxy's token)")
	}
}

func TestKubeClustersStepIsWiredIntoUp(t *testing.T) {
	// Arrange
	script := readClusterFile(t, "stack.sh")
	up := script[strings.Index(script, "\nup() {"):]
	up = up[:strings.Index(up, "\n}")]

	// Act / Assert
	if !strings.Contains(up, "write_kube_clusters_overlays") {
		t.Error("up() must write the kube-clusters overlays before installing the releases")
	}
	script2 := readClusterFile(t, "kube-clusters.sh")
	if !strings.Contains(script2, "tokenFile:") {
		t.Error("kube-clusters.sh must reference credentials with tokenFile (the client is built once)")
	}
}
