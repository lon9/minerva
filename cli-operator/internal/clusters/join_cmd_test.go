package clusters_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClustersJoin_AGuardStopsItBeforeAnyChange(t *testing.T) {
	f, stdout := newTestFactory(t, registeredW3())
	path := existingClusterConfig(t)

	err := execCommand(t, f, stdout, "clusters", "join", "-f", path, "--repo", "../../..", "--default-runs-workloads=false")

	if err == nil || !strings.Contains(err.Error(), "guard.preflight") {
		t.Fatalf("err = %v, want the preflight guard", err)
	}
	for _, want := range []string{"guard.values-layers", "prerequisites", "SKIP", "not run", "guard.connected-clusters", "guard.orchestrators", "existing-clusters"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, stdout.String())
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "platform")); !os.IsNotExist(err) {
		t.Errorf("the values directory was written to: %v", err)
	}
}

func TestClustersJoin_NamesAConnectedConfigThatCannotBeRead(t *testing.T) {
	f, stdout := newTestFactory(t, registeredW3())
	path := existingClusterConfig(t)

	err := execCommand(t, f, stdout, "clusters", "join", "-f", path, "--repo", "../../..",
		"--connected-config", "no-such-w2.yaml")

	if err == nil || !strings.Contains(err.Error(), "--connected-config no-such-w2.yaml") {
		t.Fatalf("err = %v", err)
	}
}

// A cluster joined before needs only what join reads of it: no ACME account and
// no secrets that this machine can resolve.
func TestClustersJoin_ReadsOnlyWhatItUsesOfAConnectedConfig(t *testing.T) {
	f, stdout := newTestFactory(t, registeredW3())
	path := existingClusterConfig(t)
	connected := filepath.Join(filepath.Dir(path), "w2.yaml")
	if err := os.WriteFile(connected, []byte(`id: w2
arch: amd64
domain: minerva.invalid
distribution: existing
kubeconfigFile: target.kubeconfig
apiServerURL: https://w2-from-the-platform:6443
publicAddresses: none
valuesDir: .
`), 0o600); err != nil {
		t.Fatal(err)
	}

	err := execCommand(t, f, stdout, "clusters", "join", "-f", path, "--repo", "../../..",
		"--default-runs-workloads=false", "--connected-config", connected)

	// It loads, so the guards run; they refuse w2, which is not registered.
	if err == nil || !strings.Contains(err.Error(), "guard.preflight") {
		t.Fatalf("err = %v, want the guards", err)
	}
	if !strings.Contains(stdout.String(), "w2 is not another joined cluster") {
		t.Errorf("output lacks the refusal of w2:\n%s", stdout.String())
	}
}

func TestClustersJoin_NeedsTheFile(t *testing.T) {
	f, stdout := newTestFactory(t, registeredW3())

	err := execCommand(t, f, stdout, "clusters", "join")

	if err == nil || !strings.Contains(err.Error(), "file") {
		t.Fatalf("err = %v", err)
	}
}
