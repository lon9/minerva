package projectrepo_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/clusterarch"
)

// defaultClusterID is the cluster db/project/migrations/000008 seeds so the
// single-cluster minimal setup (ADR-0097) and the seeded internal Project
// have a cluster to point at.
const defaultClusterID = "default"

func TestProjectRepository_CreateAssignsSeededDefaultCluster(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	quotas := projectrepo.NewQuotaRepository(pool)

	created, err := projects.Create(ctx, "my-app", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.ClusterID != defaultClusterID {
		t.Fatalf("created.ClusterID = %q, want %q", created.ClusterID, defaultClusterID)
	}
	// ADR-0097: CreateProject reserves nothing; services reserve on demand.
	reserved, err := quotas.Reserved(ctx, created.ID, projectrepo.QuotaKindApplication)
	if err != nil {
		t.Fatalf("reserved: %v", err)
	}
	if reserved != 0 {
		t.Fatalf("reserved after create = %d, want 0", reserved)
	}
}

func TestProjectRepository_SeededInternalProjectBelongsToDefaultCluster(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)

	got, err := projects.Get(ctx, internalProjectID)
	if err != nil {
		t.Fatalf("get internal project: %v", err)
	}
	if got.ClusterID != defaultClusterID {
		t.Fatalf("internal project ClusterID = %q, want %q", got.ClusterID, defaultClusterID)
	}
}

func TestProjectRepository_CreateFillsFirstClusterBeforeNext(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	clusters := projectrepo.NewClusterRepository(pool)
	quotas := projectrepo.NewQuotaRepository(pool)

	upsertCluster(t, clusters, projectrepo.Cluster{ID: defaultClusterID, State: projectrepo.ClusterActive, CapacityUnits: 3})
	upsertCluster(t, clusters, projectrepo.Cluster{ID: "cluster-b", State: projectrepo.ClusterActive, CapacityUnits: 100})

	var got []string
	for _, name := range []string{"p1", "p2", "p3"} {
		p, err := projects.Create(ctx, name, "user-1", "org-1")
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		got = append(got, p.ClusterID)
		// p1 uses up the whole of default's capacity once it reserves.
		if name == "p1" {
			if _, err := quotas.Reserve(ctx, p.ID, projectrepo.QuotaKindApplication, 3); err != nil {
				t.Fatalf("reserve: %v", err)
			}
		}
	}

	want := []string{defaultClusterID, "cluster-b", "cluster-b"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("cluster assignment = %v, want %v", got, want)
		}
	}
}

