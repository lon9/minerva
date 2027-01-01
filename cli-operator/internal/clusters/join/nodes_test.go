package join_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
)

const managedHeaderForTest = "# Written by minerva-operator clusters join.\n"

const (
	authFile        = "etc/rancher/k3s/platform-auth.yaml"
	trustDropIn     = "etc/rancher/k3s/config.yaml.d/90-minerva-trust.yaml"
	registriesFile  = "etc/rancher/k3s/registries.yaml"
	providerConfig  = "var/lib/rancher/credentialprovider/config.yaml"
	providerProgram = "var/lib/rancher/credentialprovider/bin/registry-credential-provider"
	k3sConfigFile   = "etc/rancher/k3s/config.yaml"
	pullToken       = "ghp_inline-secret-token"
)

// The commands join sends run in a real shell, with the nodes' directories
// moved under a directory of each node and these in place of the system's.
var nodeCommands = map[string]string{
	"sudo": `[ "$1" = -n ] && shift
exec "$@"`,
	"uname": `cat "$NODE_ROOT/machine"`,
	"systemctl": `case "$1" in
is-active)
  state=$(cat "$NODE_ROOT/unit-$2" 2>/dev/null || echo inactive)
  echo "$state"
  [ "$state" = active ] ;;
show)
  # show -p ExecStart --value <unit>
  cat "$NODE_ROOT/exec-$5" 2>/dev/null || echo "{ path=/usr/local/bin/k3s ; argv[]=/usr/local/bin/k3s server ; }" ;;
restart)
  echo "$2" >>"$NODE_ROOT/restarts"
  [ ! -e "$NODE_ROOT/fail-restart" ] ;;
*) exit 2 ;;
esac`,
	"k3s": `[ "$*" = "kubectl get --raw /readyz" ] && echo ok`,
}

// shellNodes are the machines of a k3s cluster.
type shellNodes struct {
	t     *testing.T
	world *world
	bin   string
	roots map[string]string // by host
}

func newShellNodes(t *testing.T, w *world) *shellNodes {
	t.Helper()
	bin := t.TempDir()
	for name, script := range nodeCommands {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return &shellNodes{t: t, world: w, bin: bin, roots: map[string]string{}}
}

func (s *shellNodes) add(host, unit string) {
	s.roots[host] = s.t.TempDir()
	s.write(host, "machine", "x86_64\n")
	s.write(host, "unit-"+unit, "active\n")
}

func (s *shellNodes) write(host, name, content string) {
	s.t.Helper()
	writeFile(s.t, filepath.Join(s.roots[host], name), content)
}

func (s *shellNodes) read(host, name string) string {
	s.t.Helper()
	raw, err := os.ReadFile(filepath.Join(s.roots[host], name))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		s.t.Fatal(err)
	}
	return string(raw)
}

