package projectrepo_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/clusterarch"
)

// A Project and its Environments report the architecture of the cluster the
// Project is placed on (ADR-0144), on every read and write path.
func TestProjectAndEnvironmentReads_carryTheClusterArch(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	upsertCluster(t, projectrepo.NewClusterRepository(pool),
		projectrepo.Cluster{ID: defaultClusterID, Arch: clusterarch.ARM64, State: projectrepo.ClusterActive, CapacityUnits: 100})
	projects := projectrepo.NewProjectRepository(pool)
	environments := projectrepo.NewEnvironmentRepository(pool)

	// Act
	created, err := projects.Create(ctx, "p1", "user-1", "00000000-0000-0000-0000-000000000001")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	got, err := projects.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get project: %v", err)
	}
	env, err := environments.Create(ctx, created.ID, "production", nil)
	if err != nil {
		t.Fatalf("create environment: %v", err)
	}
	gotEnv, err := environments.Get(ctx, env.ID)
	if err != nil {
		t.Fatalf("get environment: %v", err)
	}
	listed, err := environments.ListByProject(ctx, created.ID, "")
	if err != nil || len(listed) != 1 {
		t.Fatalf("list environments = %+v, %v", listed, err)
	}

	// Assert
	for path, arch := range map[string]string{
		"create project": created.ClusterArch, "get project": got.ClusterArch,
		"create environment": env.ClusterArch, "get environment": gotEnv.ClusterArch,
		"list environments": listed[0].ClusterArch,
	} {
		if arch != clusterarch.ARM64 {
			t.Errorf("%s: cluster arch = %q, want arm64", path, arch)
		}
	}
}
