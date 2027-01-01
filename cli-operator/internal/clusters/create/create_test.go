package create_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/create"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/pkg/k3snode"
)

const rawKubeconfig = `apiVersion: v1
clusters:
- cluster:
    certificate-authority-data: Q0E=
    server: https://127.0.0.1:6443
  name: default
contexts:
- context: {cluster: default, user: default}
  name: default
current-context: default
kind: Config
users:
- name: default
  user: {client-certificate-data: Q0VSVA==, client-key-data: S0VZ}
`

// fakeNode is a machine reached over SSH: files, whether k3s runs, and what the commands print.
type fakeNode struct {
	machine   string
	debian    bool
	active    bool
	files     map[string]string
	installed int
	ready     int // `kubectl get nodes` says NotReady this many times first
	commands  []string
	failOn    string // a command containing this fails
	ufw       string // what `ufw status` prints; empty means ufw is not installed
}

func newNode() *fakeNode {
	return &fakeNode{machine: "x86_64", debian: true, files: map[string]string{}}
}

func (n *fakeNode) RunInput(_ context.Context, _ clusterconfig.Node, command string, stdin io.Reader) (string, error) {
	n.commands = append(n.commands, command)
	if n.failOn != "" && strings.Contains(command, n.failOn) {
		return "", errors.New("ssh: " + n.failOn + " failed")
	}
	switch {
	case strings.Contains(command, "uname -m"):
		return n.machine + "\n", nil
	case strings.Contains(command, "/etc/debian_version"):
		if n.debian {
			return "debian\n", nil
		}
		return "other\n", nil
	case strings.Contains(command, "ufw status"):
		return n.ufw, nil
	case strings.Contains(command, "systemctl is-active k3s"):
		if n.active {
			return "active\n", nil
		}
		return "inactive\n", nil
	case strings.Contains(command, "minerva-k3s-install") && !strings.Contains(command, "cat >"):
		n.installed++
		n.active = true
		return "", nil
	case strings.Contains(command, "cat >"):
		body, _ := io.ReadAll(stdin)
		path := regexp.MustCompile(`cat > (\S+)`).FindStringSubmatch(command)[1]
		n.files[path] = string(body)
		return "", nil
	case strings.Contains(command, "kubectl get nodes"):
		if n.ready > 0 {
			n.ready--
			return "minerva-w3   NotReady   control-plane   1m   v1.37.0+k3s1\n", nil
		}
		return "minerva-w3   Ready   control-plane   1m   v1.37.0+k3s1\n", nil
	case strings.Contains(command, "kubectl get runtimeclass"):
		return "runtimeclass.node.k8s.io/gvisor\n", nil
	case strings.Contains(command, "k3s.yaml"):
		return rawKubeconfig, nil
	case strings.Contains(command, "cat "):
		path := regexp.MustCompile(`cat (\S+?)[; ]`).FindStringSubmatch(command + " ")[1]
		return n.files[path], nil
	}
	return "", errors.New("unexpected command: " + command)
}

type fixture struct {
	t          *testing.T
	node       *fakeNode
	cfg        clusterconfig.Config
	kubeconfig string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	kubeconfig := filepath.Join(dir, "w3.kubeconfig")
	return &fixture{t: t, node: newNode(), kubeconfig: kubeconfig, cfg: clusterconfig.Config{
		ID: "w3", Arch: "amd64", Distribution: clusterconfig.DistributionK3s,
		KubeconfigFile: kubeconfig, APIServerURL: "https://api-w3.platform.example.com:6443",
		Nodes: []clusterconfig.Node{{Host: "192.0.2.10", Role: clusterconfig.RoleServer, SSHUser: "ubuntu", SSHKeyFile: "key"}},
	}}
}

func (f *fixture) run() create.Result {
	f.t.Helper()
	return create.Run(context.Background(), f.cfg, create.Options{WaitTimeout: time.Second, PollInterval: time.Millisecond},
		create.Deps{SSH: f.node})
}

func failed(r create.Result) []string {
	var names []string
	for _, c := range r.Checks {
		if c.Status == preflight.StatusFail {
			names = append(names, c.Name)
		}
	}
	return names
}

func TestRun_SetsUpAFreshMachine(t *testing.T) {
	// Arrange
	f := newFixture(t)

	// Act
	result := f.run()

	// Assert
	if err := result.Err(); err != nil {
		t.Fatalf("%v\n%+v", err, result.Checks)
	}
	if f.node.installed != 1 {
		t.Errorf("installed %d times, want once", f.node.installed)
	}
	expected, _ := k3snode.Files(k3snode.Params{NodeName: "minerva-w3", APIHost: "api-w3.platform.example.com",
		ClusterID: "w3", CiliumVersion: k3snode.CiliumVersion, Workload: true})
	for _, file := range expected {
		if f.node.files[file.Path] != string(file.Content) {
			t.Errorf("%s was not written as k3snode renders it", file.Path)
		}
	}
	if f.node.files["/usr/local/sbin/minerva-k3s-install"] != string(k3snode.InstallScript()) {
		t.Error("the install script was not written")
	}
}

func TestRun_InstallsThePinnedVersions(t *testing.T) {
	f := newFixture(t)
	f.run()
	var command string
	for _, c := range f.node.commands {
		if strings.Contains(c, "K3S_VERSION") {
			command = c
		}
	}
	for _, want := range []string{"K3S_VERSION='" + k3snode.K3sVersion + "'", "GVISOR_RELEASE='" + k3snode.GVisorRelease + "'"} {
		if !strings.Contains(command, want) {
			t.Errorf("install command lacks %s: %q", want, command)
		}
	}
}

