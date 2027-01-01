package project_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/services/project"
)

// ADR-0146 section 3.

var activationThresholds = project.AutoActivationThresholds{Units: 8000, Functions: 480}

// shortOfUnits leaves 5,000 units below cluster a's placement line.
func shortOfUnits() map[string]projectrepo.ClusterUsage {
	return map[string]projectrepo.ClusterUsage{"a": {Units: 35000, Functions: 100}}
}

func TestChooseStandby(t *testing.T) {
	active := capacityCluster("a", projectrepo.ClusterActive, true)
	spare := func(id string) projectrepo.Cluster { return capacityCluster(id, projectrepo.ClusterStandby, true) }
	held := spare("held")
	held.PlacementUnits = 0
	arm := spare("arm")
	arm.Arch = "arm64"
	arm.VerifiedFingerprint = arm.ConnectionFingerprint()

	tests := []struct {
		name       string
		thresholds project.AutoActivationThresholds
		clusters   []projectrepo.Cluster
		reserved   map[string]projectrepo.ClusterUsage
		want       string
	}{
		{
			name:       "enough room in both dimensions changes nothing",
			thresholds: activationThresholds,
			clusters:   []projectrepo.Cluster{active, spare("b")},
			reserved:   map[string]projectrepo.ClusterUsage{"a": {Units: 32000, Functions: 1920}},
		},
		{
			name:       "short of units activates the oldest spare",
			thresholds: activationThresholds,
			clusters:   []projectrepo.Cluster{active, spare("b"), spare("c")},
			reserved:   shortOfUnits(),
			want:       "b",
		},
		{
			name:       "short of Functions alone is enough",
			thresholds: activationThresholds,
			clusters:   []projectrepo.Cluster{active, spare("b")},
			reserved:   map[string]projectrepo.ClusterUsage{"a": {Units: 2000, Functions: 2000}},
			want:       "b",
		},
		{
			name:       "no ACTIVE cluster is short of everything",
			thresholds: activationThresholds,
			clusters:   []projectrepo.Cluster{capacityCluster("a", projectrepo.ClusterDraining, true), spare("b")},
			want:       "b",
		},
		{
			name:       "a spare without a current check is passed over",
			thresholds: activationThresholds,
			clusters:   []projectrepo.Cluster{active, capacityCluster("b", projectrepo.ClusterStandby, false), spare("c")},
			reserved:   shortOfUnits(),
			want:       "c",
		},
		{
			// It would add no room, so the next judgement would activate yet another.
			name:       "a spare whose placement line leaves no room is passed over",
			thresholds: activationThresholds,
			clusters:   []projectrepo.Cluster{active, held, spare("c")},
			reserved:   shortOfUnits(),
			want:       "c",
		},
		{
			name:       "a DRAINING cluster never comes back by itself",
			thresholds: activationThresholds,
			clusters:   []projectrepo.Cluster{active, capacityCluster("b", projectrepo.ClusterDraining, true)},
			reserved:   shortOfUnits(),
		},
		{
			// The operator chose a spare shared by both architectures.
			name:       "the architecture does not matter, registration order does",
			thresholds: activationThresholds,
			clusters:   []projectrepo.Cluster{active, arm, spare("c")},
			reserved:   shortOfUnits(),
			want:       "arm",
		},
		{
			name:       "a threshold of 0 never judges its dimension short",
			thresholds: project.AutoActivationThresholds{Functions: 480},
			clusters:   []projectrepo.Cluster{active, spare("b")},
			reserved:   shortOfUnits(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := project.ChooseStandby(tt.thresholds, tt.clusters, tt.reserved); got != tt.want {
				t.Errorf("ChooseStandby = %q, want %q", got, tt.want)
			}
		})
	}
}

// fakeActivationStore applies the choice to its clusters.
type fakeActivationStore struct {
	clusters []projectrepo.Cluster
	reserved map[string]projectrepo.ClusterUsage
	err      error
	calls    int
}

func (f *fakeActivationStore) AutoActivate(_ context.Context, choose projectrepo.ChooseSpare) (projectrepo.Cluster, bool, error) {
	f.calls++
	if f.err != nil {
		return projectrepo.Cluster{}, false, f.err
	}
	id := choose(f.clusters, f.reserved)
	for i, c := range f.clusters {
		if c.ID == id {
			f.clusters[i].State = projectrepo.ClusterActive
			return f.clusters[i], true, nil
		}
	}
	return projectrepo.Cluster{}, false, nil
}

func newActivator(store *fakeActivationStore) (*project.ClusterActivator, *fakeAuditRecorder) {
	recorder := &fakeAuditRecorder{}
	return &project.ClusterActivator{Store: store, Audit: recorder, Thresholds: activationThresholds}, recorder
}

