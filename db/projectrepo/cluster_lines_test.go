package projectrepo_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

// ADR-0146 section 1: the placement line stops new Projects, the reservation
// line (capacity_units, and function_capacity for Functions) refuses growth.

type linesFixture struct {
	projects *projectrepo.ProjectRepository
	clusters *projectrepo.ClusterRepository
	quotas   *projectrepo.QuotaRepository
}

func newLinesFixture(t *testing.T) linesFixture {
	t.Helper()
	pool := dbtest.NewPostgres(t)
	return linesFixture{
		projects: projectrepo.NewProjectRepository(pool),
		clusters: projectrepo.NewClusterRepository(pool),
		quotas:   projectrepo.NewQuotaRepository(pool),
	}
}

func (f linesFixture) create(t *testing.T, name string) projectrepo.Project {
	t.Helper()
	p, err := f.projects.Create(context.Background(), name, "user-1", "org-1")
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	return p
}

func (f linesFixture) reserve(t *testing.T, projectID, kind string, delta int) {
	t.Helper()
	if _, err := f.quotas.Reserve(context.Background(), projectID, kind, delta); err != nil {
		t.Fatalf("reserve %d %s: %v", delta, kind, err)
	}
}

func TestClusterLines_SeededDefaultClusterHasTheProvisionalLines(t *testing.T) {
	f := newLinesFixture(t)

	got, err := f.clusters.Get(context.Background(), defaultClusterID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}

	if got.PlacementUnits != 40000 || got.CapacityUnits != 50000 || got.FunctionPlacement != 2400 || got.FunctionCapacity != 3000 {
		t.Fatalf("lines = %d/%d, functions %d/%d; want 40000/50000 and 2400/3000",
			got.PlacementUnits, got.CapacityUnits, got.FunctionPlacement, got.FunctionCapacity)
	}
}

func TestClusterLines_ThePlacementLineStopsNewProjectsButNotExistingReservations(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newLinesFixture(t)
	upsertCluster(t, f.clusters, projectrepo.Cluster{ID: defaultClusterID, State: projectrepo.ClusterActive, PlacementUnits: 3, CapacityUnits: 5})
	first := f.create(t, "p1")
	f.reserve(t, first.ID, projectrepo.QuotaKindApplication, 3)

	// Act: the cluster is at its placement line.
	_, createErr := f.projects.Create(ctx, "p2", "user-1", "org-1")
	_, growErr := f.quotas.Reserve(ctx, first.ID, projectrepo.QuotaKindApplication, 2)
	_, overErr := f.quotas.Reserve(ctx, first.ID, projectrepo.QuotaKindApplication, 1)

	// Assert
	if !errors.Is(createErr, projectrepo.ErrNoClusterCapacity) {
		t.Errorf("create at the placement line: err = %v, want ErrNoClusterCapacity", createErr)
	}
	if growErr != nil {
		t.Errorf("reserve past the placement line, up to the reservation line: %v", growErr)
	}
	if !errors.Is(overErr, projectrepo.ErrClusterFull) {
		t.Errorf("reserve past the reservation line: err = %v, want ErrClusterFull", overErr)
	}
}

