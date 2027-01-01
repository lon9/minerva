package wire_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runWaitNodeReady runs wire.sh's wait_node_ready against a fake kubectl that fails `failures`
// times (as `kubectl wait --all` does while no node is registered yet) and then succeeds.
func runWaitNodeReady(t *testing.T, failures string) (string, string, error) {
	t.Helper()
	mustRead(t, "wire.sh") // so that the test cache sees edits (render() explains)
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	fake := "#!/bin/sh\necho \"$*\" >>" + calls + "\n[ \"$(wc -l <" + calls + ")\" -gt " + failures +
		" ] && exit 0\necho 'error: no matching resources found' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "kubectl"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", `. ./wire.sh; STATE=/nonexistent; wait_node_ready w2`)
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"),
		"MINERVA_MC_NODE_WAIT_TRIES=3", "MINERVA_MC_NODE_WAIT_DELAY=0")
	out, err := cmd.CombinedOutput()
	log, _ := os.ReadFile(calls)
	return string(out), string(log), err
}

// cloud-init reports done while k3s is still installing Cilium (seen on the first real boot).
func TestWaitNodeReadyRetriesUntilTheNodeIsReady(t *testing.T) {
	out, calls, err := runWaitNodeReady(t, "2")

	if err != nil {
		t.Fatalf("wait_node_ready: %v\n%s", err, out)
	}
	if got := strings.Count(calls, "wait --for=condition=Ready node --all"); got != 3 {
		t.Errorf("kubectl wait calls = %d, want 3:\n%s", got, calls)
	}
}

func TestWaitNodeReadyFailsWhenTheNodeNeverBecomesReady(t *testing.T) {
	out, _, err := runWaitNodeReady(t, "99")

	if err == nil || !strings.Contains(out, "w2: the node did not become Ready") {
		t.Errorf("err = %v, output:\n%s", err, out)
	}
}

func TestKubeconfigsStepWaitsForTheNode(t *testing.T) {
	mustRead(t, "wire.sh")
	cmd := exec.Command("bash", "-c", `. ./wire.sh; declare -f step_kubeconfigs`)
	out, err := cmd.CombinedOutput()

	if err != nil || !strings.Contains(string(out), `wait_node_ready "$id"`) {
		t.Errorf("step_kubeconfigs does not wait for the node: %v\n%s", err, out)
	}
}

// runWaitCloudInit runs wait_cloud_init against a fake ssh that exits `code` for the first
// `failures` calls and then succeeds.
func runWaitCloudInit(t *testing.T, failures, code string) (string, int, error) {
	t.Helper()
	mustRead(t, "wire.sh")
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	fake := "#!/bin/sh\necho \"$*\" >>" + calls + "\n[ \"$(wc -l <" + calls + ")\" -gt " + failures + " ] && exit 0\nexit " + code + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", `. ./wire.sh; STATE=/nonexistent; wait_cloud_init w2`)
	cmd.Env = append(os.Environ(), "MINERVA_MC_SSH="+filepath.Join(dir, "ssh"),
		"MINERVA_MC_NODE_WAIT_TRIES=3", "MINERVA_MC_NODE_WAIT_DELAY=0")
	out, err := cmd.CombinedOutput()
	log, _ := os.ReadFile(calls)
	return string(out), strings.Count(string(log), "cloud-init status --wait"), err
}

// A node added a moment ago does not answer SSH yet (exit 255), which says nothing of cloud-init.
func TestWaitCloudInitRetriesWhileSSHDoesNotAnswer(t *testing.T) {
	out, calls, err := runWaitCloudInit(t, "2", "255")

	if err != nil || calls != 3 {
		t.Errorf("err = %v, calls = %d, want 3:\n%s", err, calls, out)
	}
}

func TestWaitCloudInitStopsAtOnceWhenCloudInitFailed(t *testing.T) {
	out, calls, err := runWaitCloudInit(t, "99", "1")

	if err == nil || calls != 1 || !strings.Contains(out, "w2: cloud-init failed") {
		t.Errorf("err = %v, calls = %d, output:\n%s", err, calls, out)
	}
}

func TestWaitCloudInitSaysWhenSSHNeverAnswered(t *testing.T) {
	out, calls, err := runWaitCloudInit(t, "99", "255")

	if err == nil || calls != 3 || !strings.Contains(out, "w2: SSH did not answer") {
		t.Errorf("err = %v, calls = %d, output:\n%s", err, calls, out)
	}
}

func TestKubeconfigsStepWaitsForCloudInit(t *testing.T) {
	mustRead(t, "wire.sh")
	out, err := exec.Command("bash", "-c", `. ./wire.sh; declare -f step_kubeconfigs`).CombinedOutput()

	if err != nil || !strings.Contains(string(out), `wait_cloud_init "$id"`) {
		t.Errorf("step_kubeconfigs does not wait for cloud-init: %v\n%s", err, out)
	}
}
