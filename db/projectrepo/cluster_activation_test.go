package projectrepo_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/lon9/minerva/db/projectrepo"
)

// ADR-0146 section 3: project-admin activates a verified spare by itself.

func mustAddSpare(t *testing.T, clusters *projectrepo.ClusterRepository, id string) {
	t.Helper()
	mustRegister(t, clusters, newCluster(id))
	verifyCluster(t, clusters, id)
}

// firstStandby chooses the first STANDBY cluster in the order it is given them.
func firstStandby(clusters []projectrepo.Cluster, _ map[string]projectrepo.ClusterUsage) string {
	for _, c := range clusters {
		if c.State == projectrepo.ClusterStandby {
			return c.ID
		}
	}
	return ""
}

func standbyCount(t *testing.T, clusters *projectrepo.ClusterRepository) int {
	t.Helper()
	all, err := clusters.List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	n := 0
	for _, c := range all {
		if c.State == projectrepo.ClusterStandby {
			n++
		}
	}
	return n
}

func TestClusterAutoActivate_ActivatesTheChosenSpareAndRecordsWhen(t *testing.T) {
	ctx := context.Background()
	clusters := newClusters(t)
	mustAddSpare(t, clusters, "w1")

	got, activated, err := clusters.AutoActivate(ctx, firstStandby)

	if err != nil || !activated {
		t.Fatalf("AutoActivate = %v, %v", activated, err)
	}
	stored := mustGet(t, clusters, "w1")
	if got.ID != "w1" || got.State != projectrepo.ClusterActive || stored.State != projectrepo.ClusterActive {
		t.Fatalf("activated %+v, stored %s; want w1 ACTIVE", got, stored.State)
	}
	if stored.AutoActivatedAt.IsZero() || !got.AutoActivatedAt.Equal(stored.AutoActivatedAt) {
		t.Fatalf("auto activated at %v, stored %v; want both set", got.AutoActivatedAt, stored.AutoActivatedAt)
	}
}

// An operator's own activation is not announced as an automatic one.
func TestClusterSetState_LeavesNoAutomaticActivationTime(t *testing.T) {
	ctx := context.Background()
	clusters := newClusters(t)
	mustAddSpare(t, clusters, "w1")

	if _, err := clusters.SetState(ctx, "w1", projectrepo.ClusterActive); err != nil {
		t.Fatalf("activate: %v", err)
	}

	if got := mustGet(t, clusters, "w1"); !got.AutoActivatedAt.IsZero() {
		t.Fatalf("auto activated at %v, want zero", got.AutoActivatedAt)
	}
}

func TestClusterAutoActivate_ChoosingNothingChangesNothing(t *testing.T) {
	ctx := context.Background()
	clusters := newClusters(t)
	mustAddSpare(t, clusters, "w1")

	_, activated, err := clusters.AutoActivate(ctx,
		func([]projectrepo.Cluster, map[string]projectrepo.ClusterUsage) string { return "" })

	if err != nil || activated {
		t.Fatalf("AutoActivate = %v, %v; want no activation", activated, err)
	}
	if got := mustGet(t, clusters, "w1"); got.State != projectrepo.ClusterStandby {
		t.Fatalf("state = %s, want STANDBY", got.State)
	}
}

// The repository does not trust the choice: only a spare that passed its check
// can be activated this way.
func TestClusterAutoActivate_RefusesAnythingButAVerifiedStandby(t *testing.T) {
	ctx := context.Background()
	clusters := newClusters(t)
	mustRegister(t, clusters, newCluster("unverified"))
	mustAddSpare(t, clusters, "drained")
	if _, err := clusters.SetState(ctx, "drained", projectrepo.ClusterDraining); err != nil {
		t.Fatalf("drain: %v", err)
	}
	mustAddSpare(t, clusters, "changed")
	moved := newCluster("changed")
	moved.APIServerURL = "https://elsewhere.example"
	mustRegister(t, clusters, moved) // voids the check

	for id, want := range map[string]error{
		"unverified": projectrepo.ErrClusterNotVerified,
		"changed":    projectrepo.ErrClusterNotVerified,
		"drained":    projectrepo.ErrClusterTransition,
		"missing":    projectrepo.ErrNotFound,
	} {
		_, activated, err := clusters.AutoActivate(ctx,
			func([]projectrepo.Cluster, map[string]projectrepo.ClusterUsage) string { return id })
		if activated || !errors.Is(err, want) {
			t.Errorf("%s: AutoActivate = %v, %v; want %v", id, activated, err, want)
		}
	}
}

// The choice sees what is reserved, in registration order.
func TestClusterAutoActivate_GivesTheChoiceTheClustersAndWhatIsReserved(t *testing.T) {
	ctx := context.Background()
	f := newLinesFixture(t)
	p := f.create(t, "p1")
	f.reserve(t, p.ID, "function", 3)
	mustRegister(t, f.clusters, newCluster("w2"))
	mustRegister(t, f.clusters, newCluster("w1"))

	var ids []string
	var reserved projectrepo.ClusterUsage
	_, _, err := f.clusters.AutoActivate(ctx,
		func(clusters []projectrepo.Cluster, usage map[string]projectrepo.ClusterUsage) string {
			for _, c := range clusters {
				ids = append(ids, c.ID)
			}
			reserved = usage[defaultClusterID]
			return ""
		})

	if err != nil {
		t.Fatalf("AutoActivate: %v", err)
	}
	if len(ids) != 3 || ids[0] != defaultClusterID || ids[1] != "w2" || ids[2] != "w1" {
		t.Errorf("order = %v, want registration order default, w2, w1", ids)
	}
	if reserved.Units != 3 || reserved.Functions != 3 {
		t.Errorf("reserved on default = %+v, want 3 units and 3 Functions", reserved)
	}
}

// Several project-admin replicas judge at once: one activation answers the one
// shortage they all saw.
func TestClusterAutoActivate_ConcurrentJudgementsActivateOneSpare(t *testing.T) {
	ctx := context.Background()
	clusters := newClusters(t)
	for _, id := range []string{"w1", "w2", "w3", "w4"} {
		mustAddSpare(t, clusters, id)
	}
	// Short of room while all four are still spares.
	whileShort := func(all []projectrepo.Cluster, usage map[string]projectrepo.ClusterUsage) string {
		spares := 0
		for _, c := range all {
			if c.State == projectrepo.ClusterStandby {
				spares++
			}
		}
		if spares < 4 {
			return ""
		}
		return firstStandby(all, usage)
	}

	const judges = 8
	var wg sync.WaitGroup
	activations := make(chan bool, judges)
	failures := make(chan error, judges)
	for range judges {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, activated, err := clusters.AutoActivate(ctx, whileShort)
			if err != nil {
				failures <- err
			}
			activations <- activated
		}()
	}
	wg.Wait()
	close(activations)
	close(failures)

	for err := range failures {
		t.Errorf("AutoActivate: %v", err)
	}
	count := 0
	for activated := range activations {
		if activated {
			count++
		}
	}
	if count != 1 || standbyCount(t, clusters) != 3 {
		t.Fatalf("activations = %d, spares left %d; want 1 and 3", count, standbyCount(t, clusters))
	}
}
