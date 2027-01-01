package clusterconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// createConfig is all `create` reads: the platform, the secrets and the values directory are
// join's, and need not exist yet.
const createConfig = `
id: w3
arch: amd64
domain: example.com
distribution: k3s
kubeconfigFile: out/w3.kubeconfig
apiServerURL: https://api-w3.platform.example.com:6443
nodes:
  - host: 192.0.2.10
    sshUser: ubuntu
    sshKeyFile: ssh.key
`

func (f fixture) loadForCreate(t *testing.T, content string) (Config, error) {
	t.Helper()
	path := filepath.Join(f.dir, "create.yaml")
	f.write(t, path, content, 0o644)
	return LoadForCreate(path)
}

func TestLoadForCreate_NeedsNoKubeconfigNorJoinsFiles(t *testing.T) {
	// Arrange
	f := newFixture(t)
	if err := os.Mkdir(filepath.Join(f.dir, "out"), 0o700); err != nil {
		t.Fatal(err)
	}

	// Act
	cfg, err := f.loadForCreate(t, createConfig)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(f.dir, "out", "w3.kubeconfig"); cfg.KubeconfigFile != want {
		t.Errorf("KubeconfigFile = %s, want %s", cfg.KubeconfigFile, want)
	}
	if cfg.Nodes[0].Role != RoleServer || cfg.Nodes[0].SSHKeyFile != filepath.Join(f.dir, "ssh.key") {
		t.Errorf("node = %+v", cfg.Nodes[0])
	}
}

func TestLoadForCreate_AcceptsAKubeconfigAlreadyThereIfPrivate(t *testing.T) {
	f := newFixture(t)
	if _, err := f.loadForCreate(t, strings.Replace(createConfig, "out/w3.kubeconfig", "workload.kubeconfig", 1)); err != nil {
		t.Fatal(err)
	}
}

func TestLoadForCreate_Refuses(t *testing.T) {
	f := newFixture(t)
	if err := os.Mkdir(filepath.Join(f.dir, "out"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.write(t, filepath.Join(f.dir, "open.kubeconfig"), "x", 0o644)
	cases := []struct {
		name, content, want string
	}{
		{"an existing cluster", strings.Replace(createConfig, "distribution: k3s", "distribution: existing", 1), "distribution"},
		{"a kubeconfig that others can read", strings.Replace(createConfig, "out/w3.kubeconfig", "open.kubeconfig", 1), "accessible to other users"},
		{"a kubeconfig in a directory that is not there", strings.Replace(createConfig, "out/w3.kubeconfig", "nowhere/w3.kubeconfig", 1), "kubeconfigFile"},
		{"no kubeconfigFile", strings.Replace(createConfig, "kubeconfigFile: out/w3.kubeconfig\n", "", 1), "kubeconfigFile"},
		{"a bad apiServerURL", strings.Replace(createConfig, "https://api-w3.platform.example.com:6443", "api-w3", 1), "apiServerURL"},
		{"a bad id", strings.Replace(createConfig, "id: w3", "id: W_3", 1), "id"},
		{"no nodes", strings.Split(createConfig, "nodes:")[0], "nodes"},
		{"an agent", createConfig + "  - host: 192.0.2.11\n    role: agent\n    sshUser: ubuntu\n    sshKeyFile: ssh.key\n", "one server"},
		{"two servers", createConfig + "  - host: 192.0.2.11\n    sshUser: ubuntu\n    sshKeyFile: ssh.key\n", "one server"},
		{"a misspelled key", createConfig + "kubeconfig: x\n", "kubeconfig"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.loadForCreate(t, tc.content)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one naming %q", err, tc.want)
			}
		})
	}
}
