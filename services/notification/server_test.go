package notification

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/db/notificationrepo"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// fakeEventStore stands in for *notificationrepo.EventRepository.
type fakeEventStore struct {
	mu         sync.Mutex
	created    []notificationrepo.Event
	dupIDs     map[string]bool
	droppedIDs map[string]bool // events of a project the deletion cascade already removed
	failWith   error           // returned by CreateBatch for the whole call

	batchSizes []int // records len(events) for every CreateBatch call, to prove valid events of one PublishEvents call are stored in a single round trip rather than one per event
}

func (f *fakeEventStore) CreateBatch(_ context.Context, events []notificationrepo.Event) ([]notificationrepo.EventOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.batchSizes = append(f.batchSizes, len(events))
	if f.failWith != nil {
		return nil, f.failWith
	}
	outcomes := make([]notificationrepo.EventOutcome, len(events))
	for i, e := range events {
		if f.droppedIDs[e.ID] {
			outcomes[i] = notificationrepo.EventDropped
			continue
		}
		if f.dupIDs[e.ID] {
			outcomes[i] = notificationrepo.EventDuplicate
			continue
		}
		f.created = append(f.created, e)
	}
	return outcomes, nil
}

func (f *fakeEventStore) createdEvents() []notificationrepo.Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]notificationrepo.Event(nil), f.created...)
}

func (f *fakeEventStore) batchCalls() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.batchSizes...)
}

func testServer(store EventStore, metrics Metrics) *IngestServer {
	return NewIngestServer(IngestDeps{Store: store, Metrics: metrics})
}

func withTestServiceName(ctx context.Context) context.Context {
	return withServiceName(ctx, "project")
}

func TestPublishEventsEmptyRequestReturnsEmptyResponse(t *testing.T) {
	srv := testServer(&fakeEventStore{}, nil)
	resp, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), &notificationv1.PublishEventsRequest{}))
	if err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}
	if len(resp.GetResults()) != 0 {
		t.Fatalf("Results = %+v, want empty", resp.GetResults())
	}
}

func TestPublishEventsStoresAValidEventWithTheAuthenticatedSourceService(t *testing.T) {
	store := &fakeEventStore{}
	srv := testServer(store, nil)
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{validEvent()}}

	resp, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req))
	if err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}
	if len(resp.Results) != 1 || resp.Results[0].Status != notificationv1.EventStatus_EVENT_STATUS_ACCEPTED {
		t.Fatalf("Results = %+v, want one ACCEPTED result", resp.Results)
	}
	created := store.createdEvents()
	if len(created) != 1 {
		t.Fatalf("created = %+v, want one event", created)
	}
	if created[0].SourceService != "project" {
		t.Fatalf("SourceService = %q, want %q (from the authenticated context)", created[0].SourceService, "project")
	}
}

func TestPublishEventsStoresSeverity(t *testing.T) {
	store := &fakeEventStore{}
	srv := testServer(store, nil)
	e := validEvent()
	e.Severity = notificationv1.Severity_SEVERITY_WARNING
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{e}}

	if _, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req)); err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}
	if got := store.createdEvents()[0].Severity; got != "WARNING" {
		t.Fatalf("Severity = %q, want %q", got, "WARNING")
	}
}

func TestPublishEventsStoresEmptyPayloadAsAnEmptyJSONObject(t *testing.T) {
	// notification_events.payload is JSONB NOT NULL (db/notification
	// migrations 000001); an empty string is not valid JSON, so an event with
	// no payload must be stored as "{}", not "".
	store := &fakeEventStore{}
	srv := testServer(store, nil)
	e := validEvent()
	e.Payload = ""
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{e}}

	if _, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req)); err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}
	if got := store.createdEvents()[0].Payload; got != "{}" {
		t.Fatalf("Payload = %q, want %q", got, "{}")
	}
}

func TestPublishEventsRejectsInvalidEventWithoutStoringIt(t *testing.T) {
	store := &fakeEventStore{}
	srv := testServer(store, nil)
	bad := validEvent()
	bad.EventType = ""
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{bad}}

	resp, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req))
	if err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}
	if len(resp.Results) != 1 || resp.Results[0].Status != notificationv1.EventStatus_EVENT_STATUS_REJECTED_VALIDATION {
		t.Fatalf("Results = %+v, want one REJECTED_VALIDATION result", resp.Results)
	}
	if resp.Results[0].Reason == "" {
		t.Error("Reason is empty, want a human-readable rejection reason")
	}
	if got := len(store.createdEvents()); got != 0 {
		t.Fatalf("created %d events, want 0 (invalid event never stored)", got)
	}
}

