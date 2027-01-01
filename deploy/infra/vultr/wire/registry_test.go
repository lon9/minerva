package wire_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	pullToken    = "ghp_TestPullToken0123456789"
	testOwnImage = "ghcr.io/example-user/minerva"
)

// registryRun is one installation whose nodes are directories: the fake ssh runs the command wire.sh
// sends on this machine, with /etc/rancher/k3s moved under that node's directory.
type registryRun struct {
	t         *testing.T
	dir       string
	tokenFile string
	env       []string
}

func newRegistryRun(t *testing.T, token string) *registryRun {
	t.Helper()
	// so that the test cache sees edits (render() explains)
	for _, f := range []string{"wire.sh", "prereqs.sh", "lib.sh"} {
		mustRead(t, f)
	}
	dir := t.TempDir()
	r := &registryRun{t: t, dir: dir, tokenFile: filepath.Join(dir, "token")}
	write := func(name, content string, mode os.FileMode) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("outputs.json", `{"platform_domain":{"value":"mc.example.com"},"workload_cluster_ids":{"value":["w1","w2"]},`+
		`"nodes":{"value":{"platform":{"arch":"amd64"},"w1":{"arch":"amd64"},"w2":{"arch":"arm64"}}}}`, 0o600)
	if token != "" {
		write("token", token+"\n", 0o600)
	}
	for _, id := range []string{"platform", "w1", "w2"} {
		write("nodes/"+id+"/.keep", "", 0o600)
		write("state/kubeconfig-"+id, "", 0o600)
	}
	write("ssh", `#!/bin/sh
id=$1; shift
echo "$id $*" >>`+dir+`/ssh.log
cmd=$(printf '%s' "$*" | sed "s#/etc/rancher/k3s#`+dir+`/nodes/$id#g")
NODE=$id PATH=`+dir+`/bin:$PATH sh -c "$cmd"
`, 0o700)
	write("bin/sudo", "#!/bin/sh\nexec \"$@\"\n", 0o700)
	write("bin/systemctl", "#!/bin/sh\necho \"$NODE $*\" >>"+dir+"/restarts.log\n[ ! -e "+dir+"/restart-fails ]\n", 0o700)
	write("bin/kubectl", "#!/bin/sh\nexit 0\n", 0o700)
	// A step that reaches a node must not run this machine's cloud-init, which would wait forever.
	write("bin/cloud-init", "#!/bin/sh\nexit 0\n", 0o700)
	r.env = append(os.Environ(),
		"PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"),
		"MINERVA_MC_OUTPUTS="+filepath.Join(dir, "outputs.json"),
		"MINERVA_MC_SSH="+filepath.Join(dir, "ssh"),
		"MINERVA_MC_STATE="+filepath.Join(dir, "state"),
		"MINERVA_REGISTRY_TOKEN_FILE="+r.tokenFile,
		"MINERVA_IMAGE_REGISTRY="+testOwnImage,
		"MINERVA_REGISTRY_USER=",
	)
	return r
}

func (r *registryRun) wire(env []string, args ...string) (string, error) {
	r.t.Helper()
	cmd := exec.Command("bash", append([]string{"./wire.sh"}, args...)...)
	cmd.Env = append(append([]string{}, r.env...), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (r *registryRun) read(name string) string {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.dir, name))
	if err != nil && !os.IsNotExist(err) {
		r.t.Fatal(err)
	}
	return string(b)
}

func (r *registryRun) mode(name string) os.FileMode {
	r.t.Helper()
	info, err := os.Stat(filepath.Join(r.dir, name))
	if err != nil {
		r.t.Fatal(err)
	}
	return info.Mode().Perm()
}

type registriesFile struct {
	Mirrors map[string]any `yaml:"mirrors"`
	Configs map[string]struct {
		Auth struct {
			Username string `yaml:"username"`
			Password string `yaml:"password"`
		} `yaml:"auth"`
	} `yaml:"configs"`
}

