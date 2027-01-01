package stackvalues

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Helm installs a chart's crds/ on the first install only. A Traefik chart bump therefore leaves the
// cluster's CRDs behind, and a Middleware field the new Traefik or the orchestrator uses can be
// pruned without a word. stack.sh brings them up to date before it upgrades the traefik release.
func TestStackShUpdatesTheTraefikCRDsBeforeTheTraefikRelease(t *testing.T) {
	// Arrange
	script, err := os.ReadFile("../stack.sh")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)\npre_install_traefik\(\) \{\n(.*?)\n\}\n`).FindSubmatch(script)
	if m == nil {
		t.Fatal("stack.sh has no pre_install_traefik")
	}

	// Act
	body := string(m[1])

	// Assert
	const apply = `deploy/cluster/traefik-crds/apply.sh`
	if !strings.Contains(body, apply) {
		t.Errorf("pre_install_traefik does not run %s: a chart bump would leave the old Traefik CRDs in the cluster", apply)
	}
	if _, err := os.Stat("../../../cluster/traefik-crds/apply.sh"); err != nil {
		t.Errorf("%s: %v", apply, err)
	}
}