func TestPublishEventsMixedValidAndInvalidPreservesOrder(t *testing.T) {
	store := &fakeEventStore{}
	srv := testServer(store, nil)
	bad := validEvent()
	bad.NotificationEventId = "not-a-ulid"
	good := validEvent()
	good.NotificationEventId = "01ARZ3NDEKTSV4RRFFQ69G5FAW"
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{bad, good}}

	resp, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req))
	if err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}
	if len(resp.Results) != 2 {
		t.Fatalf("Results = %+v, want 2 results", resp.Results)
	}
	if resp.Results[0].NotificationEventId != bad.NotificationEventId || resp.Results[0].Status != notificationv1.EventStatus_EVENT_STATUS_REJECTED_VALIDATION {
		t.Errorf("Results[0] = %+v, want REJECTED_VALIDATION for %q", resp.Results[0], bad.NotificationEventId)
	}
	if resp.Results[1].NotificationEventId != good.NotificationEventId || resp.Results[1].Status != notificationv1.EventStatus_EVENT_STATUS_ACCEPTED {
		t.Errorf("Results[1] = %+v, want ACCEPTED for %q", resp.Results[1], good.NotificationEventId)
	}
}

func TestPublishEventsDuplicateResendIsAcceptedIdempotently(t *testing.T) {
	store := &fakeEventStore{dupIDs: map[string]bool{validULID: true}}
	srv := testServer(store, nil)
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{validEvent()}}

	resp, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req))
	if err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}
	if len(resp.Results) != 1 || resp.Results[0].Status != notificationv1.EventStatus_EVENT_STATUS_ACCEPTED {
		t.Fatalf("Results = %+v, want ACCEPTED (idempotent resend, design doc 3.2節)", resp.Results)
	}
}

func TestPublishEventsStoreFailureAbortsTheWholeCall(t *testing.T) {
	store := &fakeEventStore{failWith: errors.New("connection reset")}
	srv := testServer(store, nil)
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{validEvent()}}

	_, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req))
	if status.Code(err) != codes.Internal {
		t.Fatalf("code = %v, want Internal (sender resends the whole batch)", status.Code(err))
	}
}

func TestPublishEventsStoresProjectIDOnlyForProjectScope(t *testing.T) {
	store := &fakeEventStore{}
	srv := testServer(store, nil)
	e := validEvent()
	e.Scope = notificationv1.Scope_SCOPE_PROJECT
	e.ProjectId = "00000000-0000-0000-0000-000000000001"
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{e}}

	if _, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req)); err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}
	created := store.createdEvents()[0]
	if created.ProjectID == nil || *created.ProjectID != e.ProjectId {
		t.Fatalf("ProjectID = %v, want %q", created.ProjectID, e.ProjectId)
	}
	if created.PrincipalID != nil {
		t.Fatalf("PrincipalID = %v, want nil for scope=PROJECT", created.PrincipalID)
	}
}

func TestPublishEventsStoresPrincipalIDOnlyForPrincipalScope(t *testing.T) {
	store := &fakeEventStore{}
	srv := testServer(store, nil)
	e := validEvent()
	e.Scope = notificationv1.Scope_SCOPE_PRINCIPAL
	e.PrincipalId = "u_123"
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{e}}

	if _, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req)); err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}
	created := store.createdEvents()[0]
	if created.PrincipalID == nil || *created.PrincipalID != e.PrincipalId {
		t.Fatalf("PrincipalID = %v, want %q", created.PrincipalID, e.PrincipalId)
	}
	if created.ProjectID != nil {
		t.Fatalf("ProjectID = %v, want nil for scope=PRINCIPAL", created.ProjectID)
	}
}

func TestPublishEventsRejectsRequestOverTheMaxEventsLimit(t *testing.T) {
	store := &fakeEventStore{}
	srv := NewIngestServer(IngestDeps{Store: store, MaxEventsPerRequest: 1})
	e1, e2 := validEvent(), validEvent()
	e2.NotificationEventId = "01ARZ3NDEKTSV4RRFFQ69G5FAW"
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{e1, e2}}

	_, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req))
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", status.Code(err))
	}
}

func TestPublishEventsWithoutAuthenticatedContextFailsClosed(t *testing.T) {
	srv := testServer(&fakeEventStore{}, nil)
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{validEvent()}}
	_, err := srv.PublishEvents(connecttest.WithRequest(t, context.Background(), req)) // no withServiceName: interceptor did not run
	if status.Code(err) != codes.Internal {
		t.Fatalf("code = %v, want Internal (misconfigured server, missing auth interceptor)", status.Code(err))
	}
}

func TestNewIngestServerPanicsOnNilStore(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewIngestServer with a nil Store: want a panic")
		}
	}()
	NewIngestServer(IngestDeps{})
}

