package projectrepo_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

// ADR-0146 section 2: the database owns a cluster's state and lines.

func newClusters(t *testing.T) *projectrepo.ClusterRepository {
	t.Helper()
	return projectrepo.NewClusterRepository(dbtest.NewPostgres(t))
}

// newCluster is a configuration entry as the startup sync passes it in.
func newCluster(id string) projectrepo.Cluster {
	return projectrepo.Cluster{ID: id, Arch: "amd64", APIServerURL: "https://" + id + ".example",
		PlacementUnits: 80, CapacityUnits: 100, FunctionPlacement: 8, FunctionCapacity: 10}
}

func mustGet(t *testing.T, clusters *projectrepo.ClusterRepository, id string) projectrepo.Cluster {
	t.Helper()
	c, err := clusters.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("get %s: %v", id, err)
	}
	return c
}

func mustRegister(t *testing.T, clusters *projectrepo.ClusterRepository, c projectrepo.Cluster) {
	t.Helper()
	if err := clusters.Register(context.Background(), c); err != nil {
		t.Fatalf("register %s: %v", c.ID, err)
	}
}

func TestClusterRegister_ANewClusterStartsStandbyAndUnverified(t *testing.T) {
	clusters := newClusters(t)
	entry := newCluster("w1")
	entry.State = projectrepo.ClusterActive // configuration cannot choose a state

	mustRegister(t, clusters, entry)

	got := mustGet(t, clusters, "w1")
	if got.State != projectrepo.ClusterStandby || got.Verified() || !got.VerifiedAt.IsZero() {
		t.Fatalf("registered = %+v (verified %v), want unverified STANDBY", got, got.Verified())
	}
}

func TestClusterRegister_AgainReplacesOnlyTheConnectionFields(t *testing.T) {
	// Arrange: the operator has verified, activated and resized the cluster.
	ctx := context.Background()
	clusters := newClusters(t)
	mustRegister(t, clusters, newCluster("w1"))
	verifyCluster(t, clusters, "w1")
	if _, err := clusters.SetState(ctx, "w1", projectrepo.ClusterActive); err != nil {
		t.Fatalf("activate: %v", err)
	}
	placement := 50
	if _, err := clusters.UpdateLimits(ctx, "w1", projectrepo.ClusterLimits{PlacementUnits: &placement}); err != nil {
		t.Fatalf("update limits: %v", err)
	}
	before := mustGet(t, clusters, "w1")

	// Act: the startup sync runs again with a new endpoint and other lines.
	entry := newCluster("w1")
	entry.APIServerURL, entry.CapacityUnits, entry.PlacementUnits = "https://moved.example", 999, 900
	mustRegister(t, clusters, entry)

	// Assert
	want := before
	want.APIServerURL = "https://moved.example"
	if got := mustGet(t, clusters, "w1"); got != want {
		t.Fatalf("after re-register = %+v, want %+v", got, want)
	}
}

func TestClusterVerification_IsTiedToTheConnectionFields(t *testing.T) {
	changes := map[string]func(*projectrepo.Cluster){
		"arch":           func(c *projectrepo.Cluster) { c.Arch = "arm64" },
		"api server url": func(c *projectrepo.Cluster) { c.APIServerURL = "https://other.example" },
		"oidc issuer":    func(c *projectrepo.Cluster) { c.OIDCIssuer = "https://other.example" },
		"jwks url":       func(c *projectrepo.Cluster) { c.JWKSURL = "https://other.example/jwks" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			clusters := newClusters(t)
			mustRegister(t, clusters, newCluster("w1"))
			verifyCluster(t, clusters, "w1")
			verified := mustGet(t, clusters, "w1")
			if !verified.Verified() || verified.VerifiedAt.IsZero() {
				t.Fatalf("after recording: %+v, want verified with a time", verified)
			}

			entry := newCluster("w1")
			change(&entry)
			mustRegister(t, clusters, entry)

			if got := mustGet(t, clusters, "w1"); got.Verified() {
				t.Fatalf("still verified after the %s changed: %+v", name, got)
			}
		})
	}
}