func (s *shellNodes) RunInput(ctx context.Context, node clusterconfig.Node, command string, stdin io.Reader) (string, error) {
	root, ok := s.roots[node.Host]
	if !ok {
		return "", fmt.Errorf("ssh: %s: no route to host", node.Host)
	}
	if strings.Contains(command, pullToken) {
		s.t.Errorf("the pull token is on a command line: %s", command)
	}
	// What changes a node: a file it is given, a restart or a removal.
	if stdin != nil || strings.Contains(command, "systemctl restart") || strings.Contains(command, "rm -f") {
		s.world.record("node %s: %s", node.Host, command)
	}
	var moves []string
	for _, dir := range []string{"/etc/rancher", "/var/lib/rancher", "/etc/systemd", "/etc/default", "/etc/sysconfig"} {
		moves = append(moves, dir, root+dir)
	}
	moved := strings.NewReplacer(moves...).Replace(command)
	cmd := exec.CommandContext(ctx, "sh", "-c", moved)
	cmd.Env = []string{"PATH=" + s.bin + ":/usr/bin:/bin", "NODE_ROOT=" + root}
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

type k3sFixture struct {
	*fixture
	nodes   *shellNodes
	program []byte
	// trustErr is what the check of the cluster's trust fails with.
	trustErr error
}

const (
	serverHost = "192.0.2.10"
	agentHost  = "192.0.2.11"
)

// newK3sFixture is the fixture's cluster as a k3s one of a server and an agent.
func newK3sFixture(t *testing.T) *k3sFixture {
	t.Helper()
	f := &k3sFixture{fixture: newFixture(t), program: []byte("\x7fELF the provider\x00\xff\n")}
	// The nodes' commands run in a real shell, which takes longer than the fixture's 50ms on a busy machine.
	f.opts.WaitTimeout = 10 * time.Second
	f.nodes = newShellNodes(t, f.world)
	f.nodes.add(serverHost, "k3s")
	f.nodes.add(agentHost, "k3s-agent")
	dir := filepath.Dir(f.cfg.ValuesDir)
	program := filepath.Join(dir, "registry-credential-provider")
	if err := os.WriteFile(program, f.program, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "pull.token"), pullToken+"\n")

	f.cfg.Distribution = clusterconfig.DistributionK3s
	f.cfg.Nodes = []clusterconfig.Node{
		// Listed first, and set up after the server.
		{Host: agentHost, Role: clusterconfig.RoleAgent, SSHUser: "ubuntu", SSHKeyFile: "/key"},
		{Host: serverHost, Role: clusterconfig.RoleServer, SSHUser: "ubuntu", SSHKeyFile: "/key"},
	}
	f.cfg.CredentialProviderFile = program
	f.cfg.Platform.APIServerURL = "https://api.platform.test:6443"
	f.cfg.Secrets.RegistryPullToken = "file:" + filepath.Join(dir, "pull.token")
	f.cfg.Registry = clusterconfig.Registry{Host: "ghcr.io", Username: "acme"}
	for _, name := range []string{"n1", "n2"} {
		f.target.objects[key("Node", "", name)] = &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "v1", "kind": "Node", "metadata": map[string]any{"name": name},
		}}
	}
	f.platform.objects[key("ConfigMap", "iam", "kube-root-ca.crt")] = &unstructured.Unstructured{Object: map[string]any{
		"data": map[string]any{"ca.crt": "-----BEGIN CERTIFICATE-----\nplatform\n-----END CERTIFICATE-----\n"},
	}}
	f.deps.SSH = f.nodes
	f.deps.Trust = func(context.Context) (string, error) {
		f.world.record("check trust")
		return "accepted", f.trustErr
	}
	return f
}

func (f *k3sFixture) restarts(host string) string {
	return strings.Join(strings.Fields(f.nodes.read(host, "restarts")), " ")
}

func (f *k3sFixture) wantRestarts(t *testing.T, server, agent string) {
	t.Helper()
	if f.restarts(serverHost) != server || f.restarts(agentHost) != agent {
		t.Errorf("restarts = %q and %q, want %q and %q", f.restarts(serverHost), f.restarts(agentHost), server, agent)
	}
}