// scopedEvent is a validEvent (passes validateEvent) re-scoped, with the
// project/principal field its scope requires.
func scopedEvent(id string, scope notificationv1.Scope) *notificationv1.NotificationEvent {
	e := validEvent()
	e.NotificationEventId = id
	e.Scope = scope
	switch scope {
	case notificationv1.Scope_SCOPE_PROJECT:
		e.ProjectId = "11111111-1111-4111-8111-111111111111"
	case notificationv1.Scope_SCOPE_PRINCIPAL:
		e.PrincipalId = "user-1"
	}
	return e
}

func TestPublishEventsQueuesAProjectScopeEventForFanOutInsteadOfResolvingItInline(t *testing.T) {
	// Arrange: resolving a large Project's recipients takes seconds, so the
	// call must only store the event and mark it pending; the fan-out worker
	// resolves it later. FanOutQueued is on whenever fan-out is configured.
	store := &fakeEventStore{}
	srv := NewIngestServer(IngestDeps{Store: store, FanOutQueued: true})
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{scopedEvent(validULID, notificationv1.Scope_SCOPE_PROJECT)}}

	// Act
	if _, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req)); err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}

	// Assert
	created := store.createdEvents()
	if len(created) != 1 || !created[0].FanOutPending {
		t.Fatalf("created = %+v, want one event with FanOutPending", created)
	}
}

func TestPublishEventsQueuesAnOperatorScopeEventForFanOut(t *testing.T) {
	store := &fakeEventStore{}
	srv := NewIngestServer(IngestDeps{Store: store, FanOutQueued: true})
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{scopedEvent(validULID, notificationv1.Scope_SCOPE_OPERATOR)}}

	if _, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req)); err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}

	created := store.createdEvents()
	if len(created) != 1 || !created[0].FanOutPending {
		t.Fatalf("created = %+v, want one event with FanOutPending", created)
	}
}

func TestPublishEventsDoesNotQueuePrincipalOrGlobalScopeEvents(t *testing.T) {
	// Their recipients are known without IAM (design doc 4章), so there is
	// nothing for the fan-out worker to resolve.
	store := &fakeEventStore{}
	srv := NewIngestServer(IngestDeps{Store: store, FanOutQueued: true})
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{
		scopedEvent("01ARZ3NDEKTSV4RRFFQ69G5FB1", notificationv1.Scope_SCOPE_PRINCIPAL),
		scopedEvent("01ARZ3NDEKTSV4RRFFQ69G5FB2", notificationv1.Scope_SCOPE_GLOBAL),
	}}

	if _, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req)); err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}

	created := store.createdEvents()
	if len(created) != 2 {
		t.Fatalf("created %d events, want 2", len(created))
	}
	for _, e := range created {
		if e.FanOutPending {
			t.Fatalf("event %s (scope %s) was queued for fan-out, want it left alone", e.ID, e.Scope)
		}
	}
}

func TestPublishEventsWithoutFanOutConfiguredStillStoresTheEvent(t *testing.T) {
	// FanOutQueued left off lets a worker not yet wired with IAM Admin/Authz
	// clients keep storing notification_events (Phase 3 behavior) without
	// leaving events pending that nothing would ever drain.
	store := &fakeEventStore{}
	srv := testServer(store, nil)
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{scopedEvent(validULID, notificationv1.Scope_SCOPE_PROJECT)}}

	if _, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req)); err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}
	created := store.createdEvents()
	if len(created) != 1 || created[0].FanOutPending {
		t.Fatalf("created = %+v, want one stored event that is not pending", created)
	}
}

func TestPublishEventsStoresAllValidEventsInOneCreateBatchCall(t *testing.T) {
	// the loadtest-notification-worker-publishevents record (git history)'s N+1
	// finding: one INSERT per event, in a loop, cost ~73x a single event's
	// latency for 100 events. PublishEvents must instead commit every valid
	// event of one call through a single EventStore.CreateBatch round trip.
	store := &fakeEventStore{}
	srv := testServer(store, nil)
	a, b, c := validEvent(), validEvent(), validEvent()
	a.NotificationEventId = "01ARZ3NDEKTSV4RRFFQ69G5FA1"
	b.NotificationEventId = "01ARZ3NDEKTSV4RRFFQ69G5FA2"
	c.NotificationEventId = "01ARZ3NDEKTSV4RRFFQ69G5FA3"
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{a, b, c}}

	if _, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req)); err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}
	if got := store.batchCalls(); len(got) != 1 || got[0] != 3 {
		t.Fatalf("CreateBatch calls = %v, want a single call of size 3", got)
	}
}

