package values

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// renderDedicatedLayers is renderLayers for the separated layout (ADR-0149, ADR-0150): the
// Platform, w1, and the dedicated Storage and NATS clusters, as wire.sh step_values renders them.
func renderDedicatedLayers(t *testing.T) string {
	t.Helper()
	openInputs(t)
	if _, err := os.ReadFile("../wire/data.sh"); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	script := `set -euo pipefail
. ../wire/lib.sh
MC_STORAGE_ID=storage MC_STORAGE_IP=203.0.113.5 MC_NATS_ID=nats MC_NATS_IP=203.0.113.6
mc_render_shared "$1" ` + testDomain + ` ` + testRegistry + ` ` + testTag + `
mc_render_cluster platform "$1/cluster/platform" ` + testDomain + ` amd64 w1=amd64=https://issuer-w1
MC_EGRESS_PORT_LIMITS=$(mc_egress_port_limits 203.0.113.1 203.0.113.2) mc_render_cluster w1 "$1/cluster/w1" ` + testDomain + ` amd64
mc_render_data_cluster storage storage "$1/cluster/storage" 203.0.113.1/32 203.0.113.2/32
mc_render_data_cluster nats nats "$1/cluster/nats" 203.0.113.1/32 203.0.113.2/32`
	if msg, err := exec.Command("bash", "-c", script, "bash", out).CombinedOutput(); err != nil {
		t.Fatalf("render the values: %v\n%s", err, msg)
	}
	return out
}

func TestEveryReleaseOfTheSeparatedLayoutRendersWithoutAKindOnlyValue(t *testing.T) {
	layers := renderDedicatedLayers(t)
	for cluster, manifest := range map[string]string{
		"platform": "releases-platform.tsv", "w1": "releases-workload.tsv",
		"storage": "releases-storage.tsv", "nats": "releases-nats.tsv",
	} {
		for _, r := range releasesOf(t, manifest) {
			if cluster == "platform" && r.Name == "nats-tenant" {
				continue // skipped by the helmfile (MINERVA_DEDICATED_NATS_CLUSTER)
			}
			t.Run(cluster+"/"+r.Name, func(t *testing.T) {
				t.Parallel()
				// Act
				out, err := template(t, layers, cluster, r)

				// Assert
				if err != nil {
					t.Fatalf("helm template: %v\n%s", err, out)
				}
				for what, pattern := range kindOnly {
					for line := range strings.Lines(out) {
						if trimmed := strings.TrimSpace(line); !strings.HasPrefix(trimmed, "#") && pattern.MatchString(line) {
							t.Errorf("%s survived: %s", what, trimmed)
							break
						}
					}
				}
				// The Storage and NATS clusters get no pull credentials for our registry (wire.sh
				// registry-auth leaves them out), so they must run upstream images only.
				if (cluster == "storage" || cluster == "nats") && strings.Contains(out, testRegistry+"/") {
					t.Errorf("%s/%s names one of our private images", cluster, r.Name)
				}
				// Nothing on the Platform may still reach for its own SeaweedFS.
				if cluster == "platform" && strings.Contains(out, "seaweedfs-s3.paas-storage") {
					t.Errorf("platform/%s still points at the Platform's own SeaweedFS", r.Name)
				}
			})
		}
	}
}
