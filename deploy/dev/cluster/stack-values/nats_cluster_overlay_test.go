package stackvalues

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// DEV_NATS_CLUSTER puts the Tenant NATS in another kind cluster (`stack.sh nats` installs it) and
// points pubsub-admin at its client NodePort (nats-cluster-expose.yaml); the Platform stops
// installing nats-tenant. Unset, everything is as the single-cluster stack.
func runNATSOverlayScript(t *testing.T, natsCluster, body string) (state, out string) {
	t.Helper()
	state = t.TempDir()
	cmd := exec.Command("bash", "-c", `STACK_LIB_ONLY=1 . ./stack.sh && `+body)
	cmd.Dir = ".."
	cmd.Env = append(os.Environ(), "DEV_CLUSTER_STATE_DIR="+state, "DEV_NATS_CLUSTER="+natsCluster)
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", body, err, raw)
	}
	return state, string(raw)
}

func TestNATSClusterOverlayPointsPubsubAdminAtTheNATSNodePort(t *testing.T) {
	// Arrange
	const url = "nats://minerva-dev-wl2-control-plane:30422"

	// Act
	state, _ := runNATSOverlayScript(t, "minerva-dev-wl2", "write_nats_cluster_overlays")

	// Assert
	raw, err := os.ReadFile(filepath.Join(state, "stack-secrets", "overlays", "pubsub-admin", "nats-cluster.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"natsURL: " + url, "publicNATSURL: " + url} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("overlay = %q, want it to contain %q", raw, want)
		}
	}
}

func TestNATSClusterOverlayIsRemovedWhenTheOptionIsUnset(t *testing.T) {
	// Arrange
	state := t.TempDir()
	overlay := filepath.Join(state, "stack-secrets", "overlays", "pubsub-admin", "nats-cluster.yaml")
	if err := os.MkdirAll(filepath.Dir(overlay), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(overlay, []byte("config: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", `STACK_LIB_ONLY=1 . ./stack.sh && write_nats_cluster_overlays`)
	cmd.Dir = ".."
	cmd.Env = append(os.Environ(), "DEV_CLUSTER_STATE_DIR="+state, "DEV_NATS_CLUSTER=")

	// Act
	if raw, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}

	// Assert
	if _, err := os.Stat(overlay); err == nil {
		t.Error("overlay still exists without DEV_NATS_CLUSTER")
	}
}

func TestPlatformSkipsNATSTenantOnlyWhenTheNATSClusterIsSeparate(t *testing.T) {
	// Act
	_, separate := runNATSOverlayScript(t, "minerva-dev-wl2", "releases")
	_, together := runNATSOverlayScript(t, "", "releases")

	// Assert
	if strings.Contains(separate, "nats-tenant nats-tenant") {
		t.Error("nats-tenant is still a Platform release with DEV_NATS_CLUSTER set")
	}
	if !strings.Contains(together, "nats-tenant nats-tenant nats-tenant") {
		t.Error("nats-tenant is not a Platform release without DEV_NATS_CLUSTER")
	}
	if !strings.Contains(separate, "pubsub-admin pubsub-admin pubsub") {
		t.Error("pubsub-admin must stay a Platform release")
	}
}
