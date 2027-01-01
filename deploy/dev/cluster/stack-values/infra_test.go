package stackvalues

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The host-run dev stack (make dev) runs the services on the host but still needs the cluster's
// CRDs, Traefik and Flagger. `stack.sh infra` installs just those releases and `up.sh` calls it,
// so a fresh `make dev-cluster-up` is enough. These tests keep that list in step with the manifest.

var infraReleasesPattern = regexp.MustCompile(`(?m)^INFRA_RELEASES="([^"]*)"`)

func readClusterFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(b)
}

func infraReleases(t *testing.T) []string {
	t.Helper()
	m := infraReleasesPattern.FindStringSubmatch(readClusterFile(t, "stack.sh"))
	if m == nil {
		t.Fatal(`stack.sh must define INFRA_RELEASES="..." (the releases of the cluster base for the host-run stack)`)
	}
	return strings.Fields(m[1])
}

func TestInfraReleasesAreInTheManifestInInstallOrder(t *testing.T) {
	// Arrange
	pos := map[string]int{}
	for i, r := range loadReleases(t) {
		pos[r.name] = i
	}

	// Act
	infra := infraReleases(t)

	// Assert
	if len(infra) == 0 {
		t.Fatal("INFRA_RELEASES is empty")
	}
	last := -1
	for _, name := range infra {
		p, ok := pos[name]
		if !ok {
			t.Errorf("INFRA_RELEASES names %q, which is not in %s", name, manifestFile)
			continue
		}
		if p <= last {
			t.Errorf("INFRA_RELEASES must follow the install order of %s: %q comes too early", manifestFile, name)
		}
		last = p
	}
}

func TestInfraReleasesCoverWhatTheHostRunStackNeeds(t *testing.T) {
	// Arrange
	got := map[string]bool{}
	for _, name := range infraReleases(t) {
		got[name] = true
	}

	// Act & Assert: the CRDs the Orchestrator reconciles, Traefik (apps / fninternal entryPoints and the
	// Function gateway) and Flagger (Canary rollouts).
	for _, want := range []string{"paas-crds", "traefik", "flagger"} {
		if !got[want] {
			t.Errorf("INFRA_RELEASES must include %q", want)
		}
	}
	// The host-run stack brings its own zot, SeaweedFS and services: none of these belong in the base.
	for _, unwanted := range []string{"zot", "registry-admin", "orchestrator", "iam-admin", "hydra"} {
		if got[unwanted] {
			t.Errorf("INFRA_RELEASES must not include %q", unwanted)
		}
	}
}

func TestStackShHasAnInfraCommand(t *testing.T) {
	// Arrange
	script := readClusterFile(t, "stack.sh")

	// Act & Assert
	if !regexp.MustCompile(`(?m)^\s*infra\) infra ;;`).MatchString(script) {
		t.Error("stack.sh must dispatch an `infra` command")
	}
}

func TestUpShInstallsTheInfraReleases(t *testing.T) {
	// Arrange
	script := readClusterFile(t, "up.sh")

	// Act & Assert
	if !strings.Contains(script, `"$HERE/stack.sh" infra`) {
		t.Error("up.sh must run `stack.sh infra` so a fresh dev cluster has the CRDs, Traefik and Flagger")
	}
}

// A second workload cluster (ADR-0097) must tell its ServiceAccount tokens apart from the first
// one's: kind's default issuer is the same for every cluster, so (issuer, subject) would collide.
func TestUpShGivesEachExtraClusterItsOwnServiceAccountIssuer(t *testing.T) {
	// Arrange
	script := readClusterFile(t, "up.sh")

	// Act & Assert
	if !strings.Contains(script, "service-account-issuer") {
		t.Error("up.sh must set the API server's service-account-issuer for clusters other than the default one")
	}
	if !strings.Contains(script, "kind-$CLUSTER.yaml") {
		t.Error("up.sh must write one kind config per cluster, not a shared kind.yaml that a second cluster overwrites")
	}
}

// Two kind clusters on one docker network must not share a Pod or Service CIDR: with kind's defaults
// the Platform's Cilium mislearned a wl2 Pod's tunnel endpoint and VXLAN never reached the worker.
func TestUpShGivesEachExtraClusterItsOwnPodAndServiceSubnet(t *testing.T) {
	// Arrange
	script := readClusterFile(t, "up.sh")
	wl2 := readClusterFile(t, "stack-values/clusters/wl2/orchestrator.yaml")

	// Act & Assert
	for _, key := range []string{"podSubnet", "serviceSubnet"} {
		if !strings.Contains(script, key) {
			t.Errorf("up.sh must set networking.%s for clusters other than the default one", key)
		}
	}
	for _, cidr := range []string{"10.245.0.0/16", "10.97.0.0/16"} {
		if !strings.Contains(script, cidr) {
			t.Errorf("up.sh must default the extra cluster's subnet to %s", cidr)
		}
		if !strings.Contains(wl2, cidr) {
			t.Errorf("wl2 orchestrator must deny Environment egress to its own CIDR %s", cidr)
		}
	}
}

// The workload-only cluster has no Platform: no SeaweedFS (storage.sh) and no .env rewrite
// (workload-identity.sh, which registers the *default* cluster).
func TestUpShSkipsPlatformSetupForAWorkloadOnlyCluster(t *testing.T) {
	// Arrange
	script := readClusterFile(t, "up.sh")

	// Act & Assert
	if !strings.Contains(script, "DEV_CLUSTER_ROLE") {
		t.Fatal("up.sh must take DEV_CLUSTER_ROLE=workload for a cluster that is not the Platform")
	}
	re := regexp.MustCompile(`(?s)DEV_CLUSTER_ROLE.*?workload.*?storage\.sh`)
	if !re.MatchString(script) {
		t.Error("storage.sh must be guarded by the cluster role")
	}
}
