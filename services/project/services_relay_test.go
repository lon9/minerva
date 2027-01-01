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
	"github.com/lon9/minerva/pkg/projectservices"
	"github.com/lon9/minerva/services/project"
)

// fakeServicesStore is an in-memory outbox for the services relay: it lists
// snapshots with version > published version and records MarkServicesPublished.
type fakeServicesStore struct {
	mu        sync.Mutex
	snapshots map[string]projectrepo.ServicesSnapshot
	published map[string]int64
	marks     []string // "id@version" per MarkServicesPublished call
	listErr   error
}

func newFakeServicesStore(ss ...projectrepo.ServicesSnapshot) *fakeServicesStore {
	s := &fakeServicesStore{snapshots: map[string]projectrepo.ServicesSnapshot{}, published: map[string]int64{}}
	for _, snap := range ss {
		s.snapshots[snap.ProjectID] = snap
	}
	return s
}

func (s *fakeServicesStore) ListUnpublishedServices(_ context.Context, limit int) ([]projectrepo.ServicesSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	var out []projectrepo.ServicesSnapshot
	for _, snap := range s.snapshots {
		if snap.Version > s.published[snap.ProjectID] {
			out = append(out, snap)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ProjectID < out[j].ProjectID })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *fakeServicesStore) MarkServicesPublished(_ context.Context, projectID string, version int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.marks = append(s.marks, fmt.Sprintf("%s@%d", projectID, version))
	if version > s.published[projectID] {
		s.published[projectID] = version
	}
	return nil
}

func (s *fakeServicesStore) ListServicesChanged(context.Context) ([]projectrepo.ServicesSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []projectrepo.ServicesSnapshot
	for _, snap := range s.snapshots {
		if snap.Version > 0 || len(snap.Services) > 0 {
			out = append(out, snap)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ProjectID < out[j].ProjectID })
	return out, nil
}

func (s *fakeServicesStore) recordedMarks() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.marks...)
}

// recordingServicesPublisher records published events and can fail for chosen projects.
type recordingServicesPublisher struct {
	mu     sync.Mutex
	events []projectservices.Event
	failOn map[string]error
}

func (p *recordingServicesPublisher) PublishServices(_ context.Context, ev projectservices.Event) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.failOn[ev.ProjectID]; err != nil {
		return err
	}
	p.events = append(p.events, ev)
	return nil
}

func (p *recordingServicesPublisher) published() []projectservices.Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]projectservices.Event(nil), p.events...)
}

func snap(id string, version int64, services ...string) projectrepo.ServicesSnapshot {
	return projectrepo.ServicesSnapshot{ProjectID: id, Version: version, Services: services}
}

func TestServicesRelay_PublishesTheWholeSetOfEachChangedProjectThenMarksThatVersionPublished(t *testing.T) {
	// Arrange
	store := newFakeServicesStore(snap("p1", 2, "config", "storage"), snap("p2", 1, "storage"))
	pub := &recordingServicesPublisher{}
	relay := project.NewServicesRelay(store, pub)

	// Act
	err := relay.Relay(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Relay: %v", err)
	}
	got := pub.published()
	if len(got) != 2 {
		t.Fatalf("published %+v, want 2 events", got)
	}
	if got[0].ProjectID != "p1" || got[0].Version != 2 || len(got[0].EnabledServices) != 2 {
		t.Errorf("first event = %+v, want p1 v2 with both services", got[0])
	}
	if want := []string{"p1@2", "p2@1"}; fmt.Sprint(store.recordedMarks()) != fmt.Sprint(want) {
		t.Errorf("marks = %v, want %v", store.recordedMarks(), want)
	}
}

func TestServicesRelay_PublishesAnEmptySetWhenTheLastServiceWasDisabled(t *testing.T) {
	// Arrange
	store := newFakeServicesStore(snap("p1", 2))
	pub := &recordingServicesPublisher{}

	// Act
	err := project.NewServicesRelay(store, pub).Relay(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Relay: %v", err)
	}
	got := pub.published()
	if len(got) != 1 || len(got[0].EnabledServices) != 0 || got[0].Version != 2 {
		t.Fatalf("published %+v, want one event with an empty set at version 2", got)
	}
}

func TestServicesRelay_ALaterTickDoesNotRepublishAnAlreadyPublishedVersion(t *testing.T) {
	// Arrange
	store := newFakeServicesStore(snap("p1", 1, "storage"))
	pub := &recordingServicesPublisher{}
	relay := project.NewServicesRelay(store, pub)
	_ = relay.Relay(context.Background())

	// Act
	err := relay.Relay(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("second Relay: %v", err)
	}
	if got := pub.published(); len(got) != 1 {
		t.Fatalf("published %d events across two ticks, want 1", len(got))
	}
}

