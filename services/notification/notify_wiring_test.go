package notification

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// fakeNotifier stands in for *notificationrepo.EventRepository's Notify and
// NotifyBatch.
type fakeNotifier struct {
	err error

	mu         sync.Mutex
	calls      []string
	batchCalls int
}

func (f *fakeNotifier) Notify(_ context.Context, recipientID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, recipientID)
	return f.err
}

func (f *fakeNotifier) NotifyBatch(_ context.Context, recipientIDs []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.batchCalls++
	f.calls = append(f.calls, recipientIDs...)
	return f.err
}

func (f *fakeNotifier) notified() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeNotifier) batchCallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.batchCalls
}

func TestPublishEvents_NotifiesThePrincipalDirectlyForPrincipalScope(t *testing.T) {
	// Arrange: PRINCIPAL's sole recipient is already known at store time, no
	// FanOut round trip needed (design doc 6章).
	notifier := &fakeNotifier{}
	srv := NewIngestServer(IngestDeps{Store: &fakeEventStore{}, Notify: notifier})
	e := validEvent()
	e.Scope = notificationv1.Scope_SCOPE_PRINCIPAL
	e.PrincipalId = "user-1"
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{e}}

	// Act
	if _, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req)); err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}

	// Assert
	if got := notifier.notified(); len(got) != 1 || got[0] != "user-1" {
		t.Fatalf("notified = %v, want [user-1]", got)
	}
}

func TestPublishEvents_NotifiesGlobalRecipientForGlobalScope(t *testing.T) {
	// Arrange
	notifier := &fakeNotifier{}
	srv := NewIngestServer(IngestDeps{Store: &fakeEventStore{}, Notify: notifier})
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{validEvent()}} // GLOBAL

	// Act
	if _, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req)); err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}

	// Assert
	if got := notifier.notified(); len(got) != 1 || got[0] != GlobalRecipient {
		t.Fatalf("notified = %v, want [%s]", got, GlobalRecipient)
	}
}

func TestPublishEvents_DoesNotNotifyDirectlyForProjectScope(t *testing.T) {
	// Arrange: PROJECT/OPERATOR recipients are not known until FanOut
	// resolves them via IAM, so the store step must not guess.
	notifier := &fakeNotifier{}
	srv := NewIngestServer(IngestDeps{Store: &fakeEventStore{}, Notify: notifier, FanOutQueued: true})
	e := validEvent()
	e.Scope = notificationv1.Scope_SCOPE_PROJECT
	e.ProjectId = "00000000-0000-0000-0000-000000000001"
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{e}}

	// Act
	if _, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req)); err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}

	// Assert
	if got := notifier.notified(); len(got) != 0 {
		t.Fatalf("notified directly = %v, want none (FanOut notifies PROJECT/OPERATOR recipients)", got)
	}
}

func TestPublishEvents_DoesNotReNotifyOnADuplicateResend(t *testing.T) {
	// Arrange: the event was already stored (and notified) on a previous
	// attempt; a resend must not wake watchers again for the same event.
	notifier := &fakeNotifier{}
	store := &fakeEventStore{dupIDs: map[string]bool{validULID: true}}
	srv := NewIngestServer(IngestDeps{Store: store, Notify: notifier})
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{validEvent()}}

	// Act
	if _, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req)); err != nil {
		t.Fatalf("PublishEvents: %v", err)
	}

	// Assert
	if got := notifier.notified(); len(got) != 0 {
		t.Fatalf("notified = %v, want none for a duplicate resend", got)
	}
}

func TestPublishEvents_SucceedsEvenWhenNotifyFails(t *testing.T) {
	// Arrange: Notify is best-effort (design doc 6章 - notification_events is
	// the source of truth, not the NOTIFY channel), so its failure must not
	// fail the whole write, unlike a real Store.Create failure.
	notifier := &fakeNotifier{err: errors.New("notify unavailable")}
	srv := NewIngestServer(IngestDeps{Store: &fakeEventStore{}, Notify: notifier})
	req := &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{validEvent()}}

	// Act
	resp, err := srv.PublishEvents(connecttest.WithRequest(t, withTestServiceName(context.Background()), req))

	// Assert
	if err != nil {
		t.Fatalf("PublishEvents: %v, want nil even though Notify failed", err)
	}
	if resp.Results[0].Status != notificationv1.EventStatus_EVENT_STATUS_ACCEPTED {
		t.Fatalf("status = %v, want ACCEPTED", resp.Results[0].Status)
	}
}