func TestClusterVerification_RefusesAFingerprintOfOtherConnectionFields(t *testing.T) {
	ctx := context.Background()
	clusters := newClusters(t)
	mustRegister(t, clusters, newCluster("w1"))

	for _, fingerprint := range []string{"", "bundled", newCluster("w2").ConnectionFingerprint()} {
		_, err := clusters.RecordVerification(ctx, "w1", fingerprint)

		if !errors.Is(err, projectrepo.ErrStaleFingerprint) {
			t.Errorf("record %q: err = %v, want ErrStaleFingerprint", fingerprint, err)
		}
	}
	if mustGet(t, clusters, "w1").Verified() {
		t.Error("a refused record left the cluster verified")
	}
	if _, err := clusters.RecordVerification(ctx, "nope", "x"); !errors.Is(err, projectrepo.ErrNotFound) {
		t.Errorf("unknown cluster: err = %v, want ErrNotFound", err)
	}
}

// The single-cluster setup works with no extra step: the seeded cluster stays
// ACTIVE and verified when the startup sync fills in its endpoints.
func TestSeededDefaultCluster_StaysActiveAndVerifiedThroughTheStartupSync(t *testing.T) {
	clusters := newClusters(t)
	entry := newCluster(defaultClusterID)
	entry.OIDCIssuer, entry.JWKSURL = "https://kubernetes.default.svc", "https://kubernetes.default.svc/jwks"

	mustRegister(t, clusters, entry)

	got := mustGet(t, clusters, defaultClusterID)
	if got.State != projectrepo.ClusterActive || !got.Verified() {
		t.Fatalf("default = %+v (verified %v), want verified ACTIVE", got, got.Verified())
	}
}

func TestClusterSetState_FollowsTheTransitionTable(t *testing.T) {
	const (
		standby  = projectrepo.ClusterStandby
		active   = projectrepo.ClusterActive
		draining = projectrepo.ClusterDraining
	)
	// path is how a verified, freshly registered cluster reaches from.
	path := map[projectrepo.ClusterState][]projectrepo.ClusterState{
		standby: nil, active: {active}, draining: {draining},
	}
	tests := []struct {
		from, to projectrepo.ClusterState
		allowed  bool
	}{
		{standby, active, true}, {standby, draining, true}, {standby, standby, true},
		{active, draining, true}, {active, standby, false}, {active, active, true},
		{draining, active, true}, {draining, standby, false}, {draining, draining, true},
		{standby, "PAUSED", false},
	}
	ctx := context.Background()
	clusters := newClusters(t)
	for i, tt := range tests {
		id := "w" + string(rune('a'+i))
		mustRegister(t, clusters, newCluster(id))
		verifyCluster(t, clusters, id)
		for _, step := range path[tt.from] {
			if _, err := clusters.SetState(ctx, id, step); err != nil {
				t.Fatalf("reach %s: %v", tt.from, err)
			}
		}

		previous, err := clusters.SetState(ctx, id, tt.to)

		got := mustGet(t, clusters, id).State
		switch {
		case tt.allowed && (err != nil || got != tt.to || previous != tt.from):
			t.Errorf("%s -> %s: previous %s, state %s, err %v; want it allowed", tt.from, tt.to, previous, got, err)
		case !tt.allowed && (!errors.Is(err, projectrepo.ErrClusterTransition) || got != tt.from):
			t.Errorf("%s -> %s: state %s, err %v; want ErrClusterTransition and no change", tt.from, tt.to, got, err)
		}
	}
}