func TestClusterLines_TheFunctionCapacityRefusesFunctionsOnly(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newLinesFixture(t)
	upsertCluster(t, f.clusters, projectrepo.Cluster{ID: defaultClusterID, State: projectrepo.ClusterActive,
		CapacityUnits: 100, FunctionPlacement: 2, FunctionCapacity: 3})
	a := f.create(t, "a")
	b := f.create(t, "b")
	f.reserve(t, a.ID, projectrepo.QuotaKindFunction, 2)

	// Act: the cap is the cluster's, shared by every Project on it.
	_, overErr := f.quotas.Reserve(ctx, b.ID, projectrepo.QuotaKindFunction, 2)
	_, upToErr := f.quotas.Reserve(ctx, b.ID, projectrepo.QuotaKindFunction, 1)
	_, appErr := f.quotas.Reserve(ctx, b.ID, projectrepo.QuotaKindApplication, 10)
	_, dbErr := f.quotas.Reserve(ctx, b.ID, projectrepo.QuotaKindDatabase, 10)
	_, returnErr := f.quotas.Reserve(ctx, a.ID, projectrepo.QuotaKindFunction, -1)
	_, afterReturnErr := f.quotas.Reserve(ctx, b.ID, projectrepo.QuotaKindFunction, 1)

	// Assert
	if !errors.Is(overErr, projectrepo.ErrClusterFull) {
		t.Errorf("reserve over the Function capacity: err = %v, want ErrClusterFull", overErr)
	}
	for name, err := range map[string]error{
		"functions up to the capacity": upToErr, "applications": appErr, "databases": dbErr,
		"return": returnErr, "functions after a return": afterReturnErr,
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestClusterLines_TheUnitsCapacityStillRefusesFunctions(t *testing.T) {
	ctx := context.Background()
	f := newLinesFixture(t)
	upsertCluster(t, f.clusters, projectrepo.Cluster{ID: defaultClusterID, State: projectrepo.ClusterActive, CapacityUnits: 3, FunctionCapacity: 100})
	a := f.create(t, "a")
	f.reserve(t, a.ID, projectrepo.QuotaKindApplication, 3)

	_, err := f.quotas.Reserve(ctx, a.ID, projectrepo.QuotaKindFunction, 1)

	if !errors.Is(err, projectrepo.ErrClusterFull) {
		t.Fatalf("err = %v, want ErrClusterFull", err)
	}
}

func TestClusterLines_ReachingTheFunctionPlacementSendsNewProjectsToTheNextCluster(t *testing.T) {
	// Arrange
	f := newLinesFixture(t)
	upsertCluster(t, f.clusters, projectrepo.Cluster{ID: defaultClusterID, State: projectrepo.ClusterActive,
		CapacityUnits: 100, FunctionPlacement: 2, FunctionCapacity: 3})
	upsertCluster(t, f.clusters, projectrepo.Cluster{ID: "cluster-b", State: projectrepo.ClusterActive, CapacityUnits: 100})
	first := f.create(t, "p1")
	f.reserve(t, first.ID, projectrepo.QuotaKindFunction, 1)
	below := f.create(t, "p2")

	// Act
	f.reserve(t, first.ID, projectrepo.QuotaKindFunction, 1)
	atLine := f.create(t, "p3")

	// Assert
	if below.ClusterID != defaultClusterID {
		t.Errorf("below the Function placement line: cluster = %q, want default", below.ClusterID)
	}
	if atLine.ClusterID != "cluster-b" {
		t.Errorf("at the Function placement line: cluster = %q, want cluster-b", atLine.ClusterID)
	}
}

func TestClusterLines_TheDatabaseRefusesAPlacementLineAboveItsReservationLine(t *testing.T) {
	tests := []struct {
		name    string
		cluster projectrepo.Cluster
	}{
		{"units", projectrepo.Cluster{PlacementUnits: 11, CapacityUnits: 10, FunctionPlacement: 1, FunctionCapacity: 1}},
		{"functions", projectrepo.Cluster{PlacementUnits: 1, CapacityUnits: 10, FunctionPlacement: 3, FunctionCapacity: 2}},
		{"negative placement", projectrepo.Cluster{PlacementUnits: -1, CapacityUnits: 10, FunctionPlacement: 1, FunctionCapacity: 1}},
		{"negative function placement", projectrepo.Cluster{PlacementUnits: 1, CapacityUnits: 10, FunctionPlacement: -1, FunctionCapacity: 1}},
	}
	f := newLinesFixture(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.cluster
			c.ID, c.Arch, c.State = "cluster-b", "amd64", projectrepo.ClusterActive

			err := f.clusters.Register(context.Background(), c)

			if err == nil {
				t.Fatalf("register %+v succeeded, want a constraint violation", c)
			}
		})
	}
}
