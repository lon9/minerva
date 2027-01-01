package clusters_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// existingClusterConfig writes a valid cluster config whose kubeconfigs point
// at a closed port, and a domain that never resolves.
func existingClusterConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	kubeconfig := `apiVersion: v1
kind: Config
current-context: a
clusters: [{name: c, cluster: {server: "https://127.0.0.1:1"}}]
users: [{name: u, user: {token: t}}]
contexts: [{name: a, context: {cluster: c, user: u}}]
`
	for name, content := range map[string]string{
		"target.kubeconfig":   kubeconfig,
		"platform.kubeconfig": kubeconfig,
		"dns.token":           "x",
		"webhook.url":         "https://alerts.example.com/hook",
		"cluster.yaml": `id: w3
arch: amd64
domain: minerva.invalid
distribution: existing
kubeconfigFile: target.kubeconfig
apiServerURL: https://w3-from-the-platform:6443
platform:
  kubeconfigFile: platform.kubeconfig
  domain: platform.example.com
  publicAddresses: none
publicAddresses: none
valuesDir: .
secrets:
  dnsToken: file:dns.token
  alertmanagerWebhook: file:webhook.url
acme:
  email: ops@example.com
networkAdmission:
  mode: manual
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "cluster.yaml")
}

func TestClustersPreflight_PrintsEveryCheckAndFails(t *testing.T) {
	admin := &fakeAdmin{clusters: []*projectv1.ClusterInfo{{ClusterId: "w1", Arch: "amd64", State: "ACTIVE"}}}
	f, stdout := newTestFactory(t, admin)

	err := execCommand(t, f, stdout, "clusters", "preflight", "-f", existingClusterConfig(t))

	if err == nil || !strings.Contains(err.Error(), "cluster.nodes") {
		t.Fatalf("err = %v, want it to name the failed checks", err)
	}
	for _, want := range []string{"CHECK", "STATUS", "platform.registry", "lists 1 cluster", "not registered yet", "cluster.trust", "SKIP"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, stdout.String())
		}
	}
}

func TestClustersPreflight_AnInvalidConfigStopsBeforeAnyCheck(t *testing.T) {
	f, stdout := newTestFactory(t, &fakeAdmin{})
	path := filepath.Join(t.TempDir(), "cluster.yaml")
	if err := os.WriteFile(path, []byte("id: default\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := execCommand(t, f, stdout, "clusters", "preflight", "-f", path)

	if err == nil || !strings.Contains(err.Error(), "arch") {
		t.Fatalf("err = %v, want the config's problems", err)
	}
	if strings.Contains(stdout.String(), "platform.registry") {
		t.Errorf("checks ran:\n%s", stdout.String())
	}
}

func TestClustersPreflight_NeedsTheFile(t *testing.T) {
	f, stdout := newTestFactory(t, &fakeAdmin{})

	if err := execCommand(t, f, stdout, "clusters", "preflight"); err == nil {
		t.Error("want an error without --file")
	}
}