// Every cluster pulls our images, the Platform included.
func TestRegistryAuthGivesEveryNodeCredentialsForOurRegistryHostOnly(t *testing.T) {
	r := newRegistryRun(t, pullToken)

	out, err := r.wire(nil, "registry-auth")

	if err != nil {
		t.Fatalf("registry-auth: %v\n%s", err, out)
	}
	for _, id := range []string{"platform", "w1", "w2"} {
		file := "nodes/" + id + "/registries.yaml"
		var got registriesFile
		if err := yaml.Unmarshal([]byte(r.read(file)), &got); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		auth := got.Configs["ghcr.io"].Auth
		if auth.Username != "example-user" || auth.Password != pullToken {
			t.Errorf("%s: ghcr.io auth: username %q, password matches %v", id, auth.Username, auth.Password == pullToken)
		}
		if len(got.Configs) != 1 || got.Mirrors != nil {
			t.Errorf("%s: the file must configure ghcr.io and nothing else (%d configs, mirrors %v)", id, len(got.Configs), got.Mirrors)
		}
		if mode := r.mode(file); mode != 0o600 {
			t.Errorf("%s: registries.yaml mode = %o, want 600", id, mode)
		}
		if n := strings.Count(r.read("restarts.log"), id+" restart k3s"); n != 1 {
			t.Errorf("%s: k3s restarts = %d, want 1:\n%s", id, n, r.read("restarts.log"))
		}
	}
}

func TestRegistryAuthSendsTheTokenOnlyOnStdin(t *testing.T) {
	r := newRegistryRun(t, pullToken)

	out, err := r.wire(nil, "registry-auth")

	if err != nil {
		t.Fatalf("registry-auth: %v\n%s", err, out)
	}
	if strings.Contains(out, pullToken) {
		t.Error("the output prints the token")
	}
	if strings.Contains(r.read("ssh.log"), pullToken) {
		t.Error("the token is part of an ssh command line")
	}
}

