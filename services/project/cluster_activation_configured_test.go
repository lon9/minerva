package project_test

import (
	"testing"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/services/project"
)

// ADR-0147: a cluster taken out of project-admin's list is being removed, so
// the automatic activation passes it over.
func TestConfiguredSpares(t *testing.T) {
	clusters := []projectrepo.Cluster{
		capacityCluster("a", projectrepo.ClusterActive, true),
		capacityCluster("leaving", projectrepo.ClusterStandby, true),
		capacityCluster("b", projectrepo.ClusterStandby, true),
	}

	got := project.ChooseStandby(activationThresholds,
		project.ConfiguredSpares([]string{"b"}, clusters), shortOfUnits())

	if got != "b" {
		t.Errorf("chose %q, want b", got)
	}
}

func TestConfiguredSpares_KeepsTheActiveClustersAndTheBundledSpare(t *testing.T) {
	// The ACTIVE clusters are the room there is, configured or not.
	clusters := []projectrepo.Cluster{
		capacityCluster("a", projectrepo.ClusterActive, true),
		capacityCluster("default", projectrepo.ClusterStandby, true),
	}

	got := project.ConfiguredSpares(nil, clusters)

	if len(got) != 2 {
		t.Errorf("kept %d clusters, want both", len(got))
	}
}
