package projectrepo_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

// ADR-0147: a cluster that never took a Project can be taken out of the
// registry, such as one whose first join failed.

func TestClusterRemove_TakesAStandbyClusterOutOfTheRegistry(t *testing.T) {
	ctx := context.Background()
	clusters := newClusters(t)
	mustRegister(t, clusters, newCluster("w1"))
	mustRegister(t, clusters, newCluster("w2"))

	if err := clusters.Remove(ctx, "w1"); err != nil {
		t.Fatalf("remove: %v", err)
	}

	if _, err := clusters.Get(ctx, "w1"); !errors.Is(err, projectrepo.ErrNotFound) {
		t.Errorf("get w1 = %v, want ErrNotFound", err)
	}
	mustGet(t, clusters, "w2")
}

func TestClusterRemove_RefusesAClusterThatHasLeftStandby(t *testing.T) {
	for name, state := range map[string]projectrepo.ClusterState{
		"ACTIVE": projectrepo.ClusterActive, "DRAINING": projectrepo.ClusterDraining,
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			clusters := newClusters(t)
			mustRegister(t, clusters, newCluster("w1"))
			verifyCluster(t, clusters, "w1")
			if _, err := clusters.SetState(ctx, "w1", state); err != nil {
				t.Fatalf("set state: %v", err)
			}

			err := clusters.Remove(ctx, "w1")

			if !errors.Is(err, projectrepo.ErrClusterNotRemovable) {
				t.Errorf("remove = %v, want ErrClusterNotRemovable", err)
			}
			mustGet(t, clusters, "w1")
		})
	}
}

func TestClusterRemove_RefusesAClusterAProjectRefersTo(t *testing.T) {
	// Arrange: a state that the API cannot make, so the foreign key is what
	// keeps the row.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	clusters := projectrepo.NewClusterRepository(pool)
	mustRegister(t, clusters, newCluster("w1"))
	if _, err := pool.Exec(ctx, `INSERT INTO projects (name, created_by, organization_id, cluster_id)
		VALUES ('p', 'u1', 'o1', 'w1')`); err != nil {
		t.Fatalf("insert project: %v", err)
	}

	err := clusters.Remove(ctx, "w1")

	if !errors.Is(err, projectrepo.ErrClusterNotRemovable) {
		t.Errorf("remove = %v, want ErrClusterNotRemovable", err)
	}
	mustGet(t, clusters, "w1")
}

func TestClusterRemove_AnUnknownClusterIsNotFound(t *testing.T) {
	if err := newClusters(t).Remove(context.Background(), "nope"); !errors.Is(err, projectrepo.ErrNotFound) {
		t.Errorf("remove = %v, want ErrNotFound", err)
	}
}