func TestServicesRelay_AFailedPublishIsNotMarkedAndIsRetriedWhileOthersProceed(t *testing.T) {
	// Arrange
	store := newFakeServicesStore(snap("p1", 1, "storage"), snap("p2", 1, "config"))
	pub := &recordingServicesPublisher{failOn: map[string]error{"p1": errors.New("broker down")}}
	relay := project.NewServicesRelay(store, pub)

	// Act
	err := relay.Relay(context.Background())

	// Assert: p1 failed and stays unmarked; p2 went through.
	if err == nil {
		t.Fatal("Relay returned nil although a publish failed")
	}
	if want := []string{"p2@1"}; fmt.Sprint(store.recordedMarks()) != fmt.Sprint(want) {
		t.Fatalf("marks = %v, want %v", store.recordedMarks(), want)
	}
	pub.mu.Lock()
	pub.failOn = nil
	pub.mu.Unlock()
	if err := relay.Relay(context.Background()); err != nil {
		t.Fatalf("retry Relay: %v", err)
	}
	if want := []string{"p2@1", "p1@1"}; fmt.Sprint(store.recordedMarks()) != fmt.Sprint(want) {
		t.Fatalf("marks after retry = %v, want %v", store.recordedMarks(), want)
	}
}

func TestServicesRelay_RelayReturnsTheListErrorWithoutPublishing(t *testing.T) {
	// Arrange
	store := newFakeServicesStore()
	store.listErr = errors.New("db down")
	pub := &recordingServicesPublisher{}

	// Act
	err := project.NewServicesRelay(store, pub).Relay(context.Background())

	// Assert
	if err == nil {
		t.Fatal("Relay returned nil although listing failed")
	}
	if got := pub.published(); len(got) != 0 {
		t.Fatalf("published %+v despite the list error", got)
	}
}

func TestServicesRelay_ReconcileRepublishesEveryProjectThatEverChangedItsServicesWithoutTouchingPublishedMarks(t *testing.T) {
	// Arrange: p1 is already published; p2 disabled its last service (IAM must
	// hear that nothing is enabled any more); p3 never changed.
	store := newFakeServicesStore(snap("p1", 3, "storage"), snap("p2", 4), snap("p3", 0))
	store.published["p1"] = 3
	pub := &recordingServicesPublisher{}

	// Act
	err := project.NewServicesRelay(store, pub).Reconcile(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	got := pub.published()
	if len(got) != 2 || got[0].ProjectID != "p1" || got[0].Version != 3 || got[1].ProjectID != "p2" || got[1].Version != 4 || len(got[1].EnabledServices) != 0 {
		t.Fatalf("published %+v, want p1 at v3 and p2 at v4 with no services (not p3)", got)
	}
	if marks := store.recordedMarks(); len(marks) != 0 {
		t.Fatalf("Reconcile touched the published marks: %v", marks)
	}
}

func TestServicesRelay_RunReconcilesOnceAtStartupSoADeployHealsWithoutWaitingForTheNextChange(t *testing.T) {
	// Arrange: p1 enabled a service before services_version existed (version 0,
	// nothing to relay), so only a reconcile can tell IAM about it.
	store := newFakeServicesStore(snap("p1", 0, "storage"))
	pub := &recordingServicesPublisher{}
	relay := project.NewServicesRelay(store, pub)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	// Act: the intervals are far longer than the test.
	go func() {
		defer close(done)
		relay.Run(ctx, time.Hour, time.Hour, nil)
	}()
	deadline := time.After(5 * time.Second)
	for len(pub.published()) == 0 {
		select {
		case <-deadline:
			cancel()
			<-done
			t.Fatal("Run did not reconcile at startup")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	<-done

	// Assert
	got := pub.published()
	if got[0].ProjectID != "p1" || len(got[0].EnabledServices) != 1 {
		t.Fatalf("published %+v, want p1's enabled services", got)
	}
}

func TestServicesRelay_StampsEventsWithTheCurrentTime(t *testing.T) {
	// Arrange
	now := time.Date(2026, 10, 7, 9, 30, 0, 0, time.UTC)
	store := newFakeServicesStore(snap("p1", 1, "storage"))
	pub := &recordingServicesPublisher{}
	relay := project.NewServicesRelay(store, pub, project.WithServicesRelayClock(func() time.Time { return now }))

	// Act
	_ = relay.Relay(context.Background())

	// Assert
	got := pub.published()
	if len(got) != 1 || !got[0].OccurredAt.Equal(now) {
		t.Fatalf("published %+v, want OccurredAt %v", got, now)
	}
}