func TestRegistryAuthOverwritesAWiderModeFile(t *testing.T) {
	r := newRegistryRun(t, pullToken)
	file := "nodes/w1/registries.yaml"
	if err := os.WriteFile(filepath.Join(r.dir, file), []byte("old: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := r.wire(nil, "registry-auth", "w1")

	if err != nil {
		t.Fatalf("registry-auth w1: %v\n%s", err, out)
	}
	if mode := r.mode(file); mode != 0o600 {
		t.Errorf("registries.yaml mode = %o, want 600", mode)
	}
	if got := r.read("restarts.log"); got != "w1 restart k3s\n" {
		t.Errorf("only w1 was named, restarts:\n%s", got)
	}
}

func TestRegistryAuthRestartsK3sOnlyWhenTheFileChanges(t *testing.T) {
	r := newRegistryRun(t, pullToken)

	for _, step := range []struct {
		token    string
		restarts int
	}{{pullToken, 1}, {pullToken, 1}, {"ghp_RotatedToken", 2}} {
		if err := os.WriteFile(r.tokenFile, []byte(step.token), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := r.wire(nil, "registry-auth", "w1"); err != nil {
			t.Fatalf("registry-auth: %v\n%s", err, out)
		}
		if n := strings.Count(r.read("restarts.log"), "restart k3s"); n != step.restarts {
			t.Errorf("restarts = %d, want %d", n, step.restarts)
		}
	}
}

// The file is already in place after a failed restart, but k3s has not read it.
func TestRegistryAuthRestartsAgainAfterAFailedRestart(t *testing.T) {
	r := newRegistryRun(t, pullToken)
	failing := filepath.Join(r.dir, "restart-fails")
	if err := os.WriteFile(failing, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := r.wire(nil, "registry-auth", "w1"); err == nil {
		t.Fatalf("registry-auth succeeded although k3s did not restart:\n%s", out)
	}
	if err := os.Remove(failing); err != nil {
		t.Fatal(err)
	}

	out, err := r.wire(nil, "registry-auth", "w1")

	if err != nil {
		t.Fatalf("registry-auth: %v\n%s", err, out)
	}
	if n := strings.Count(r.read("restarts.log"), "restart k3s"); n != 2 {
		t.Errorf("restarts = %d, want 2 (the failed one and the retry)", n)
	}
}

func TestRegistryAuthRefusesBadInputBeforeTouchingANode(t *testing.T) {
	tests := []struct {
		name  string
		token string
		env   []string
		want  string
	}{
		{"no token file", "", nil, "cannot read the registry token file"},
		{"two lines in the token file", pullToken + "\nsecond", nil, "must hold one token"},
		{"a quote in the token", `ghp_a"b`, nil, "must hold one token"},
		{"no image registry", pullToken, []string{"MINERVA_IMAGE_REGISTRY="}, "set MINERVA_IMAGE_REGISTRY"},
		{"another account's namespace", pullToken, []string{"MINERVA_IMAGE_REGISTRY=ghcr.io/minerva"}, "belongs to another account"},
		{"no registry host", pullToken, []string{"MINERVA_IMAGE_REGISTRY=someone/minerva"}, "must start with a registry host"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRegistryRun(t, tt.token)

			out, err := r.wire(tt.env, "registry-auth")

			if err == nil || !strings.Contains(out, tt.want) {
				t.Errorf("err = %v, output lacks %q:\n%s", err, tt.want, out)
			}
			if got := r.read("ssh.log"); got != "" {
				t.Errorf("a node was touched:\n%s", got)
			}
			if tt.token != "" && strings.Contains(out, strings.Split(tt.token, "\n")[0]) {
				t.Error("the output prints the token")
			}
		})
	}
}

func TestRegistryAuthRejectsAnUnknownCluster(t *testing.T) {
	r := newRegistryRun(t, pullToken)

	out, err := r.wire(nil, "registry-auth", "w9")

	if err == nil || !strings.Contains(out, "no cluster w9") {
		t.Errorf("err = %v, output:\n%s", err, out)
	}
	if got := r.read("ssh.log"); got != "" {
		t.Errorf("a node was touched:\n%s", got)
	}
}

// Without the variable the nodes would run whatever the account that owns the default namespace
// publishes under our image names.
func TestValuesAndPreHelmRequireOurOwnImageRegistry(t *testing.T) {
	for _, step := range []string{"values", "pre-helm"} {
		for name, registry := range map[string]string{"unset": "", "another account's": "ghcr.io/minerva"} {
			t.Run(step+"/"+name, func(t *testing.T) {
				r := newRegistryRun(t, pullToken)

				out, err := r.wire([]string{"MINERVA_IMAGE_REGISTRY=" + registry}, step)

				if err == nil || !strings.Contains(out, "MINERVA_IMAGE_REGISTRY") {
					t.Errorf("err = %v, output:\n%s", err, out)
				}
				if got := r.read("ssh.log"); got != "" {
					t.Errorf("a node was touched:\n%s", got)
				}
			})
		}
	}
}

// The nodes must be able to pull before the first helmfile; trust restarts k3s too.
func TestPreHelmSetsUpRegistryAuth(t *testing.T) {
	mustRead(t, "wire.sh")
	out, err := exec.Command("bash", "-c", `. ./wire.sh
load_outputs() { :; }
require_registry_auth() { echo require; }
step_kubeconfigs() { echo kubeconfigs; }
step_trust() { echo trust; }
step_registry_auth() { echo registry-auth "$#"; }
step_values() { echo values; }
step_secrets() { echo secrets; }
main pre-helm`).CombinedOutput()

	want := "require\nkubeconfigs\ntrust\nregistry-auth 0\nvalues\nsecrets\n"
	if err != nil || string(out) != want {
		t.Errorf("pre-helm ran %q (%v), want %q", out, err, want)
	}
}
