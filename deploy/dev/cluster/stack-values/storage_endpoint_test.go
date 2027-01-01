package stackvalues

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The Platform's S3 consumers take SeaweedFS's address from _global.yaml alone, so putting Storage
// in another cluster is one change. A release file that spells the address out would be left on
// the old store.
func TestPlatformS3ConsumersFollowTheGlobalStorageEndpoint(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	const moved = "https://s3.storage.example:8333"
	for _, r := range loadReleases(t) {
		switch r.name {
		case "storage-cell", "zot", "postgres", "build-admin", "build-controller", "traefik":
		default:
			continue
		}
		t.Run(r.name, func(t *testing.T) {
			raw, err := os.ReadFile(r.name + ".yaml")
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "seaweedfs-s3.paas-storage") {
				t.Errorf("%s.yaml hard-codes the SeaweedFS address; take it from _global.yaml", r.name)
			}
			args := []string{"template", r.name, "../../../helm/" + r.chart, "--namespace", r.namespace,
				"-f", "_global.yaml", "-f", r.name + ".yaml", "--set", "global.storage.internalS3Endpoint=" + moved}
			if r.name == "traefik" {
				args = append(args, "--show-only", "templates/dynamic-config.yaml")
			}
			out, err := exec.Command("helm", args...).CombinedOutput()
			if err != nil {
				t.Fatalf("helm template: %v\n%s", err, out)
			}
			if !strings.Contains(string(out), moved) {
				t.Errorf("%s ignores global.storage.internalS3Endpoint", r.name)
			}
		})
	}
}