func TestClusterSetState_OnlyAVerifiedClusterBecomesActive(t *testing.T) {
	// Arrange: one never verified, one whose check went stale while DRAINING.
	ctx := context.Background()
	clusters := newClusters(t)
	mustRegister(t, clusters, newCluster("never"))
	mustRegister(t, clusters, newCluster("stale"))
	verifyCluster(t, clusters, "stale")
	if _, err := clusters.SetState(ctx, "stale", projectrepo.ClusterDraining); err != nil {
		t.Fatalf("drain: %v", err)
	}
	moved := newCluster("stale")
	moved.APIServerURL = "https://moved.example"
	mustRegister(t, clusters, moved)

	for _, id := range []string{"never", "stale"} {
		// Act
		_, err := clusters.SetState(ctx, id, projectrepo.ClusterActive)

		// Assert
		if !errors.Is(err, projectrepo.ErrClusterNotVerified) {
			t.Errorf("activate %s: err = %v, want ErrClusterNotVerified", id, err)
		}
		if got := mustGet(t, clusters, id).State; got == projectrepo.ClusterActive {
			t.Errorf("%s became ACTIVE", id)
		}
	}
	if _, err := clusters.SetState(ctx, "nope", projectrepo.ClusterDraining); !errors.Is(err, projectrepo.ErrNotFound) {
		t.Errorf("unknown cluster: err = %v, want ErrNotFound", err)
	}
}

func TestClusterUpdateLimits_ChangesOnlyTheGivenLinesAndKeepsThemOrdered(t *testing.T) {
	ctx := context.Background()
	clusters := newClusters(t)
	mustRegister(t, clusters, newCluster("w1"))
	capacity, functionPlacement := 200, 9

	got, err := clusters.UpdateLimits(ctx, "w1", projectrepo.ClusterLimits{CapacityUnits: &capacity, FunctionPlacement: &functionPlacement})

	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if got.PlacementUnits != 80 || got.CapacityUnits != 200 || got.FunctionPlacement != 9 || got.FunctionCapacity != 10 {
		t.Fatalf("updated = %+v, want lines 80/200 and 9/10", got)
	}
	tooHigh, negative := 201, -1
	for name, limits := range map[string]projectrepo.ClusterLimits{
		"placement above capacity": {PlacementUnits: &tooHigh},
		"negative":                 {FunctionPlacement: &negative},
	} {
		if _, err := clusters.UpdateLimits(ctx, "w1", limits); !errors.Is(err, projectrepo.ErrInvalidClusterLimits) {
			t.Errorf("%s: err = %v, want ErrInvalidClusterLimits", name, err)
		}
	}
	if after := mustGet(t, clusters, "w1"); after != got {
		t.Errorf("a refused update changed the cluster: %+v", after)
	}
	if _, err := clusters.UpdateLimits(ctx, "nope", projectrepo.ClusterLimits{}); !errors.Is(err, projectrepo.ErrNotFound) {
		t.Errorf("unknown cluster: err = %v, want ErrNotFound", err)
	}
}

func TestClusterDrain_TakesAClusterOutOfPlacementAndCanRunAgain(t *testing.T) {
	ctx := context.Background()
	clusters := newClusters(t)

	for range 2 {
		if err := clusters.Drain(ctx, defaultClusterID); err != nil {
			t.Fatalf("drain: %v", err)
		}
	}

	if got := mustGet(t, clusters, defaultClusterID).State; got != projectrepo.ClusterDraining {
		t.Fatalf("state = %s, want DRAINING", got)
	}
}

func TestProjectRepository_CreateNeverPlacesOnAStandbyCluster(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	clusters := projectrepo.NewClusterRepository(pool)
	if err := clusters.Drain(ctx, defaultClusterID); err != nil {
		t.Fatalf("drain: %v", err)
	}
	mustRegister(t, clusters, newCluster("spare"))
	verifyCluster(t, clusters, "spare")

	_, err := projectrepo.NewProjectRepository(pool).Create(ctx, "p1", "user-1", "org-1")

	if !errors.Is(err, projectrepo.ErrNoClusterCapacity) {
		t.Fatalf("err = %v, want ErrNoClusterCapacity", err)
	}
}
