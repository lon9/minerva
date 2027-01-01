package join_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
)

// A node with a public address is added to a joined cluster by joining it
// again with the address in its config file (RUNBOOK, "Adding a node").
func TestRun_ARerunWithAnotherAddressLimitsItEverywhere(t *testing.T) {
	f := newFixture(t)
	w2 := f.addConnected(t)
	f.passed(t)

	f.cfg.PublicAddresses = clusterconfig.PublicAddresses{List: []string{"192.0.2.10", "192.0.2.11"}}
	f.passed(t)

	want := strings.TrimSuffix(joinedLimits, "]") + `,{"cidr":"192.0.2.11/32","ports":[80,443]}]`
	sameJSON(t, liveEnv(t, w2.cluster, limitsEnv), want)
	// The joined cluster gets its own limits from the values its helmfile reads.
	generated, err := os.ReadFile(filepath.Join(f.cfg.ValuesDir, "w3", "generated", "orchestrator.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(generated), "192.0.2.11/32") {
		t.Errorf("w3's orchestrator values do not limit the new address:\n%s", generated)
	}
}

// Taking an address away is not done by a rerun alone: the other clusters
// still limit it.
func TestRun_ARerunWithoutAnAddressIsRefused(t *testing.T) {
	f := newFixture(t)
	f.addConnected(t)
	f.cfg.PublicAddresses = clusterconfig.PublicAddresses{List: []string{"192.0.2.10", "192.0.2.11"}}
	f.passed(t)
	f.world.changes = nil

	f.cfg.PublicAddresses = clusterconfig.PublicAddresses{List: []string{"192.0.2.10"}}

	f.refused(t, "guard.orchestrators", "192.0.2.11/32")
}

// With no other cluster to compare with, what the joining cluster itself runs
// is what shows that an address was taken out of its config file.
func TestRun_ARerunKeepsTheLimitsTheJoiningClusterRuns(t *testing.T) {
	f := newFixture(t)
	f.cfg.PublicAddresses = clusterconfig.PublicAddresses{List: []string{"192.0.2.10", "192.0.2.11"}}
	f.passed(t)
	f.world.changes = nil

	f.cfg.PublicAddresses = clusterconfig.PublicAddresses{List: []string{"192.0.2.10"}}

	f.refused(t, "guard.orchestrators", "cluster w3", "192.0.2.11/32")
}

// A second orchestrator leaves it open which limits run.
func TestRun_RefusesAJoiningClusterWhoseRunningLimitsCannotBeRead(t *testing.T) {
	f := newFixture(t)
	f.target.getErr = errors.New("the apiserver does not answer")

	f.refused(t, "guard.orchestrators", "cluster w3", "does not answer")
}
