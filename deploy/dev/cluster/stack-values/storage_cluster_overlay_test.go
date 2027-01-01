package stackvalues

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// DEV_STORAGE_CLUSTER points the Platform's S3 consumers (one global overlay) and a workload
// cluster's own endpoints (orchestrator, build-controller) at the Storage cluster's NodePort.
func runOverlayWriter(t *testing.T, storageCluster, cluster string) string {
	t.Helper()
	state := t.TempDir()
	script := `STACK_LIB_ONLY=1 . ./stack.sh && write_storage_cluster_overlays`
	cmd := exec.Command("bash", "-c", script)
	cmd.Dir = ".."
	cmd.Env = append(os.Environ(), "DEV_CLUSTER_STATE_DIR="+state, "DEV_CLUSTER_NAME="+cluster,
		"DEV_STORAGE_CLUSTER="+storageCluster)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("write_storage_cluster_overlays: %v\n%s", err, out)
	}
	return filepath.Join(state, "stack-secrets", "overlays")
}

func TestStorageClusterOverlaysPointEveryConsumerAtTheStorageNodePort(t *testing.T) {
	// Arrange
	const endpoint = "http://minerva-dev-wl2-control-plane:30833"

	// Act
	overlays := runOverlayWriter(t, "minerva-dev-wl2", "minerva-dev-wl3")

	// Assert
	for path, want := range map[string]string{
		"_global.yaml":                               "internalS3Endpoint: " + endpoint,
		"clusters/wl3/orchestrator/storage.yaml":     "endpointURL: " + endpoint,
		"clusters/wl3/build-controller/storage.yaml": "s3Endpoint: " + endpoint,
	} {
		raw, err := os.ReadFile(filepath.Join(overlays, path))
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if !strings.Contains(string(raw), want) {
			t.Errorf("%s = %q, want it to contain %q", path, raw, want)
		}
	}
}

func TestStorageClusterOverlaysAreAbsentWhenTheOptionIsUnset(t *testing.T) {
	// Act
	overlays := runOverlayWriter(t, "", "minerva-dev-wl3")

	// Assert
	if _, err := os.Stat(filepath.Join(overlays, "_global.yaml")); err == nil {
		t.Error("_global.yaml overlay exists without DEV_STORAGE_CLUSTER")
	}
}
