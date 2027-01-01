package projectrepo_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

func TestQuotaRepository_ReserveAccumulatesAndReturns(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	quotas := projectrepo.NewQuotaRepository(pool)

	p, err := projects.Create(ctx, "p1", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	steps := []struct{ delta, want int }{{1, 1}, {4, 5}, {-2, 3}}
	for _, step := range steps {
		got, err := quotas.Reserve(ctx, p.ID, projectrepo.QuotaKindApplication, step.delta)
		if err != nil {
			t.Fatalf("reserve %d: %v", step.delta, err)
		}
		if got != step.want {
			t.Fatalf("reserved after %+d = %d, want %d", step.delta, got, step.want)
		}
	}
}

func TestQuotaRepository_ReturnNeverGoesBelowZero(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	quotas := projectrepo.NewQuotaRepository(pool)

	p, err := projects.Create(ctx, "p1", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := quotas.Reserve(ctx, p.ID, projectrepo.QuotaKindApplication, -3)
	if err != nil {
		t.Fatalf("return with nothing reserved: %v", err)
	}
	if got != 0 {
		t.Fatalf("reserved = %d, want 0", got)
	}
}

func TestQuotaRepository_ReserveFailsWhenClusterIsFull(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	clusters := projectrepo.NewClusterRepository(pool)
	quotas := projectrepo.NewQuotaRepository(pool)

	upsertCluster(t, clusters, projectrepo.Cluster{ID: defaultClusterID, State: projectrepo.ClusterActive, CapacityUnits: 5})
	a, _ := projects.Create(ctx, "a", "user-1", "org-1")
	b, _ := projects.Create(ctx, "b", "user-1", "org-1")
	if _, err := quotas.Reserve(ctx, a.ID, projectrepo.QuotaKindApplication, 3); err != nil {
		t.Fatalf("reserve a: %v", err)
	}

	// The cap is the cluster's, shared by every Project placed on it.
	if _, err := quotas.Reserve(ctx, b.ID, projectrepo.QuotaKindApplication, 3); !errors.Is(err, projectrepo.ErrClusterFull) {
		t.Fatalf("reserve b err = %v, want ErrClusterFull", err)
	}
	got, err := quotas.Reserved(ctx, b.ID, projectrepo.QuotaKindApplication)
	if err != nil || got != 0 {
		t.Fatalf("reserved b = %d, %v; want 0 after a refused reserve", got, err)
	}
	if _, err := quotas.Reserve(ctx, b.ID, projectrepo.QuotaKindApplication, 2); err != nil {
		t.Fatalf("reserve b up to the cap: %v", err)
	}

	// A return frees room for others.
	if _, err := quotas.Reserve(ctx, a.ID, projectrepo.QuotaKindApplication, -3); err != nil {
		t.Fatalf("return a: %v", err)
	}
	if _, err := quotas.Reserve(ctx, b.ID, projectrepo.QuotaKindApplication, 3); err != nil {
		t.Fatalf("reserve b after a returned: %v", err)
	}
}

func TestQuotaRepository_FunctionUnitsShareTheClusterCapacityWithApplications(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	clusters := projectrepo.NewClusterRepository(pool)
	quotas := projectrepo.NewQuotaRepository(pool)

	// One Function weighs the same as one Application (docs/design/function-design.md 5章), so
	// both kinds draw on the one capacity_units of the cluster.
	upsertCluster(t, clusters, projectrepo.Cluster{ID: defaultClusterID, State: projectrepo.ClusterActive, CapacityUnits: 5})
	a, _ := projects.Create(ctx, "a", "user-1", "org-1")
	b, _ := projects.Create(ctx, "b", "user-1", "org-1")
	if _, err := quotas.Reserve(ctx, a.ID, projectrepo.QuotaKindApplication, 3); err != nil {
		t.Fatalf("reserve applications: %v", err)
	}

	if _, err := quotas.Reserve(ctx, b.ID, projectrepo.QuotaKindFunction, 3); !errors.Is(err, projectrepo.ErrClusterFull) {
		t.Fatalf("reserve functions err = %v, want ErrClusterFull", err)
	}
	if _, err := quotas.Reserve(ctx, b.ID, projectrepo.QuotaKindFunction, 2); err != nil {
		t.Fatalf("reserve functions up to the cap: %v", err)
	}
	functions, err := quotas.Reserved(ctx, b.ID, projectrepo.QuotaKindFunction)
	if err != nil || functions != 2 {
		t.Fatalf("reserved functions = %d, %v; want 2", functions, err)
	}
	applications, err := quotas.Reserved(ctx, b.ID, projectrepo.QuotaKindApplication)
	if err != nil || applications != 0 {
		t.Fatalf("reserved applications of b = %d, %v; want 0: the kinds are tracked separately", applications, err)
	}
}

func TestQuotaRepository_DatabaseUnitsShareTheClusterCapacityWithApplications(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	clusters := projectrepo.NewClusterRepository(pool)
	quotas := projectrepo.NewQuotaRepository(pool)

	// A Database draws on the cluster's capacity_units like any other workload
	// (docs/design/database-service-design.md 9章): the Pods it adds are what the
	// capacity plan counts.
	upsertCluster(t, clusters, projectrepo.Cluster{ID: defaultClusterID, State: projectrepo.ClusterActive, CapacityUnits: 4})
	a, _ := projects.Create(ctx, "a", "user-1", "org-1")
	if _, err := quotas.Reserve(ctx, a.ID, projectrepo.QuotaKindApplication, 3); err != nil {
		t.Fatalf("reserve applications: %v", err)
	}

	if _, err := quotas.Reserve(ctx, a.ID, projectrepo.QuotaKindDatabase, 2); !errors.Is(err, projectrepo.ErrClusterFull) {
		t.Fatalf("reserve databases err = %v, want ErrClusterFull", err)
	}
	if _, err := quotas.Reserve(ctx, a.ID, projectrepo.QuotaKindDatabase, 1); err != nil {
		t.Fatalf("reserve databases up to the cap: %v", err)
	}
	databases, err := quotas.Reserved(ctx, a.ID, projectrepo.QuotaKindDatabase)
	if err != nil || databases != 1 {
		t.Fatalf("reserved databases = %d, %v; want 1", databases, err)
	}
}

func TestQuotaRepository_ReserveForUnknownProjectIsNotFound(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	quotas := projectrepo.NewQuotaRepository(pool)

	_, err := quotas.Reserve(ctx, "00000000-0000-0000-0000-00000000dead", projectrepo.QuotaKindApplication, 1)
	if !errors.Is(err, projectrepo.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestQuotaRepository_ReserveRefusedOnceProjectLeavesActive(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	quotas := projectrepo.NewQuotaRepository(pool)

	p, _ := projects.Create(ctx, "p1", "user-1", "org-1")
	if _, err := quotas.Reserve(ctx, p.ID, projectrepo.QuotaKindApplication, 1); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := projects.RequestDeletion(ctx, p.ID, time.Now().UTC()); err != nil {
		t.Fatalf("request deletion: %v", err)
	}

	if _, err := quotas.Reserve(ctx, p.ID, projectrepo.QuotaKindApplication, 1); !errors.Is(err, projectrepo.ErrInvalidState) {
		t.Fatalf("reserve err = %v, want ErrInvalidState", err)
	}
	// Returning is still allowed so the deletion cascade can hand units back.
	got, err := quotas.Reserve(ctx, p.ID, projectrepo.QuotaKindApplication, -1)
	if err != nil || got != 0 {
		t.Fatalf("return = %d, %v; want 0, nil", got, err)
	}
}

func TestQuotaRepository_UnknownKindIsRejected(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	quotas := projectrepo.NewQuotaRepository(pool)

	p, _ := projects.Create(ctx, "p1", "user-1", "org-1")
	if _, err := quotas.Reserve(ctx, p.ID, "widget", 1); !errors.Is(err, projectrepo.ErrUnknownQuotaKind) {
		t.Fatalf("err = %v, want ErrUnknownQuotaKind", err)
	}
}

func TestQuotaRepository_ReconcileOverwritesReservedOnlyWhenTheSameDriftIsSeenTwice(t *testing.T) {
	// Arrange: 5 reserved, but only 2 real resources (a leak from a failed return).
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	quotas := projectrepo.NewQuotaRepository(pool)
	p, err := projects.Create(ctx, "p1", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := quotas.Reserve(ctx, p.ID, projectrepo.QuotaKindApplication, 5); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	actual := map[string]int{p.ID: 2}
	reserved := func() int {
		t.Helper()
		n, err := quotas.Reserved(ctx, p.ID, projectrepo.QuotaKindApplication)
		if err != nil {
			t.Fatalf("Reserved: %v", err)
		}
		return n
	}

	// Act / Assert: the first pass only records the drift.
	first, err := quotas.Reconcile(ctx, projectrepo.QuotaKindApplication, actual)
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if first.Drifted != 1 || first.Corrected != 0 || reserved() != 5 {
		t.Fatalf("first pass = %+v, reserved %d; want drifted 1, corrected 0, reserved 5", first, reserved())
	}
	// A different observation restarts the confirmation.
	changed, _ := quotas.Reconcile(ctx, projectrepo.QuotaKindApplication, map[string]int{p.ID: 3})
	if changed.Corrected != 0 || reserved() != 5 {
		t.Fatalf("a changed observation = %+v, reserved %d; want no correction", changed, reserved())
	}
	// The same observation twice in a row is trusted.
	second, _ := quotas.Reconcile(ctx, projectrepo.QuotaKindApplication, map[string]int{p.ID: 3})
	if second.Corrected != 1 || reserved() != 3 {
		t.Fatalf("second pass = %+v, reserved %d; want corrected 1, reserved 3", second, reserved())
	}
	// In sync: nothing to do, and a later drift needs a fresh confirmation.
	synced, _ := quotas.Reconcile(ctx, projectrepo.QuotaKindApplication, map[string]int{p.ID: 3})
	if synced.Drifted != 0 || synced.Corrected != 0 {
		t.Fatalf("in-sync pass = %+v, want none", synced)
	}
}

func TestQuotaRepository_ReconcileTreatsAMissingProjectAsZeroAndRaisesAnUnreservedResource(t *testing.T) {
	// Arrange: p1 reserved 2 but reports no resources; p2 has a resource but never reserved.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	quotas := projectrepo.NewQuotaRepository(pool)
	p1, _ := projects.Create(ctx, "p1", "user-1", "org-1")
	p2, _ := projects.Create(ctx, "p2", "user-1", "org-1")
	if _, err := quotas.Reserve(ctx, p1.ID, projectrepo.QuotaKindFunction, 2); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	counts := map[string]int{p2.ID: 1, "00000000-0000-0000-0000-00000000dead": 4}

	// Act: two identical passes (the unknown project is ignored).
	for range 2 {
		if _, err := quotas.Reconcile(ctx, projectrepo.QuotaKindFunction, counts); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
	}

	// Assert
	if got, _ := quotas.Reserved(ctx, p1.ID, projectrepo.QuotaKindFunction); got != 0 {
		t.Errorf("p1 reserved = %d, want 0", got)
	}
	if got, _ := quotas.Reserved(ctx, p2.ID, projectrepo.QuotaKindFunction); got != 1 {
		t.Errorf("p2 reserved = %d, want 1", got)
	}
}

func TestQuotaRepository_ReconcileRejectsAnUnknownKind(t *testing.T) {
	pool := dbtest.NewPostgres(t)
	_, err := projectrepo.NewQuotaRepository(pool).Reconcile(context.Background(), "bogus", nil)
	if !errors.Is(err, projectrepo.ErrUnknownQuotaKind) {
		t.Fatalf("error = %v, want ErrUnknownQuotaKind", err)
	}
}

// Reserve checks capacity and writes in one statement without a lock, so
// simultaneous reservations may overshoot the cap (a soft target, like
// fill-first placement). This pins what is promised: never fewer grants than the
// capacity, any overshoot is bounded by how many ran at once, and once the cap
// is passed every further reservation is refused.
func TestQuotaRepository_ConcurrentReservesMayOvershootButTheCapacityStillCloses(t *testing.T) {
	// Arrange
	const (
		capacity   = 10
		contenders = 40
	)
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	clusters := projectrepo.NewClusterRepository(pool)
	quotas := projectrepo.NewQuotaRepository(pool)
	upsertCluster(t, clusters, projectrepo.Cluster{ID: defaultClusterID, State: projectrepo.ClusterActive, CapacityUnits: capacity})
	ids := make([]string, contenders+1)
	for i := range ids {
		p, err := projects.Create(ctx, fmt.Sprintf("p%d", i), "user-1", "org-1")
		if err != nil {
			t.Fatalf("create project %d: %v", i, err)
		}
		ids[i] = p.ID
	}

	// Act: every contender reserves one unit at the same moment.
	start := make(chan struct{})
	errs := make([]error, contenders)
	var wg sync.WaitGroup
	for i := range contenders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = quotas.Reserve(ctx, ids[i], projectrepo.QuotaKindApplication, 1)
		}()
	}
	close(start)
	wg.Wait()

	// Assert
	granted := 0
	for i, err := range errs {
		switch {
		case err == nil:
			granted++
		case !errors.Is(err, projectrepo.ErrClusterFull):
			t.Fatalf("reserve %d: unexpected error %v", i, err)
		}
	}
	if granted < capacity || granted > contenders {
		t.Fatalf("granted %d reservations, want between the capacity %d and the %d that ran", granted, capacity, contenders)
	}
	if _, err := quotas.Reserve(ctx, ids[contenders], projectrepo.QuotaKindApplication, 1); !errors.Is(err, projectrepo.ErrClusterFull) {
		t.Fatalf("reserve after the cap was passed: err = %v, want ErrClusterFull", err)
	}
}