func TestFanOutService_NotifiesEachResolvedProjectRecipient(t *testing.T) {
	// Arrange
	roleBindings := &fakeRoleBindingLister{bindings: []*iamv1.RoleBinding{roleBinding(userPrincipal("user-1"))}}
	permissions := &fakePermissionChecker2{allowed: map[string]bool{"user-1": true}}
	resolver := NewRecipientResolver(roleBindings, &fakeGroupMemberLister{}, &fakeOperatorLister{}, permissions, nil)
	notifier := &fakeNotifier{}
	fanOut := NewFanOutService(resolver, &fakeRecipientStore{}, notifier, nil)

	// Act
	if err := fanOut.FanOut(context.Background(), "event-1", projectScopeEvent("project-1"), "build"); err != nil {
		t.Fatalf("FanOut: %v", err)
	}

	// Assert
	if got := notifier.notified(); len(got) != 1 || got[0] != "user-1" {
		t.Fatalf("notified = %v, want [user-1]", got)
	}
}

func TestFanOutService_NotifiesEachResolvedOperator(t *testing.T) {
	// Arrange
	operators := &fakeOperatorLister{userIDs: []string{"op-1", "op-2"}}
	resolver := NewRecipientResolver(&fakeRoleBindingLister{}, &fakeGroupMemberLister{}, operators, &fakePermissionChecker2{}, nil)
	notifier := &fakeNotifier{}
	fanOut := NewFanOutService(resolver, &fakeRecipientStore{}, notifier, nil)

	// Act
	if err := fanOut.FanOut(context.Background(), "event-1", operatorScopeEvent(), "build"); err != nil {
		t.Fatalf("FanOut: %v", err)
	}

	// Assert
	if got := notifier.notified(); !equalStrings(got, []string{"op-1", "op-2"}) {
		t.Fatalf("notified = %v, want [op-1 op-2]", got)
	}
}

func TestFanOutService_NotifiesResolvedRecipientsInASingleBatchCall(t *testing.T) {
	// Arrange: FanOut must not loop a per-recipient Notify call for a
	// PROJECT/OPERATOR event - that per-recipient pg_notify round trip is
	// the residual marginal cost
	// the loadtest-notification-worker-publishevents record (git history)'s
	// Resolution section flags after the CreateBatch storage fix.
	operators := &fakeOperatorLister{userIDs: []string{"op-1", "op-2", "op-3"}}
	resolver := NewRecipientResolver(&fakeRoleBindingLister{}, &fakeGroupMemberLister{}, operators, &fakePermissionChecker2{}, nil)
	notifier := &fakeNotifier{}
	fanOut := NewFanOutService(resolver, &fakeRecipientStore{}, notifier, nil)

	// Act
	if err := fanOut.FanOut(context.Background(), "event-1", operatorScopeEvent(), "build"); err != nil {
		t.Fatalf("FanOut: %v", err)
	}

	// Assert
	if got := notifier.batchCallCount(); got != 1 {
		t.Fatalf("NotifyBatch call count = %d, want 1 for 3 recipients", got)
	}
}

func TestFanOutService_SucceedsEvenWhenNotifyFails(t *testing.T) {
	// Arrange
	operators := &fakeOperatorLister{userIDs: []string{"op-1"}}
	resolver := NewRecipientResolver(&fakeRoleBindingLister{}, &fakeGroupMemberLister{}, operators, &fakePermissionChecker2{}, nil)
	notifier := &fakeNotifier{err: errors.New("notify unavailable")}
	fanOut := NewFanOutService(resolver, &fakeRecipientStore{}, notifier, nil)

	// Act
	err := fanOut.FanOut(context.Background(), "event-1", operatorScopeEvent(), "build")

	// Assert
	if err != nil {
		t.Fatalf("FanOut: %v, want nil even though Notify failed", err)
	}
}

func TestFanOutService_DoesNotNotifyWhenNoRecipientsResolved(t *testing.T) {
	// Arrange: no operators registered.
	resolver := NewRecipientResolver(&fakeRoleBindingLister{}, &fakeGroupMemberLister{}, &fakeOperatorLister{}, &fakePermissionChecker2{}, nil)
	notifier := &fakeNotifier{}
	fanOut := NewFanOutService(resolver, &fakeRecipientStore{}, notifier, nil)

	// Act
	if err := fanOut.FanOut(context.Background(), "event-1", operatorScopeEvent(), "build"); err != nil {
		t.Fatalf("FanOut: %v", err)
	}

	// Assert
	if got := notifier.notified(); len(got) != 0 {
		t.Fatalf("notified = %v, want none", got)
	}
}
