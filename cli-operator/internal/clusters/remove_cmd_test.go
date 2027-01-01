package clusters_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClustersRemove_AGuardStopsItBeforeAnyChange(t *testing.T) {
	f, stdout := newTestFactory(t, registeredW3())
	values := t.TempDir()

	err := execCommand(t, f, stdout, "clusters", "remove", "w3", "--values-dir", values,
		"--platform-kubeconfig", filepath.Join(values, "no-such.kubeconfig"), "--repo", "../../..", "--yes")

	if err == nil || !strings.Contains(err.Error(), "guard.") {
		t.Fatalf("err = %v, want a guard", err)
	}
	for _, want := range []string{"guard.operator", "guard.registration", "guard.platform-connections", "unregister", "SKIP", "not run"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, stdout.String())
		}
	}
	if entries, err := os.ReadDir(values); err != nil || len(entries) != 0 {
		t.Errorf("the values directory was written to: %v, %v", entries, err)
	}
}

func TestClustersRemove_AsksBeforeItDoesAnything(t *testing.T) {
	f, stdout := newTestFactory(t, registeredW3())

	err := execCommand(t, f, stdout, "clusters", "remove", "w3", "--values-dir", t.TempDir(),
		"--platform-kubeconfig", "platform.kubeconfig")

	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("err = %v, want the confirmation to be required", err)
	}
	if strings.Contains(stdout.String(), "guard.") {
		t.Errorf("it ran: %s", stdout.String())
	}
}

func TestClustersRemove_NeedsWhereToRemoveFrom(t *testing.T) {
	for name, args := range map[string][]string{
		"no id":                  {"--values-dir", "v", "--platform-kubeconfig", "k"},
		"no values directory":    {"w3", "--platform-kubeconfig", "k"},
		"no platform kubeconfig": {"w3", "--values-dir", "v"},
		"not an id":              {"W3", "--values-dir", "v", "--platform-kubeconfig", "k"},
	} {
		t.Run(name, func(t *testing.T) {
			f, stdout := newTestFactory(t, registeredW3())

			err := execCommand(t, f, stdout, append([]string{"clusters", "remove", "--yes"}, args...)...)

			if err == nil || strings.Contains(stdout.String(), "guard.") {
				t.Fatalf("err = %v, output = %s", err, stdout.String())
			}
		})
	}
}

// The refusal says why in the words of a removal, not of a join.
func TestClustersRemove_RefusesTheBundledCluster(t *testing.T) {
	f, stdout := newTestFactory(t, registeredW3())
	values := t.TempDir()

	err := execCommand(t, f, stdout, "clusters", "remove", "default", "--values-dir", values,
		"--platform-kubeconfig", filepath.Join(values, "no-such.kubeconfig"), "--repo", "../../..", "--yes")

	if err == nil || !strings.Contains(err.Error(), "guard.registration") {
		t.Fatalf("err = %v, want the registration guard", err)
	}
	if !strings.Contains(stdout.String(), "is the Platform's own") {
		t.Errorf("output = %s", stdout.String())
	}
}

// The clusters that stay are described by their config files, as for a join.
func TestClustersRemove_ReadsTheConfigFilesOfTheClustersThatStay(t *testing.T) {
	f, stdout := newTestFactory(t, registeredW3())
	values := t.TempDir()
	connected := filepath.Join(filepath.Dir(existingClusterConfig(t)), "w2.yaml")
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

	err := execCommand(t, f, stdout, "clusters", "remove", "w3", "--values-dir", values,
		"--platform-kubeconfig", filepath.Join(values, "no-such.kubeconfig"), "--repo", "../../..", "--yes",
		"--connected-config", connected)

	if err == nil || !strings.Contains(err.Error(), "guard.") {
		t.Fatalf("err = %v, want the guards", err)
	}
	if !strings.Contains(stdout.String(), "guard.orchestrators") {
		t.Errorf("output = %s", stdout.String())
	}
}

func TestClustersRemove_RefusesAConnectedConfigItCannotRead(t *testing.T) {
	f, stdout := newTestFactory(t, registeredW3())

	err := execCommand(t, f, stdout, "clusters", "remove", "w3", "--values-dir", t.TempDir(),
		"--platform-kubeconfig", "platform.kubeconfig", "--yes", "--connected-config", "no-such.yaml")

	if err == nil || !strings.Contains(err.Error(), "no-such.yaml") || strings.Contains(stdout.String(), "guard.") {
		t.Fatalf("err = %v, output = %s", err, stdout.String())
	}
}