func TestRun_WritesTheKubeconfigForThePlatformsURLAndKeepsItPrivate(t *testing.T) {
	f := newFixture(t)

	result := f.run()

	if err := result.Err(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(f.kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Clusters []struct {
			Cluster struct {
				Server string `yaml:"server"`
				CA     string `yaml:"certificate-authority-data"`
			} `yaml:"cluster"`
		} `yaml:"clusters"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if got := doc.Clusters[0].Cluster.Server; got != "https://api-w3.platform.example.com:6443" {
		t.Errorf("server = %s", got)
	}
	if doc.Clusters[0].Cluster.CA != "Q0E=" {
		t.Error("the CA was lost")
	}
	if info, _ := os.Stat(f.kubeconfig); info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
	for _, c := range result.Checks {
		if strings.Contains(c.Detail, "Q0VSVA") || strings.Contains(c.Detail, "S0VZ") {
			t.Errorf("a check shows the credential: %+v", c)
		}
	}
}

func TestRun_RunAgainChangesNothing(t *testing.T) {
	// Arrange: a first run finishes.
	f := newFixture(t)
	if err := f.run().Err(); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(f.kubeconfig)
	f.node.commands = nil

	// Act
	result := f.run()

	// Assert
	if err := result.Err(); err != nil {
		t.Fatal(err)
	}
	if f.node.installed != 1 {
		t.Errorf("installed %d times, want once", f.node.installed)
	}
	for _, c := range f.node.commands {
		if strings.Contains(c, "cat >") {
			t.Errorf("a file was written again: %s", c)
		}
	}
	if after, _ := os.ReadFile(f.kubeconfig); string(after) != string(before) {
		t.Error("the kubeconfig changed")
	}
}

func TestRun_FinishesAfterAFailedInstall(t *testing.T) {
	// Arrange: the install fails after the files were written.
	f := newFixture(t)
	f.node.failOn = "minerva-k3s-install"
	if f.run().Err() == nil {
		t.Fatal("want a failure")
	}
	f.node.failOn = ""

	// Act
	result := f.run()

	// Assert
	if err := result.Err(); err != nil {
		t.Fatalf("%v\n%+v", err, result.Checks)
	}
	if f.node.installed != 1 {
		t.Errorf("installed %d times, want once", f.node.installed)
	}
}

func TestRun_WaitsForTheNodeToBeReady(t *testing.T) {
	f := newFixture(t)
	f.node.ready = 3
	if err := f.run().Err(); err != nil {
		t.Fatal(err)
	}
}

func TestRun_TimesOutWhenTheNodeNeverIsReady(t *testing.T) {
	f := newFixture(t)
	f.node.ready = 1 << 30
	result := f.run()
	if err := result.Err(); err == nil || !slices(failed(result), "node is ready") {
		t.Errorf("err = %v, failed = %v", err, failed(result))
	}
	if _, err := os.Stat(f.kubeconfig); err == nil {
		t.Error("a kubeconfig was written for a cluster that is not ready")
	}
}

func slices(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestRun_Refuses(t *testing.T) {
	cases := map[string]struct {
		setup func(*fixture)
		check string
	}{
		"a machine of another architecture":      {func(f *fixture) { f.node.machine = "aarch64" }, "machine"},
		"a machine that is not Debian or Ubuntu": {func(f *fixture) { f.node.debian = false }, "machine"},
		"k3s running with settings of the operator's": {func(f *fixture) {
			f.node.active = true
			f.node.files["/etc/rancher/k3s/config.yaml"] = "token: secret-value\n"
		}, "k3s"},
		"a config file that is there and not ours": {func(f *fixture) {
			f.node.files["/etc/rancher/k3s/config.yaml"] = "token: secret-value\n"
		}, "k3s"},
		"a kubeconfig that is there and differs": {func(f *fixture) {
			if err := os.WriteFile(f.kubeconfig, []byte("other"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "kubeconfig"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			tc.setup(f)

			result := f.run()

			if result.Err() == nil || !slices(failed(result), tc.check) {
				t.Errorf("failed = %v, want %q", failed(result), tc.check)
			}
			for _, c := range result.Checks {
				if strings.Contains(c.Detail, "secret-value") {
					t.Errorf("a check quotes the operator's file: %+v", c)
				}
			}
			if f.node.installed != 0 {
				t.Error("k3s was installed")
			}
		})
	}
}

// Vultr's Ubuntu images enable ufw, which drops Pod traffic: every check passes and the cluster is
// broken. create does not change the machine's firewall, so it stops and says so.
func TestRun_RefusesAMachineWithUFWActive(t *testing.T) {
	// Arrange
	f := newFixture(t)
	f.node.ufw = "Status: active\n\nTo                         Action      From\n22/tcp                     ALLOW       Anywhere\n"

	// Act
	result := f.run()

	// Assert
	if got := failed(result); len(got) != 1 || got[0] != "machine" {
		t.Fatalf("failed checks = %v, want [machine]", got)
	}
	if err := result.Err(); err == nil || !strings.Contains(result.Checks[0].Detail, "ufw") {
		t.Errorf("the failure must name ufw: %+v", result.Checks[0])
	}
	if len(f.node.files) != 0 || f.node.installed != 0 {
		t.Error("nothing may be changed on a refused machine")
	}
}

func TestRun_AcceptsAnInactiveUFW(t *testing.T) {
	// Arrange
	f := newFixture(t)
	f.node.ufw = "Status: inactive\n"

	// Act
	result := f.run()

	// Assert
	if err := result.Err(); err != nil {
		t.Fatalf("create: %v", err)
	}
}
