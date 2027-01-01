package k3snode

import (
	"os"
	"regexp"
	"testing"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// The versions create installs are the dev cluster's (ADR-0089) and the Vultr environment's, so a
// bug that shows in one shows in the others.
func TestVersionsAreTheDevClustersAndTheVultrEnvironments(t *testing.T) {
	env := readFile(t, "../../deploy/dev/cluster/versions.env")
	for name, want := range map[string]string{"CILIUM_VERSION": CiliumVersion, "GVISOR_RELEASE": GVisorRelease} {
		got := regexp.MustCompile(`(?m)^` + name + `=(.*)$`).FindStringSubmatch(env)
		if got == nil || got[1] != want {
			t.Errorf("%s: versions.env has %v, k3snode has %q", name, got, want)
		}
	}
	variables := readFile(t, "../../deploy/infra/vultr/variables.tf")
	got := regexp.MustCompile(`variable "k3s_version" \{[^}]*default\s*=\s*"([^"]*)"`).FindStringSubmatch(variables)
	if got == nil || got[1] != K3sVersion {
		t.Errorf("k3s_version: variables.tf has %v, k3snode has %q", got, K3sVersion)
	}
}
