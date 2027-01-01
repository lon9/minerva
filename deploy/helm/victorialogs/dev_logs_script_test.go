package victorialogschart

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// deploy/dev/cluster/logs.sh installs a second store for the Control Plane's logs, written by a
// collector of another name. The policy's default writer would shut that collector out.
func TestTheControlPlaneLogStoreAdmitsItsOwnCollector(t *testing.T) {
	raw, err := os.ReadFile("../../dev/cluster/logs.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := strings.ReplaceAll(string(raw), "\\\n", " ")
	var args []string
	for _, line := range strings.Split(script, "\n") {
		if !strings.HasPrefix(line, "helm upgrade --install victorialogs-cp ") {
			continue
		}
		fields := strings.Fields(line)
		for i := 0; i < len(fields)-1; i++ {
			if fields[i] == "--set" {
				if v := strings.Trim(fields[i+1], `'"`); !strings.HasPrefix(v, "image.") {
					args = append(args, "--set", v)
				}
			}
		}
	}
	if len(args) == 0 {
		t.Fatal("logs.sh no longer installs victorialogs-cp")
	}
	// The image tag is a shell variable in the script, so requiredImage stands in for it.
	peers, _ := policyFor(t, "victorialogs-cp", args...)

	if !slices.Contains(peers, "monitoring/log-collector-cp") {
		t.Errorf("victorialogs-cp does not admit log-collector-cp: %v", peers)
	}
}