func TestClusterActivator_AuditsTheSwitchOnce(t *testing.T) {
	ctx := context.Background()
	store := &fakeActivationStore{
		clusters: []projectrepo.Cluster{
			capacityCluster("a", projectrepo.ClusterActive, true),
			capacityCluster("b", projectrepo.ClusterStandby, true),
			capacityCluster("c", projectrepo.ClusterStandby, true),
		},
		reserved: shortOfUnits(),
	}
	activator, recorder := newActivator(store)

	for range 2 {
		if err := activator.Tick(ctx); err != nil {
			t.Fatalf("Tick: %v", err)
		}
	}

	if store.clusters[2].State != projectrepo.ClusterStandby {
		t.Errorf("c = %s, want STANDBY: b brought the room back", store.clusters[2].State)
	}
	events := recorder.Events
	if len(events) != 1 {
		t.Fatalf("audit events = %d, want 1", len(events))
	}
	e := events[0]
	if e.Action != "project.clusters.stateChange" || e.ResourceID != "b" || e.ResourceType != "cluster" ||
		e.ProjectID != project.InternalProjectID || e.ActorType != auditlog.ActorServiceAccount ||
		e.ActorID != "project-service" || e.Outcome != auditlog.OutcomeSuccess {
		t.Errorf("event = %+v", e)
	}
	var metadata map[string]any
	if err := json.Unmarshal([]byte(e.Metadata), &metadata); err != nil {
		t.Fatalf("metadata %q: %v", e.Metadata, err)
	}
	want := map[string]any{"from": "STANDBY", "to": "ACTIVE", "automatic": true,
		"active_units": float64(5000), "active_functions": float64(2300)}
	for key, value := range want {
		if metadata[key] != value {
			t.Errorf("metadata[%s] = %v, want %v", key, metadata[key], value)
		}
	}
}

func TestClusterActivator_PassesOverASpareThatIsNotConfigured(t *testing.T) {
	store := &fakeActivationStore{
		clusters: []projectrepo.Cluster{
			capacityCluster("a", projectrepo.ClusterActive, true),
			capacityCluster("leaving", projectrepo.ClusterStandby, true),
			capacityCluster("b", projectrepo.ClusterStandby, true),
		},
		reserved: shortOfUnits(),
	}
	activator, _ := newActivator(store)
	activator.Configured = func() []string { return []string{"a", "b"} }

	if err := activator.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	if store.clusters[1].State != projectrepo.ClusterStandby || store.clusters[2].State != projectrepo.ClusterActive {
		t.Errorf("states = %s, %s, want leaving passed over for b", store.clusters[1].State, store.clusters[2].State)
	}
}

func TestClusterActivator_WithoutASpareChangesAndAuditsNothing(t *testing.T) {
	store := &fakeActivationStore{
		clusters: []projectrepo.Cluster{capacityCluster("a", projectrepo.ClusterActive, true)},
		reserved: shortOfUnits(),
	}
	activator, recorder := newActivator(store)

	if err := activator.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	if len(recorder.Events) != 0 {
		t.Errorf("audit events = %d, want none", len(recorder.Events))
	}
}

// What cannot be read is not judged: the state stays, and the alert on missing
// capacity gauges tells the operator.
func TestClusterActivator_ReportsAStoreItCannotRead(t *testing.T) {
	unreadable := errors.New("database is down")
	activator, recorder := newActivator(&fakeActivationStore{err: unreadable})

	err := activator.Tick(context.Background())

	if !errors.Is(err, unreadable) {
		t.Fatalf("Tick = %v, want %v", err, unreadable)
	}
	if len(recorder.Events) != 0 {
		t.Errorf("audit events = %d, want none", len(recorder.Events))
	}
}

func TestClusterActivator_RunStopsWithItsContext(t *testing.T) {
	store := &fakeActivationStore{}
	activator, _ := newActivator(store)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})

	go func() {
		defer close(done)
		activator.Run(ctx, time.Hour, nil)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after its context ended")
	}
}

// A threshold above one cluster's placement line cannot be met by activating
// that cluster, so the next judgement activates another spare.
func TestClustersTooSmallForThresholds(t *testing.T) {
	small := capacityCluster("small", projectrepo.ClusterStandby, true)
	small.PlacementUnits = 7999
	fewFunctions := capacityCluster("few-functions", projectrepo.ClusterActive, true)
	fewFunctions.FunctionPlacement = 479
	held := capacityCluster("held", projectrepo.ClusterStandby, true)
	held.PlacementUnits = 0
	drained := capacityCluster("drained", projectrepo.ClusterDraining, true)
	drained.PlacementUnits = 10
	exact := capacityCluster("exact", projectrepo.ClusterStandby, true)
	exact.PlacementUnits, exact.FunctionPlacement = 8000, 480

	got := project.ClustersTooSmallForThresholds(activationThresholds,
		[]projectrepo.Cluster{small, fewFunctions, held, drained, exact})

	if !slices.Equal(got, []string{"small", "few-functions"}) {
		t.Errorf("ClustersTooSmallForThresholds = %v, want [small few-functions]", got)
	}
}
