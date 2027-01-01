package wire_test

import (
	"archive/tar"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const threeServers = `{"platform_domain":{"value":"mc.example.com"},"layout":{"value":"combined"},
"workload_cluster_ids":{"value":[]},
"servers":{"value":[
 {"name":"n1","ssh":"root@203.0.113.1","private_ip":"10.0.0.1"},
 {"name":"n2","ssh":"root@203.0.113.2","private_ip":"10.0.0.2"},
 {"name":"n3","ssh":"root@203.0.113.3","private_ip":"10.0.0.3"}]},
"nodes":{"value":{"platform":{"role":"platform","arch":"amd64","ip":"203.0.113.1"}}}}`

// installServers runs `wire.sh install-servers` against nodes that are directories: node/<name>/state
// holds what the node says about k3s, and an installed node says it runs.
type servers struct{ dir string }

func newServers(t *testing.T) servers {
	t.Helper()
	s := servers{dir: t.TempDir()}
	for _, name := range []string{"n1", "n2", "n3"} {
		if err := os.MkdirAll(filepath.Join(s.dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
		s.set(t, name, "absent")
	}
	shim := `#!/bin/bash
set -eu
d=` + s.dir + `/$1; shift
[ "$(cat $d/state)" != unreachable ] || exit 255
echo "$(basename $d) $*" >>` + s.dir + `/calls
case "$*" in
  *minerva-k3s-state*) cat $d/state ;;
  *"tar -x"*) cat >$d/files.tar ;;
  *minerva-k3s-install*) [ ! -e $d/fail ] || exit 1; case "$*" in *SKIP_ENABLE*) ;; *) echo running >$d/state ;; esac ;;
  *server/token*) echo K10cafe::server:full ;;
  *minerva-etcd-restore*) [ ! -e $d/fail-restore ] || exit 1; echo running >$d/state ;;
  *"cat >/root/minerva-snapshot.db"*) cat >$d/snapshot.db ;;
  *readyz* | *scale* | *minerva-longhorn-node* | *"delete nodes"*) : ;;
  *) echo "unexpected: $*" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(s.dir, "ssh"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s servers) set(t *testing.T, name, state string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.dir, name, "state"), []byte(state+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (s servers) wire(t *testing.T, outputs string, args ...string) (string, error) {
	t.Helper()
	for _, f := range []string{"wire.sh", "servers.sh"} {
		mustRead(t, f)
	}
	file := filepath.Join(s.dir, "outputs.json")
	if err := os.WriteFile(file, []byte(outputs), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("./wire.sh", args...)
	cmd.Env = append(os.Environ(), "MINERVA_MC_OUTPUTS="+file, "MINERVA_MC_SSH="+filepath.Join(s.dir, "ssh"),
		"MINERVA_MC_STATE="+filepath.Join(s.dir, "wire-state"), "MINERVA_MC_NODE_WAIT_TRIES=2", "MINERVA_MC_NODE_WAIT_DELAY=0")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (s servers) installed(t *testing.T) []string {
	t.Helper()
	var names []string
	raw, _ := os.ReadFile(filepath.Join(s.dir, "calls"))
	for line := range strings.Lines(string(raw)) {
		if strings.Contains(line, "minerva-k3s-install") && !strings.Contains(line, "tar -x") {
			names = append(names, strings.Fields(line)[0])
		}
	}
	return names
}

// file is what a node was sent at path, and its mode.
func (s servers) file(t *testing.T, name, path string) (string, int64) {
	t.Helper()
	f, err := os.Open(filepath.Join(s.dir, name, "files.tar"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for r := tar.NewReader(f); ; {
		h, err := r.Next()
		if err != nil {
			t.Fatalf("%s was not sent %s: %v", name, path, err)
		}
		if "/"+h.Name == path {
			b := make([]byte, h.Size)
			if _, err := r.Read(b); err != nil && err.Error() != "EOF" {
				t.Fatal(err)
			}
			return string(b), h.Mode
		}
	}
}

func TestInstallServersStartsOneClusterAndJoinsTheOthersToIt(t *testing.T) {
	s := newServers(t)

	out, err := s.wire(t, threeServers, "install-servers")

	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := s.installed(t); !slices.Equal(got, []string{"n1", "n2", "n3"}) {
		t.Errorf("installed %v", got)
	}
	const config, token = "/etc/rancher/k3s/config.yaml", "/etc/rancher/k3s/cluster-token"
	if c, _ := s.file(t, "n1", config); !strings.Contains(c, "cluster-init: true") {
		t.Errorf("n1:\n%s", c)
	}
	for _, n := range []string{"n2", "n3"} {
		if c, _ := s.file(t, n, config); !strings.Contains(c, "server: https://10.0.0.1:6443") || strings.Contains(c, "cluster-init") {
			t.Errorf("%s:\n%s", n, c)
		}
		// The full token pins the cluster's CA: the joining server verifies whom it talks to.
		if c, mode := s.file(t, n, token); c != "K10cafe::server:full\n" || mode != 0o600 {
			t.Errorf("%s token %q mode %o", n, c, mode)
		}
	}
	first, _ := s.file(t, "n1", token)
	if len(strings.TrimSpace(first)) < 32 {
		t.Error("the first server's token is short")
	}
	if strings.Contains(out, strings.TrimSpace(first)) || strings.Contains(out, "K10cafe") {
		t.Errorf("the token is in the output:\n%s", out)
	}
	kept, err := os.Stat(filepath.Join(s.dir, "wire-state", "server-token"))
	if err != nil || kept.Mode().Perm() != 0o600 {
		t.Errorf("server-token: %v %v", kept, err)
	}
}

// k3s runs one CoreDNS, on the first server: losing that node stopped name resolution everywhere.
func TestInstallServersRunsCoreDNSOnMoreThanOneNode(t *testing.T) {
	s := newServers(t)

	out, err := s.wire(t, threeServers, "install-servers")

	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	calls := strings.Split(strings.TrimSpace(mustRead(t, filepath.Join(s.dir, "calls"))), "\n")
	scale := slices.IndexFunc(calls, func(c string) bool { return strings.Contains(c, "scale deployment/coredns --replicas=2") })
	last := slices.IndexFunc(calls, func(c string) bool { return strings.HasPrefix(c, "n3 ") && strings.Contains(c, "readyz") })
	if scale < 0 || scale < last {
		t.Errorf("CoreDNS is not scaled once every server is Ready:\n%s", strings.Join(calls, "\n"))
	}
}

// A replaced node must join, also when it is the one that started the cluster: with cluster-init it
// would become a second, empty cluster.
func TestInstallServersJoinsAReplacedFirstServerToTheRunningOnes(t *testing.T) {
	s := newServers(t)
	s.set(t, "n2", "running")
	s.set(t, "n3", "running")

	out, err := s.wire(t, threeServers, "install-servers")

	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := s.installed(t); !slices.Equal(got, []string{"n1"}) {
		t.Errorf("installed %v", got)
	}
	if c, _ := s.file(t, "n1", "/etc/rancher/k3s/config.yaml"); !strings.Contains(c, "server: https://10.0.0.2:6443") {
		t.Errorf("n1:\n%s", c)
	}
}

func TestInstallServersChangesNothingWhenANodeCannotBeJudged(t *testing.T) {
	for _, state := range []string{"unreachable", "stopped", "gibberish"} {
		t.Run(state, func(t *testing.T) {
			s := newServers(t)
			s.set(t, "n3", state)

			out, err := s.wire(t, threeServers, "install-servers")

			if err == nil || !strings.Contains(out, "n3") {
				t.Errorf("err %v:\n%s", err, out)
			}
			if got := s.installed(t); len(got) != 0 {
				t.Errorf("installed %v", got)
			}
		})
	}
}

func TestInstallServersStopsAtTheFirstServerThatFails(t *testing.T) {
	s := newServers(t)
	if err := os.WriteFile(filepath.Join(s.dir, "n2", "fail"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := s.wire(t, threeServers, "install-servers")

	if err == nil || !strings.Contains(out, "n2") {
		t.Errorf("err %v:\n%s", err, out)
	}
	if slices.Contains(s.installed(t), "n3") {
		t.Error("n3 was installed after n2 failed")
	}
}

// The layout is said, not guessed: a missing workload cluster is otherwise a mistake.
func TestAnInstallationWithoutWorkloadClustersMustSayItIsCombined(t *testing.T) {
	s := newServers(t)
	out, err := s.wire(t, strings.Replace(threeServers, `"layout":{"value":"combined"},`, "", 1), "install-servers")
	if err == nil || !strings.Contains(out, "no workload cluster") {
		t.Errorf("err %v:\n%s", err, out)
	}
}

// These wire separate clusters to each other, which one cluster has nothing of.
func TestTheStepsBetweenClustersRefuseTheCombinedLayout(t *testing.T) {
	for _, step := range []string{"secrets", "mtls", "trust"} {
		s := newServers(t)
		out, err := s.wire(t, threeServers, step)
		if err == nil || !strings.Contains(out, "combined") {
			t.Errorf("%s: err %v:\n%s", step, err, out)
		}
	}
}

func TestInstallServersPreparesTheNodesForLonghorn(t *testing.T) {
	s := newServers(t)
	if out, err := s.wire(t, threeServers, "install-servers"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	calls := mustRead(t, filepath.Join(s.dir, "calls"))
	for _, n := range []string{"n1", "n2", "n3"} {
		if !strings.Contains(calls, n+" sudo sh -c ': minerva-longhorn-node") {
			t.Errorf("%s was not prepared:\n%s", n, calls)
		}
	}
}

const fullToken = "K10cafe::server:saved"

// snapshot leaves what is kept outside a lost cluster: its token and a decrypted snapshot.
func (s servers) snapshot(t *testing.T, token, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(s.dir, "wire-state"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "wire-state", "server-token"), []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(s.dir, "etcd.db")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// A lost cluster comes back on new machines: the first server must hold the snapshot before k3s ever
// runs, and the others must not be mistaken for the nodes the snapshot remembers.
func TestInstallServersRestoresALostClusterFromASnapshot(t *testing.T) {
	// Arrange
	s := newServers(t)
	file := s.snapshot(t, fullToken, "etcd data")

	// Act
	out, err := s.wire(t, threeServers, "install-servers", "--from-snapshot", file)

	// Assert
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := mustRead(t, filepath.Join(s.dir, "n1", "snapshot.db")); got != "etcd data" {
		t.Errorf("n1 was sent %q", got)
	}
	if token, _ := s.file(t, "n1", "/etc/rancher/k3s/cluster-token"); token != fullToken+"\n" {
		t.Errorf("n1 must get the lost cluster's token, got %q", token)
	}
	calls := strings.Split(mustRead(t, filepath.Join(s.dir, "calls")), "\n")
	at := func(prefix, part string) int {
		return slices.IndexFunc(calls, func(c string) bool { return strings.HasPrefix(c, prefix) && strings.Contains(c, part) })
	}
	order := []int{at("n1 sudo env INSTALL_K3S_SKIP_ENABLE=true ", "minerva-k3s-install"), at("n1 ", "minerva-etcd-restore"),
		at("n1 ", "delete nodes --field-selector metadata.name!=n1"), at("n2 sudo env K3S_VERSION", "minerva-k3s-install")}
	if order[0] < 0 || !slices.IsSorted(order) {
		t.Errorf("want install without start, restore, stale nodes removed, then n2; got %v:\n%s", order, strings.Join(calls, "\n"))
	}
	if strings.Contains(strings.Join(calls, "\n")+out, fullToken) {
		t.Error("the token is in a command line or the output")
	}
}

func TestInstallServersRefusesASnapshotItCannotRestore(t *testing.T) {
	cases := map[string]struct {
		token, content, n3, want string
	}{
		"without the cluster's token": {"", "etcd data", "absent", "server-token"},
		"with a shortened token":      {"saved", "etcd data", "absent", "server-token"},
		"still encrypted":             {fullToken, "RCLONE\x00\x00...", "absent", "encrypted"},
		"empty":                       {fullToken, "", "absent", "snapshot"},
		"onto a running cluster":      {fullToken, "etcd data", "running", "n3 runs"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := newServers(t)
			s.set(t, "n3", c.n3)
			file := s.snapshot(t, c.token, c.content)

			out, err := s.wire(t, threeServers, "install-servers", "--from-snapshot", file)

			if err == nil || !strings.Contains(out, c.want) {
				t.Errorf("err %v, want %q:\n%s", err, c.want, out)
			}
			if got := s.installed(t); len(got) != 0 {
				t.Errorf("installed %v", got)
			}
		})
	}
}

func TestInstallServersStopsWhenTheRestoreFails(t *testing.T) {
	s := newServers(t)
	file := s.snapshot(t, fullToken, "etcd data")
	if err := os.WriteFile(filepath.Join(s.dir, "n1", "fail-restore"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := s.wire(t, threeServers, "install-servers", "--from-snapshot", file)

	if err == nil || !strings.Contains(out, "k3s-uninstall.sh") {
		t.Errorf("err %v:\n%s", err, out)
	}
	if got := s.installed(t); !slices.Equal(got, []string{"n1"}) {
		t.Errorf("installed %v after the restore failed", got)
	}
}

func TestInstallServersRejectsAnArgumentItDoesNotKnow(t *testing.T) {
	s := newServers(t)
	out, err := s.wire(t, threeServers, "install-servers", "--snapshot=x")
	if err == nil || !strings.Contains(out, "--from-snapshot") || len(s.installed(t)) != 0 {
		t.Errorf("err %v:\n%s", err, out)
	}
}