func (f *k3sFixture) mode(t *testing.T, host, name string) os.FileMode {
	t.Helper()
	info, err := os.Stat(filepath.Join(f.nodes.roots[host], name))
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestRun_ConfiguresTheTrustOfAK3sServer(t *testing.T) {
	f := newK3sFixture(t)

	f.passed(t)

	var auth struct {
		Kind string
		JWT  []struct {
			Issuer struct {
				URL                  string
				DiscoveryURL         string `yaml:"discoveryURL"`
				CertificateAuthority string `yaml:"certificateAuthority"`
				Audiences            []string
			}
			ClaimMappings struct {
				Username struct{ Claim, Prefix string }
			} `yaml:"claimMappings"`
		}
	}
	if err := yaml.Unmarshal([]byte(f.nodes.read(serverHost, authFile)), &auth); err != nil {
		t.Fatal(err)
	}
	if auth.Kind != "AuthenticationConfiguration" || len(auth.JWT) != 1 {
		t.Fatalf("auth = %+v", auth)
	}
	issuer := auth.JWT[0].Issuer
	if issuer.URL != "https://platform.issuer.test" ||
		issuer.DiscoveryURL != "https://api.platform.test:6443/.well-known/openid-configuration" ||
		!strings.Contains(issuer.CertificateAuthority, "platform") ||
		len(issuer.Audiences) != 1 || issuer.Audiences[0] != "minerva-workload-api-w3" {
		t.Errorf("issuer = %+v", issuer)
	}
	if got := auth.JWT[0].ClaimMappings.Username; got.Claim != "sub" || got.Prefix != "platform:" {
		t.Errorf("username = %+v", got)
	}
	// Appended: without "+" the drop-in would replace the arguments k3s has.
	if got := f.nodes.read(serverHost, trustDropIn); !strings.Contains(got, "kube-apiserver-arg+:") ||
		!strings.Contains(got, "authentication-config=/etc/rancher/k3s/platform-auth.yaml") {
		t.Errorf("drop-in = %q", got)
	}
	if f.nodes.read(agentHost, authFile) != "" || f.nodes.read(agentHost, trustDropIn) != "" {
		t.Error("an agent has no apiserver to configure")
	}
}

const mirrorFile = "var/lib/rancher/k3s/agent/etc/containerd/certs.d/registry.platform.test/hosts.toml"

func TestRun_PointsEveryK3sNodeAtTheCacheMirror(t *testing.T) {
	f := newK3sFixture(t)

	f.passed(t)

	want := managedHeaderForTest + "server = \"https://registry.platform.test\"\n\n" +
		"[host.\"http://127.0.0.1:30501\"]\n  capabilities = [\"pull\", \"resolve\"]\n"
	for _, host := range []string{serverHost, agentHost} {
		if got := f.nodes.read(host, mirrorFile); got != want {
			t.Errorf("%s: hosts.toml = %q, want %q", host, got, want)
		}
		if got := f.mode(t, host, mirrorFile); got != 0o644 {
			t.Errorf("%s: mode = %o, want 644", host, got)
		}
	}
}

func TestRun_GivesEveryK3sNodeAccessToImages(t *testing.T) {
	f := newK3sFixture(t)

	f.passed(t)

	for _, host := range []string{serverHost, agentHost} {
		var registries struct {
			Configs map[string]struct {
				Auth struct{ Username, Password string }
			}
		}
		if err := yaml.Unmarshal([]byte(f.nodes.read(host, registriesFile)), &registries); err != nil {
			t.Fatal(err)
		}
		if got := registries.Configs["ghcr.io"].Auth; got.Username != "acme" || got.Password != pullToken {
			t.Errorf("%s: registries = %+v", host, registries)
		}
		var provider struct {
			Providers []struct {
				Name        string
				MatchImages []string `yaml:"matchImages"`
			}
		}
		if err := yaml.Unmarshal([]byte(f.nodes.read(host, providerConfig)), &provider); err != nil {
			t.Fatal(err)
		}
		if len(provider.Providers) != 1 || provider.Providers[0].Name != "registry-credential-provider" ||
			len(provider.Providers[0].MatchImages) != 1 || provider.Providers[0].MatchImages[0] != "registry.platform.test" {
			t.Errorf("%s: provider config = %+v", host, provider)
		}
		if got := f.nodes.read(host, providerProgram); got != string(f.program) {
			t.Errorf("%s: the program differs: %q", host, got)
		}
		for name, want := range map[string]os.FileMode{providerProgram: 0o755, registriesFile: 0o600} {
			if got := f.mode(t, host, name); got != want {
				t.Errorf("%s: mode of %s = %o, want %o", host, name, got, want)
			}
		}
	}
	for _, k := range []string{key("ClusterRole", "", "minerva:node-pull-token-audience"),
		key("ClusterRoleBinding", "", "minerva:node-pull-token-audience")} {
		if _, ok := f.target.objects[k]; !ok {
			t.Errorf("%s is not applied", k)
		}
	}
	if strings.Contains(f.log.String(), pullToken) {
		t.Error("the pull token is in the log")
	}
}

func TestRun_RestartsEachK3sNodeOnceServersFirst(t *testing.T) {
	f := newK3sFixture(t)

	f.passed(t)

	f.wantRestarts(t, "k3s", "k3s-agent")
	restart := func(host string) int { return f.world.index("node " + host + ": sudo systemctl restart") }
	if restart(serverHost) < 0 || restart(agentHost) < restart(serverHost) {
		t.Errorf("the server must be first: %v", f.world.changes)
	}
	// The apiserver reads the Platform's keys, so its trust is seen once the
	// network is open, and before anything relies on it.
	trust, certificate := f.world.index("check trust"), f.world.index("workload-client-w3")
	if trust < restart(agentHost) || certificate < trust {
		t.Errorf("changes = %v", f.world.changes)
	}
}

func TestRun_ARerunRestartsNoNode(t *testing.T) {
	f := newK3sFixture(t)
	f.passed(t)

	f.passed(t)

	f.wantRestarts(t, "k3s", "k3s-agent")
}

func TestRun_ARerunRewritesAFileThatWasChanged(t *testing.T) {
	f := newK3sFixture(t)
	f.passed(t)
	want := f.nodes.read(agentHost, providerConfig)
	f.nodes.write(agentHost, providerConfig, want+"# edited\n")

	f.passed(t)

	if got := f.nodes.read(agentHost, providerConfig); got != want {
		t.Errorf("provider config = %q", got)
	}
	f.wantRestarts(t, "k3s", "k3s-agent k3s-agent")
}

// The files are in place after a restart that failed, and the node does not
// run with them yet.
func TestRun_ARerunRestartsANodeWhoseRestartFailed(t *testing.T) {
	f := newK3sFixture(t)
	f.nodes.write(agentHost, "fail-restart", "")
	f.failsAt(t, "trust")

	if err := os.Remove(filepath.Join(f.nodes.roots[agentHost], "fail-restart")); err != nil {
		t.Fatal(err)
	}
	f.passed(t)

	f.wantRestarts(t, "k3s", "k3s-agent k3s-agent")
}

func TestRun_WithoutAPullTokenWritesNoRegistries(t *testing.T) {
	f := newK3sFixture(t)
	f.cfg.Secrets.RegistryPullToken, f.cfg.Registry = "", clusterconfig.Registry{}
	f.nodes.write(agentHost, registriesFile, "mirrors: {}\n")

	f.passed(t)

	if got := f.nodes.read(agentHost, registriesFile); got != "mirrors: {}\n" {
		t.Errorf("registries = %q, want the operator's own left alone", got)
	}
}

// An argument that is set already, such as by a wiring by hand, is not given
// twice.
func TestRun_KeepsATrustArgumentThatIsSetAlready(t *testing.T) {
	f := newK3sFixture(t)
	f.nodes.write(serverHost, k3sConfigFile,
		"token: inline-secret-value\nkube-apiserver-arg:\n  - authentication-config=/etc/rancher/k3s/platform-auth.yaml\n")

	f.passed(t)

	if got := f.nodes.read(serverHost, trustDropIn); got != "" {
		t.Errorf("drop-in = %q", got)
	}
	if f.nodes.read(serverHost, authFile) == "" {
		t.Error("the authentication configuration is not written")
	}
}

func unitRunning(arguments string) string {
	return "{ path=/usr/local/bin/k3s ; argv[]=/usr/local/bin/k3s server " + arguments + " ; ignore_errors=no ; }\n"
}

func TestRun_KeepsATrustArgumentOfTheCommandLine(t *testing.T) {
	f := newK3sFixture(t)
	f.nodes.write(serverHost, "exec-k3s", unitRunning("--kube-apiserver-arg=authentication-config=/etc/rancher/k3s/platform-auth.yaml"))

	f.passed(t)

	if got := f.nodes.read(serverHost, trustDropIn); got != "" {
		t.Errorf("drop-in = %q", got)
	}
}

// A drop-in that replaces the list drops what an earlier file set, so ours is
// needed again.
func TestRun_AddsTheTrustArgumentThatALaterFileDropped(t *testing.T) {
	f := newK3sFixture(t)
	f.nodes.write(serverHost, k3sConfigFile, "kube-apiserver-arg: [authentication-config=/etc/rancher/k3s/platform-auth.yaml]\n")
	f.nodes.write(serverHost, "etc/rancher/k3s/config.yaml.d/10-site.yaml", "kube-apiserver-arg: [v=2]\n")

	f.passed(t)

	if got := f.nodes.read(serverHost, trustDropIn); !strings.Contains(got, "kube-apiserver-arg+:") {
		t.Errorf("drop-in = %q", got)
	}
}

func TestRun_RefusesNodesItShouldNotConfigure(t *testing.T) {
	cases := []struct {
		name    string
		want    string
		breakIt func(f *k3sFixture)
	}{
		{"a node the file does not list", "3 node(s)", func(f *k3sFixture) {
			f.target.objects[key("Node", "", "n3")] = f.target.objects[key("Node", "", "n1")]
		}},
		{"a node out of reach", "no route to host", func(f *k3sFixture) { delete(f.nodes.roots, agentHost) }},
		{"another architecture", "arm64", func(f *k3sFixture) { f.nodes.write(agentHost, "machine", "aarch64\n") }},
		{"a service that is not running", "k3s-agent", func(f *k3sFixture) { f.nodes.write(agentHost, "unit-k3s-agent", "failed\n") }},
		{"an agent listed as a server", "k3s is not active", func(f *k3sFixture) { f.cfg.Nodes[0].Role = clusterconfig.RoleServer }},
		{"another authentication configuration", "authentication-config", func(f *k3sFixture) {
			f.nodes.write(serverHost, k3sConfigFile, "token: inline-secret-value\nkube-apiserver-arg: [authentication-config=/etc/other.yaml]\n")
		}},
		{"OIDC flags", "oidc-issuer-url", func(f *k3sFixture) {
			f.nodes.write(serverHost, "etc/rancher/k3s/config.yaml.d/10-oidc.yaml",
				"kube-apiserver-arg+:\n  - --oidc-issuer-url=https://inline-secret-value\n")
		}},
		{"a later file that replaces the arguments", "99-site.yaml", func(f *k3sFixture) {
			f.nodes.write(serverHost, "etc/rancher/k3s/config.yaml.d/99-site.yaml", "kube-apiserver-arg: [v=2]\n")
		}},
		{"a configuration that is not YAML", "config.yaml", func(f *k3sFixture) {
			f.nodes.write(serverHost, k3sConfigFile, "token: inline-secret-value: [\n")
		}},
		// k3s appends what its command line has to what its files have.
		{"OIDC flags on the command line", "oidc-client-id", func(f *k3sFixture) {
			f.nodes.write(serverHost, "exec-k3s", unitRunning("--token=inline-secret-value '--kube-apiserver-arg=oidc-client-id=inline-secret-value'"))
		}},
		{"another authentication configuration on the command line", "authentication-config", func(f *k3sFixture) {
			f.nodes.write(serverHost, "exec-k3s", unitRunning("--kube-apiserver-arg authentication-config=/etc/other.yaml"))
		}},
		{"another config file on the command line", "--config", func(f *k3sFixture) {
			f.nodes.write(serverHost, "exec-k3s", unitRunning("--config /root/inline-secret-value.yaml"))
		}},
		{"another config file in the unit's environment", "K3S_CONFIG_FILE", func(f *k3sFixture) {
			f.nodes.write(serverHost, "etc/systemd/system/k3s.service.env", "K3S_TOKEN=inline-secret-value\nK3S_CONFIG_FILE=/root/k3s.yaml\n")
		}},
		{"registries of the operator's own", "registries.yaml", func(f *k3sFixture) {
			f.nodes.write(agentHost, registriesFile, "mirrors: {inline-secret-value: {}}\n")
		}},
		{"a credential provider of the operator's own", "credentialprovider/config.yaml", func(f *k3sFixture) {
			f.nodes.write(agentHost, providerConfig, "providers: [{name: inline-secret-value}]\n")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newK3sFixture(t)
			tc.breakIt(f)

			f.refused(t, "guard.nodes", tc.want)

			check := checkNamed(t, f.run(), "guard.nodes")
			if strings.Contains(check.Detail, "inline-secret-value") {
				t.Errorf("the refusal echoes a node's file: %s", check.Detail)
			}
		})
	}
}

func TestRun_RefusesAPullTokenThatCannotBeWritten(t *testing.T) {
	f := newK3sFixture(t)
	t.Setenv("MINERVA_TEST_JOIN_PULL", "inline-secret-value with spaces")
	f.cfg.Secrets.RegistryPullToken = "env:MINERVA_TEST_JOIN_PULL"

	f.refused(t, "guard.secrets", "registryPullToken")

	if c := checkNamed(t, f.run(), "guard.secrets"); strings.Contains(c.Detail, "inline-secret-value") {
		t.Errorf("the refusal echoes the token: %s", c.Detail)
	}
}

func TestRun_AK3sClusterThatDoesNotAcceptThePlatformStopsAtTheNetwork(t *testing.T) {
	f := newK3sFixture(t)
	f.trustErr = errors.New("Unauthorized")
	f.opts.WaitTimeout = 2 * time.Second // the two failing runs below wait it out

	f.failsAt(t, "network")

	if c := checkNamed(t, f.run(), "network"); !strings.Contains(c.Detail, "Unauthorized") {
		t.Errorf("network = %+v", c)
	}
	f.trustErr = nil
	f.passed(t)
}

// The apiserver of a k3s cluster connects to the URL it is configured with.
func TestRun_TheNetworkRulesOfAK3sClusterNameTheConfiguredPlatformAPIServer(t *testing.T) {
	f := newK3sFixture(t)

	f.passed(t)

	if log := f.log.String(); !strings.Contains(log, "tcp api.platform.test:6443") {
		t.Errorf("log:\n%s", log)
	}
}

// A cluster joined before needs its orchestrator alone, whatever built it.
func TestRun_UpdatesAK3sClusterJoinedBefore(t *testing.T) {
	f := newFixture(t)
	w2 := f.addConnected(t)
	f.opts.Connected[0].Distribution = clusterconfig.DistributionK3s
	path := filepath.Join(f.cfg.ValuesDir, "w2", "connection.yaml")
	recorded, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, strings.Replace(string(recorded), "distribution: existing", "distribution: k3s", 1))

	f.passed(t)

	sameJSON(t, liveEnv(t, w2.cluster, limitsEnv), joinedLimits)
}
