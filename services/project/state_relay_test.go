package project_test

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/projectstate"
	"github.com/lon9/minerva/services/project"
)

// fakeStateStore is an in-memory projects table for the relay: it lists
// projects with state_version > published_version and records MarkPublished.
type fakeStateStore struct {
	mu        sync.Mutex
	projects  map[string]*projectrepo.Project
	published map[string]int64
	marks     []string // "id@version" per MarkPublished call
}

func newFakeStateStore(ps ...projectrepo.Project) *fakeStateStore {
	s := &fakeStateStore{projects: map[string]*projectrepo.Project{}, published: map[string]int64{}}
	for i := range ps {
		p := ps[i]
		s.projects[p.ID] = &p
	}
	return s
}

func (s *fakeStateStore) ListUnpublished(_ context.Context, limit int) ([]projectrepo.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []projectrepo.Project
	for _, p := range s.projects {
		if p.StateVersion > s.published[p.ID] {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *fakeStateStore) MarkPublished(_ context.Context, id string, version int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.marks = append(s.marks, fmt.Sprintf("%s@%d", id, version))
	if version > s.published[id] {
		s.published[id] = version
	}
	return nil
}

func (s *fakeStateStore) ListStateChanged(context.Context) ([]projectrepo.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []projectrepo.Project
	for _, p := range s.projects {
		if p.State != projectrepo.StateActive || p.StateVersion > 0 {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *fakeStateStore) recordedMarks() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.marks...)
}

// recordingStatePublisher records published events and can fail for chosen projects.
type recordingStatePublisher struct {
	mu     sync.Mutex
	events []projectstate.Event
	failOn map[string]bool
}

func (p *recordingStatePublisher) PublishState(_ context.Context, ev projectstate.Event) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failOn[ev.ProjectID] {
		return errors.New("nats unavailable")
	}
	p.events = append(p.events, ev)
	return nil
}

func (p *recordingStatePublisher) setFailing(ids ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.failOn = map[string]bool{}
	for _, id := range ids {
		p.failOn[id] = true
	}
}

func (p *recordingStatePublisher) published() []projectstate.Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]projectstate.Event(nil), p.events...)
}

var relayChanged = time.Date(2026, 9, 29, 12, 0, 0, 0, time.UTC)

func stateProject(id string, state projectrepo.ProjectState, version int64) projectrepo.Project {
	return projectrepo.Project{ID: id, State: state, StateVersion: version, UpdatedAt: relayChanged}
}

func TestStateRelay_PublishesEachUnpublishedStateThenMarksThatVersionPublished(t *testing.T) {
	// Arrange
	store := newFakeStateStore(
		stateProject("p1", projectrepo.StateDeleteRequested, 1),
		stateProject("p2", projectrepo.StateActive, 0), // never changed: nothing to publish
	)
	pub := &recordingStatePublisher{}
	relay := project.NewStateRelay(store, pub)

	// Act
	if err := relay.Relay(context.Background()); err != nil {
		t.Fatalf("Relay: %v", err)
	}

	// Assert
	got := pub.published()
	if len(got) != 1 || got[0] != (projectstate.Event{ProjectID: "p1", State: projectstate.DeleteRequested, Version: 1, OccurredAt: relayChanged}) {
		t.Fatalf("published %+v, want p1 DELETE_REQUESTED v1 only", got)
	}
	if marks := store.recordedMarks(); len(marks) != 1 || marks[0] != "p1@1" {
		t.Fatalf("marks = %v, want [p1@1]", marks)
	}
}

func TestStateRelay_ALaterTickDoesNotRepublishAnAlreadyPublishedVersion(t *testing.T) {
	store := newFakeStateStore(stateProject("p1", projectrepo.StateDeleting, 3))
	pub := &recordingStatePublisher{}
	relay := project.NewStateRelay(store, pub)

	_ = relay.Relay(context.Background())
	_ = relay.Relay(context.Background())

	if n := len(pub.published()); n != 1 {
		t.Fatalf("published %d times, want 1", n)
	}
}

func TestStateRelay_AFailedPublishIsNotMarkedAndIsRetriedOnTheNextTickWhileOthersProceed(t *testing.T) {
	// Arrange: p1 cannot be published; p2 can.
	store := newFakeStateStore(
		stateProject("p1", projectrepo.StateDeleteRequested, 1),
		stateProject("p2", projectrepo.StateDeleting, 2),
	)
	pub := &recordingStatePublisher{}
	pub.setFailing("p1")
	relay := project.NewStateRelay(store, pub)

	// Act
	err := relay.Relay(context.Background())

	// Assert: error reported, p2 published and marked, p1 left for the next tick.
	if err == nil {
		t.Fatal("Relay returned nil despite a failed publish")
	}
	if got := pub.published(); len(got) != 1 || got[0].ProjectID != "p2" {
		t.Fatalf("published %+v, want only p2", got)
	}
	if marks := store.recordedMarks(); len(marks) != 1 || marks[0] != "p2@2" {
		t.Fatalf("marks = %v, want [p2@2] (a failed publish must not be marked)", marks)
	}

	// The broker recovers: the next tick delivers p1.
	pub.setFailing()
	if err := relay.Relay(context.Background()); err != nil {
		t.Fatalf("second Relay: %v", err)
	}
	if got := pub.published(); len(got) != 2 || got[1].ProjectID != "p1" {
		t.Fatalf("after recovery published %+v, want p1 delivered", got)
	}
}

func TestStateRelay_ReconcileRepublishesEveryProjectThatEverChangedStateWithoutTouchingPublishedMarks(t *testing.T) {
	// Arrange: everything already published, yet the broker may have lost a message (nats-server#7564).
	store := newFakeStateStore(
		stateProject("active", projectrepo.StateActive, 2), // back to ACTIVE: IAM must hear it even if that message was lost
		stateProject("never", projectrepo.StateActive, 0),
		stateProject("requested", projectrepo.StateDeleteRequested, 1),
		stateProject("deleting", projectrepo.StateDeleting, 3),
	)
	store.published = map[string]int64{"active": 2, "requested": 1, "deleting": 3}
	pub := &recordingStatePublisher{}
	relay := project.NewStateRelay(store, pub)

	// Act
	if err := relay.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}

	// Assert
	got := pub.published()
	if len(got) != 3 || got[0].ProjectID != "active" || got[1].ProjectID != "deleting" || got[2].ProjectID != "requested" {
		t.Fatalf("republished %+v, want active (v2), deleting and requested, not the never-changed project", got)
	}
	if marks := store.recordedMarks(); len(marks) != 0 {
		t.Fatalf("Reconcile marked %v; it must not change published bookkeeping", marks)
	}
}

func TestStateRelay_RunRelaysOnItsIntervalAndReconcilesOnItsOwnUntilCancelled(t *testing.T) {
	// Arrange
	store := newFakeStateStore(stateProject("p1", projectrepo.StateDeleteRequested, 1))
	pub := &recordingStatePublisher{}
	relay := project.NewStateRelay(store, pub)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	// Act: relay every 5ms, reconcile every 20ms.
	go func() { relay.Run(ctx, 5*time.Millisecond, 20*time.Millisecond, nil); close(done) }()
	deadline := time.After(3 * time.Second)
	for len(pub.published()) < 3 { // 1 relay + at least 2 reconcile republishes
		select {
		case <-deadline:
			t.Fatalf("only %d publishes within 3s", len(pub.published()))
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()

	// Assert
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancellation")
	}
}