func TestProjectRepository_CreateSkipsDrainingCluster(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	clusters := projectrepo.NewClusterRepository(pool)

	upsertCluster(t, clusters, projectrepo.Cluster{ID: defaultClusterID, State: projectrepo.ClusterDraining, CapacityUnits: 1000})
	upsertCluster(t, clusters, projectrepo.Cluster{ID: "cluster-b", State: projectrepo.ClusterActive, CapacityUnits: 1000})

	p, err := projects.Create(ctx, "p1", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if p.ClusterID != "cluster-b" {
		t.Fatalf("ClusterID = %q, want cluster-b (default is draining)", p.ClusterID)
	}
}

func TestProjectRepository_CreateReturnsErrNoClusterCapacityWhenAllFull(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	clusters := projectrepo.NewClusterRepository(pool)
	quotas := projectrepo.NewQuotaRepository(pool)

	upsertCluster(t, clusters, projectrepo.Cluster{ID: defaultClusterID, State: projectrepo.ClusterActive, CapacityUnits: 2})
	if _, err := quotas.Reserve(ctx, internalProjectID, projectrepo.QuotaKindApplication, 2); err != nil {
		t.Fatalf("reserve: %v", err)
	}

	_, err := projects.Create(ctx, "p1", "user-1", "org-1")
	if !errors.Is(err, projectrepo.ErrNoClusterCapacity) {
		t.Fatalf("err = %v, want ErrNoClusterCapacity", err)
	}
}

func TestProjectRepository_DeletedProjectReleasesClusterCapacity(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	clusters := projectrepo.NewClusterRepository(pool)
	quotas := projectrepo.NewQuotaRepository(pool)

	upsertCluster(t, clusters, projectrepo.Cluster{ID: defaultClusterID, State: projectrepo.ClusterActive, CapacityUnits: 2})

	first, err := projects.Create(ctx, "p1", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create p1: %v", err)
	}
	if _, err := quotas.Reserve(ctx, first.ID, projectrepo.QuotaKindApplication, 2); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if _, err := projects.Create(ctx, "p2", "user-1", "org-1"); !errors.Is(err, projectrepo.ErrNoClusterCapacity) {
		t.Fatalf("create p2 err = %v, want ErrNoClusterCapacity", err)
	}

	// A DELETED tombstone stays as a row (ADR-0074) but no longer counts.
	if err := projects.RequestDeletion(ctx, first.ID, time.Now().UTC()); err != nil {
		t.Fatalf("request deletion: %v", err)
	}
	if err := projects.MarkDeleting(ctx, first.ID); err != nil {
		t.Fatalf("mark deleting: %v", err)
	}
	if err := projects.MarkDeleted(ctx, first.ID); err != nil {
		t.Fatalf("mark deleted: %v", err)
	}

	if _, err := projects.Create(ctx, "p2", "user-1", "org-1"); err != nil {
		t.Fatalf("create p2 after delete: %v", err)
	}
}

func TestClusterRepository_RegisterGetListRoundTrip(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	clusters := projectrepo.NewClusterRepository(pool)

	want := projectrepo.Cluster{
		ID:                "cluster-b",
		Arch:              clusterarch.ARM64,
		APIServerURL:      "https://b.example:6443",
		OIDCIssuer:        "https://oidc.b.example",
		JWKSURL:           "https://oidc.b.example/openid/v1/jwks",
		State:             projectrepo.ClusterStandby,
		PlacementUnits:    400,
		CapacityUnits:     500,
		FunctionPlacement: 24,
		FunctionCapacity:  30,
	}
	if err := clusters.Register(ctx, want); err != nil {
		t.Fatalf("register: %v", err)
	}

	got, err := clusters.Get(ctx, "cluster-b")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got != want {
		t.Fatalf("get = %+v, want %+v", got, want)
	}

	all, err := clusters.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(all) != 2 || all[0].ID != defaultClusterID || all[1].ID != "cluster-b" {
		t.Fatalf("list = %+v, want [default cluster-b] in registration order", all)
	}
}

func TestClusterRepository_GetReturnsErrNotFoundForMissingID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	clusters := projectrepo.NewClusterRepository(pool)

	if _, err := clusters.Get(ctx, "nope"); !errors.Is(err, projectrepo.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// unlimitedFunctions is a Function line no test reaches by accident.
const unlimitedFunctions = 1_000_000

// upsertCluster brings c into being as a test wants it, through the same calls
// an operator would use: register, set the lines, record the acceptance check
// and move to c.State (STANDBY when unset). An unset placement line sits at the
// reservation line (the single-line behaviour), and unset Function lines are
// out of reach.
func upsertCluster(t *testing.T, clusters *projectrepo.ClusterRepository, c projectrepo.Cluster) {
	t.Helper()
	ctx := context.Background()
	if c.Arch == "" {
		c.Arch = clusterarch.AMD64
	}
	if c.PlacementUnits == 0 {
		c.PlacementUnits = c.CapacityUnits
	}
	if c.FunctionCapacity == 0 {
		c.FunctionCapacity = unlimitedFunctions
	}
	if c.FunctionPlacement == 0 {
		c.FunctionPlacement = c.FunctionCapacity
	}
	if err := clusters.Register(ctx, c); err != nil {
		t.Fatalf("register cluster %s: %v", c.ID, err)
	}
	if _, err := clusters.UpdateLimits(ctx, c.ID, projectrepo.ClusterLimits{
		PlacementUnits: &c.PlacementUnits, CapacityUnits: &c.CapacityUnits,
		FunctionPlacement: &c.FunctionPlacement, FunctionCapacity: &c.FunctionCapacity,
	}); err != nil {
		t.Fatalf("set lines of %s: %v", c.ID, err)
	}
	if c.State == "" {
		return
	}
	if c.State == projectrepo.ClusterActive {
		verifyCluster(t, clusters, c.ID)
	}
	if _, err := clusters.SetState(ctx, c.ID, c.State); err != nil {
		t.Fatalf("set state of %s to %s: %v", c.ID, c.State, err)
	}
}

// verifyCluster records a passed acceptance check for the cluster's current
// connection fields.
func verifyCluster(t *testing.T, clusters *projectrepo.ClusterRepository, id string) {
	t.Helper()
	ctx := context.Background()
	c, err := clusters.Get(ctx, id)
	if err != nil {
		t.Fatalf("get cluster %s: %v", id, err)
	}
	if _, err := clusters.RecordVerification(ctx, id, c.ConnectionFingerprint()); err != nil {
		t.Fatalf("record verification of %s: %v", id, err)
	}
}

func TestClusterRepository_ReservedUsageSumsLiveProjectsPerCluster(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	clusters := projectrepo.NewClusterRepository(pool)
	projects := projectrepo.NewProjectRepository(pool)
	quotas := projectrepo.NewQuotaRepository(pool)

	// No Project has reserved anything: the seeded cluster is listed with 0,
	// not omitted, so the Console can show "0 / capacity".
	got, err := clusters.ReservedUsage(ctx)
	if err != nil {
		t.Fatalf("reserved units (empty): %v", err)
	}
	if got[defaultClusterID] != (projectrepo.ClusterUsage{}) {
		t.Fatalf("empty reserved = %v, want default cluster at 0", got)
	}

	for i, units := range []int{3, 4} {
		p, err := projects.Create(ctx, fmt.Sprintf("p%d", i), "user-1", "org-1")
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		if _, err := quotas.Reserve(ctx, p.ID, projectrepo.QuotaKindApplication, units); err != nil {
			t.Fatalf("reserve: %v", err)
		}
		if _, err := quotas.Reserve(ctx, p.ID, projectrepo.QuotaKindFunction, i+1); err != nil {
			t.Fatalf("reserve functions: %v", err)
		}
	}

	got, err = clusters.ReservedUsage(ctx)
	if err != nil {
		t.Fatalf("reserved units: %v", err)
	}
	// Functions (1+2) count toward the units total (3+4+3) and on their own.
	if want := (projectrepo.ClusterUsage{Units: 10, Functions: 3}); got[defaultClusterID] != want {
		t.Fatalf("reserved = %+v, want default cluster at %+v", got, want)
	}
}