func TestPublishEventsSkipsCreateBatchWhenNoValidEvents(t *testing.T) {
	store := &fakeEventStore{}
	srv := testServer(store, nil)
	bad := validEvent()
	bad.EventType = ""
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{bad}}

	if _, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req)); err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}
	if got := store.batchCalls(); len(got) != 0 {
		t.Fatalf("CreateBatch calls = %v, want none (no valid events to store)", got)
	}
}

func TestPublishEventsMixedNewAndDuplicateEventsInOneCallAreBothAcceptedButOnlyTheNewOneIsNotified(t *testing.T) {
	// A resend mixed with new events in the same call must still be reported
	// ACCEPTED (design doc 3.2節) without re-notifying its already-notified
	// recipient, while the new event alongside it is notified normally - all
	// within the single CreateBatch call this refactor introduced.
	notifier := &fakeNotifier{}
	dup, fresh := validEvent(), validEvent()
	dup.NotificationEventId = "01ARZ3NDEKTSV4RRFFQ69G5FA1"
	fresh.NotificationEventId = "01ARZ3NDEKTSV4RRFFQ69G5FA2"
	store := &fakeEventStore{dupIDs: map[string]bool{dup.NotificationEventId: true}}
	srv := NewIngestServer(IngestDeps{Store: store, Notify: notifier})
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{dup, fresh}}

	resp, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req))

	if err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}
	if got := store.batchCalls(); len(got) != 1 || got[0] != 2 {
		t.Fatalf("CreateBatch calls = %v, want a single call of size 2", got)
	}
	if len(resp.Results) != 2 || resp.Results[0].Status != notificationv1.EventStatus_EVENT_STATUS_ACCEPTED || resp.Results[1].Status != notificationv1.EventStatus_EVENT_STATUS_ACCEPTED {
		t.Fatalf("Results = %+v, want both ACCEPTED", resp.Results)
	}
	if got := notifier.notified(); len(got) != 1 || got[0] != GlobalRecipient {
		t.Fatalf("notified = %v, want exactly one notify (the new event, not the duplicate resend)", got)
	}
}

func TestPublishEventsAnEventOfADeletedProjectIsAcceptedButNeitherFannedOutNorNotified(t *testing.T) {
	// Arrange: the Project deletion cascade already removed this project's
	// notifications (deleted_projects), so the store drops the event. Fanning
	// it out would fail - the event does not exist and the project's IAM data
	// may be gone too - and answering an error would make the sender resend the
	// same batch forever. It must be acknowledged, and nothing else.
	notifier := &fakeNotifier{}
	dropped := validEvent()
	store := &fakeEventStore{droppedIDs: map[string]bool{dropped.NotificationEventId: true}}
	srv := NewIngestServer(IngestDeps{Store: store, Notify: notifier, FanOutQueued: true})
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{dropped}}

	// Act
	resp, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req))

	// Assert
	if err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}
	if len(resp.Results) != 1 || resp.Results[0].Status != notificationv1.EventStatus_EVENT_STATUS_ACCEPTED {
		t.Fatalf("Results = %+v, want one ACCEPTED result", resp.Results)
	}
	if got := store.createdEvents(); len(got) != 0 {
		t.Fatalf("stored %v, want none for an event of a deleted project", got)
	}
	if got := notifier.notified(); len(got) != 0 {
		t.Fatalf("notified = %v, want none for an event of a deleted project", got)
	}
}

func TestPublishEventsADroppedEventDoesNotStopTheRestOfTheBatch(t *testing.T) {
	// Arrange: one call carries an event of a deleted project next to a fresh
	// event of a live one; only the fresh event is stored and notified.
	notifier := &fakeNotifier{}
	dropped, fresh := validEvent(), validEvent()
	dropped.NotificationEventId = "01ARZ3NDEKTSV4RRFFQ69G5FA1"
	fresh.NotificationEventId = "01ARZ3NDEKTSV4RRFFQ69G5FA2"
	store := &fakeEventStore{droppedIDs: map[string]bool{dropped.NotificationEventId: true}}
	srv := NewIngestServer(IngestDeps{Store: store, Notify: notifier, FanOutQueued: true})
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{dropped, fresh}}

	// Act
	resp, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req))

	// Assert
	if err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}
	if len(resp.Results) != 2 || resp.Results[0].Status != notificationv1.EventStatus_EVENT_STATUS_ACCEPTED || resp.Results[1].Status != notificationv1.EventStatus_EVENT_STATUS_ACCEPTED {
		t.Fatalf("Results = %+v, want both ACCEPTED", resp.Results)
	}
	if got := store.createdEvents(); len(got) != 1 || got[0].ID != fresh.NotificationEventId {
		t.Fatalf("stored %v, want only [%s]", got, fresh.NotificationEventId)
	}
	if got := notifier.notified(); len(got) != 1 {
		t.Fatalf("notified = %v, want exactly one notify (the fresh event)", got)
	}
}
