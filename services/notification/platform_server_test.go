package notification

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	"github.com/lon9/minerva/db/notificationrepo"
	"github.com/lon9/minerva/pkg/platformevents"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
	"github.com/lon9/minerva/proto/paas/notification/v1/notificationv1connect"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// fakeEventSender is a test double for EventSender: it records the last
// Record call and lets a test control what Flush returns.
type fakeEventSender struct {
	calls    int
	gotEvent platformevents.Event
	flushErr error
}

func (f *fakeEventSender) Record(_ context.Context, e platformevents.Event) {
	f.calls++
	f.gotEvent = e
}

func (f *fakeEventSender) Flush(context.Context) error { return f.flushErr }

// withOperator stamps req with the headers ForwardAuth sets for a Platform
// Operator (ADR-0049: is_operator claim), on top of the ordinary principal
// headers withUser sets.
func withOperator[T any](req *T, id string) *T {
	req = withUser(req, id)
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")
	return req
}

func newPlatformServerForTest(events *fakeEventReader, reads *fakeReadWriter) *PlatformServer {
	return newPlatformServerForTestWithSender(events, reads, &fakeEventSender{})
}

func newPlatformServerForTestWithSender(events *fakeEventReader, reads *fakeReadWriter, sender EventSender) *PlatformServer {
	srv, err := NewPlatformServer(QueryDeps{Events: events, Reads: reads, Broker: NewBroker()}, sender)
	if err != nil {
		panic(err)
	}
	return srv
}

func TestPlatformServerImplementsTheNotificationPlatformAdminServiceHandler(t *testing.T) {
	var _ notificationv1connect.NotificationPlatformAdminServiceHandler = newPlatformServerForTest(&fakeEventReader{}, &fakeReadWriter{})
}

func TestNewPlatformServerRefusesToStartWithoutAnEventReader(t *testing.T) {
	_, err := NewPlatformServer(QueryDeps{Reads: &fakeReadWriter{}, Broker: NewBroker()}, &fakeEventSender{})
	if err == nil {
		t.Fatal("NewPlatformServer accepted a nil EventReader")
	}
}

func TestNewPlatformServerRefusesToStartWithoutAReadWriter(t *testing.T) {
	_, err := NewPlatformServer(QueryDeps{Events: &fakeEventReader{}, Broker: NewBroker()}, &fakeEventSender{})
	if err == nil {
		t.Fatal("NewPlatformServer accepted a nil ReadWriter")
	}
}

func TestNewPlatformServerRefusesToStartWithoutABroker(t *testing.T) {
	_, err := NewPlatformServer(QueryDeps{Events: &fakeEventReader{}, Reads: &fakeReadWriter{}}, &fakeEventSender{})
	if err == nil {
		t.Fatal("NewPlatformServer accepted a nil Broker")
	}
}

func TestNewPlatformServerRefusesToStartWithoutASender(t *testing.T) {
	_, err := NewPlatformServer(QueryDeps{Events: &fakeEventReader{}, Reads: &fakeReadWriter{}, Broker: NewBroker()}, nil)
	if err == nil {
		t.Fatal("NewPlatformServer accepted a nil EventSender")
	}
}

func TestListNotificationsOnPlatformServerRejectsARequestWithoutACaller(t *testing.T) {
	srv := newPlatformServerForTest(&fakeEventReader{}, &fakeReadWriter{})

	_, err := srv.ListNotifications(connecttest.WithRequest(t, context.Background(), &notificationv1.ListNotificationsRequest{}))

	wantCode(t, err, connect.CodeUnauthenticated)
}

func TestListNotificationsOnPlatformServerDeniesCallersWhoAreNotOperators(t *testing.T) {
	srv := newPlatformServerForTest(&fakeEventReader{}, &fakeReadWriter{})
	req := withUser(&notificationv1.ListNotificationsRequest{}, "user-1")

	_, err := srv.ListNotifications(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodePermissionDenied)
}

func TestListNotificationsOnPlatformServerUsesTheOperatorsOwnPrincipalAsRecipient(t *testing.T) {
	events := &fakeEventReader{}
	srv := newPlatformServerForTest(events, &fakeReadWriter{})
	req := withOperator(&notificationv1.ListNotificationsRequest{UnreadOnly: true}, "op-1")

	_, err := srv.ListNotifications(connecttest.WithRequest(t, context.Background(), req))

	if err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	if events.gotListRecipient != "op-1" {
		t.Errorf("recipient = %q, want %q", events.gotListRecipient, "op-1")
	}
	if !events.gotListOpts.UnreadOnly {
		t.Errorf("UnreadOnly not passed through")
	}
}

func TestMarkAsReadOnPlatformServerRejectsARequestWithoutACaller(t *testing.T) {
	srv := newPlatformServerForTest(&fakeEventReader{}, &fakeReadWriter{})

	_, err := srv.MarkAsRead(connecttest.WithRequest(t, context.Background(), &notificationv1.MarkAsReadRequest{NotificationId: testEventID}))

	wantCode(t, err, connect.CodeUnauthenticated)
}

func TestMarkAsReadOnPlatformServerDeniesCallersWhoAreNotOperators(t *testing.T) {
	srv := newPlatformServerForTest(&fakeEventReader{visible: map[string]bool{testEventID: true}}, &fakeReadWriter{})
	req := withUser(&notificationv1.MarkAsReadRequest{NotificationId: testEventID}, "user-1")

	_, err := srv.MarkAsRead(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodePermissionDenied)
}

func TestMarkAsReadOnPlatformServerMarksTheOperatorsOwnNotificationRead(t *testing.T) {
	reads := &fakeReadWriter{}
	events := &fakeEventReader{visible: map[string]bool{testEventID: true}}
	srv := newPlatformServerForTest(events, reads)
	req := withOperator(&notificationv1.MarkAsReadRequest{NotificationId: testEventID}, "op-1")

	_, err := srv.MarkAsRead(connecttest.WithRequest(t, context.Background(), req))

	if err != nil {
		t.Fatalf("MarkAsRead: %v", err)
	}
	if reads.gotMarkReadRecipient != "op-1" || reads.gotMarkReadEventID != testEventID {
		t.Errorf("MarkRead recipient/eventID = %q/%q, want %q/%q", reads.gotMarkReadRecipient, reads.gotMarkReadEventID, "op-1", testEventID)
	}
}

// newPlatformWatchTestServer mounts srv behind a real Connect handler, same
// reason as newWatchTestServer in watch_notifications_test.go: server
// streaming's connect.ServerStream has no exported constructor.
func newPlatformWatchTestServer(t *testing.T, srv notificationv1connect.NotificationPlatformAdminServiceHandler) notificationv1connect.NotificationPlatformAdminServiceClient {
	t.Helper()
	rpc := connect.NewServer()
	notificationv1connect.RegisterNotificationPlatformAdminServiceHandler(rpc, srv)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpc)
	httpSrv := httptest.NewServer(mux)
	t.Cleanup(httpSrv.Close)
	return notificationv1connect.NewNotificationPlatformAdminServiceClient(connect.NewClient(connecthttp.NewTransport(httpSrv.Client(), httpSrv.URL, connecthttp.WithReadMaxBytes(0))))
}

func TestWatchNotificationsOnPlatformServerDeniesCallersWhoAreNotOperators(t *testing.T) {
	srv := newPlatformServerForTest(&fakeEventReader{}, &fakeReadWriter{})
	client := newPlatformWatchTestServer(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req := withUser(&notificationv1.WatchNotificationsRequest{}, "user-1")

	stream, err := client.WatchNotifications(connecttest.ClientRequest(ctx, req))
	if err != nil {
		t.Fatalf("WatchNotifications: %v", err)
	}
	defer stream.Close()

	if _, err = stream.Receive(); err == nil {
		t.Fatal("Receive succeeded, want PermissionDenied")
	}
	wantCode(t, err, connect.CodePermissionDenied)
}

func TestSendNotificationRejectsARequestWithoutACaller(t *testing.T) {
	srv := newPlatformServerForTest(&fakeEventReader{}, &fakeReadWriter{})

	_, err := srv.SendNotification(connecttest.WithRequest(t, context.Background(), &notificationv1.SendNotificationRequest{Scope: notificationv1.Scope_SCOPE_GLOBAL, Message: "hi"}))

	wantCode(t, err, connect.CodeUnauthenticated)
}

func TestSendNotificationDeniesCallersWhoAreNotOperators(t *testing.T) {
	srv := newPlatformServerForTest(&fakeEventReader{}, &fakeReadWriter{})
	req := withUser(&notificationv1.SendNotificationRequest{Scope: notificationv1.Scope_SCOPE_GLOBAL, Message: "hi"}, "user-1")

	_, err := srv.SendNotification(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodePermissionDenied)
}

// withTrustedSystemService stamps req with the headers ForwardAuth sets for a
// trusted system service account (platform automation).
func withTrustedSystemService[T any](req *T, id string) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, id)
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	return req
}

func TestSendNotificationAdmitsATrustedSystemService(t *testing.T) {
	// Arrange
	sender := &fakeEventSender{}
	srv := newPlatformServerForTestWithSender(&fakeEventReader{}, &fakeReadWriter{}, sender)
	req := withTrustedSystemService(&notificationv1.SendNotificationRequest{Scope: notificationv1.Scope_SCOPE_GLOBAL, Message: "maintenance"}, "sa-automation")

	// Act
	_, err := srv.SendNotification(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("SendNotification: %v", err)
	}
	if sender.calls != 1 {
		t.Errorf("sender calls = %d, want 1", sender.calls)
	}
}

func TestOwnInboxRPCsAdmitATrustedSystemService(t *testing.T) {
	// Arrange: notifications are keyed by principal id alone, and the fan-out
	// delivers to service accounts too, so a trusted system service has an inbox.
	events := &fakeEventReader{}
	srv := newPlatformServerForTest(events, &fakeReadWriter{})

	// Act
	_, listErr := srv.ListNotifications(connecttest.WithRequest(t, context.Background(), withTrustedSystemService(&notificationv1.ListNotificationsRequest{}, "sa-automation")))
	_, readErr := srv.MarkAsRead(connecttest.WithRequest(t, context.Background(), withTrustedSystemService(&notificationv1.MarkAsReadRequest{NotificationId: "n-1"}, "sa-automation")))

	// Assert: neither is refused at the guard (MarkAsRead may report the fake's not-found)
	if listErr != nil {
		t.Errorf("ListNotifications: %v", listErr)
	}
	if connect.CodeOf(readErr) == connect.CodePermissionDenied {
		t.Errorf("MarkAsRead denied a trusted system service: %v", readErr)
	}
}

func TestSendNotificationRejectsAnUnspecifiedScope(t *testing.T) {
	srv := newPlatformServerForTest(&fakeEventReader{}, &fakeReadWriter{})
	req := withOperator(&notificationv1.SendNotificationRequest{Message: "hi"}, "op-1")

	_, err := srv.SendNotification(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInvalidArgument)
}

func TestSendNotificationRejectsAnEmptyMessage(t *testing.T) {
	srv := newPlatformServerForTest(&fakeEventReader{}, &fakeReadWriter{})
	req := withOperator(&notificationv1.SendNotificationRequest{Scope: notificationv1.Scope_SCOPE_GLOBAL}, "op-1")

	_, err := srv.SendNotification(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInvalidArgument)
}

func TestSendNotificationRejectsAMessageLongerThanTheEventTypeCap(t *testing.T) {
	srv := newPlatformServerForTest(&fakeEventReader{}, &fakeReadWriter{})
	tooLong := strings.Repeat("a", maxEventTypeLength+1)
	req := withOperator(&notificationv1.SendNotificationRequest{Scope: notificationv1.Scope_SCOPE_GLOBAL, Message: tooLong}, "op-1")

	_, err := srv.SendNotification(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInvalidArgument)
}

func TestSendNotificationRejectsProjectScopeWithoutAProjectID(t *testing.T) {
	srv := newPlatformServerForTest(&fakeEventReader{}, &fakeReadWriter{})
	req := withOperator(&notificationv1.SendNotificationRequest{Scope: notificationv1.Scope_SCOPE_PROJECT, Message: "hi"}, "op-1")

	_, err := srv.SendNotification(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInvalidArgument)
}

func TestSendNotificationRejectsPrincipalScopeWithoutAPrincipalID(t *testing.T) {
	srv := newPlatformServerForTest(&fakeEventReader{}, &fakeReadWriter{})
	req := withOperator(&notificationv1.SendNotificationRequest{Scope: notificationv1.Scope_SCOPE_PRINCIPAL, Message: "hi"}, "op-1")

	_, err := srv.SendNotification(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInvalidArgument)
}

func TestSendNotificationReturnsUnavailableWhenFlushFails(t *testing.T) {
	sender := &fakeEventSender{flushErr: errors.New("worker unreachable")}
	srv := newPlatformServerForTestWithSender(&fakeEventReader{}, &fakeReadWriter{}, sender)
	req := withOperator(&notificationv1.SendNotificationRequest{Scope: notificationv1.Scope_SCOPE_GLOBAL, Message: "hi"}, "op-1")

	_, err := srv.SendNotification(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeUnavailable)
}

func TestSendNotificationSendsEachScopeAsTheMatchingPlatformeventsEvent(t *testing.T) {
	tests := []struct {
		name        string
		scope       notificationv1.Scope
		projectID   string
		principalID string
		wantScope   platformevents.Scope
	}{
		{name: "principal", scope: notificationv1.Scope_SCOPE_PRINCIPAL, principalID: "user-1", wantScope: platformevents.ScopePrincipal},
		{name: "project", scope: notificationv1.Scope_SCOPE_PROJECT, projectID: "11111111-1111-1111-1111-111111111111", wantScope: platformevents.ScopeProject},
		{name: "global", scope: notificationv1.Scope_SCOPE_GLOBAL, wantScope: platformevents.ScopeGlobal},
		{name: "operator", scope: notificationv1.Scope_SCOPE_OPERATOR, wantScope: platformevents.ScopeOperator},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			sender := &fakeEventSender{}
			srv := newPlatformServerForTestWithSender(&fakeEventReader{}, &fakeReadWriter{}, sender)
			req := withOperator(&notificationv1.SendNotificationRequest{
				Scope:       tc.scope,
				ProjectId:   tc.projectID,
				PrincipalId: tc.principalID,
				Message:     "maintenance at 22:00 UTC",
			}, "op-1")

			// Act
			resp, err := srv.SendNotification(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			if err != nil {
				t.Fatalf("SendNotification: %v", err)
			}
			if sender.calls != 1 {
				t.Fatalf("Record calls = %d, want 1", sender.calls)
			}
			if sender.gotEvent.Scope != tc.wantScope {
				t.Errorf("Scope = %v, want %v", sender.gotEvent.Scope, tc.wantScope)
			}
			if sender.gotEvent.ProjectID != tc.projectID {
				t.Errorf("ProjectID = %q, want %q", sender.gotEvent.ProjectID, tc.projectID)
			}
			if sender.gotEvent.PrincipalID != tc.principalID {
				t.Errorf("PrincipalID = %q, want %q", sender.gotEvent.PrincipalID, tc.principalID)
			}
			if sender.gotEvent.EventType != "maintenance at 22:00 UTC" {
				t.Errorf("EventType = %q, want the message verbatim", sender.gotEvent.EventType)
			}
			if sender.gotEvent.Payload != "" {
				t.Errorf("Payload = %q, want empty (no special-casing)", sender.gotEvent.Payload)
			}
			if sender.gotEvent.ID == "" {
				t.Error("ID is empty, want a generated ULID")
			}
			if resp.GetNotificationId() != sender.gotEvent.ID {
				t.Errorf("NotificationId = %q, want %q", resp.GetNotificationId(), sender.gotEvent.ID)
			}
		})
	}
}

func TestSendNotificationDefaultsUnspecifiedSeverityToInfo(t *testing.T) {
	sender := &fakeEventSender{}
	srv := newPlatformServerForTestWithSender(&fakeEventReader{}, &fakeReadWriter{}, sender)
	req := withOperator(&notificationv1.SendNotificationRequest{Scope: notificationv1.Scope_SCOPE_GLOBAL, Message: "hi"}, "op-1")

	if _, err := srv.SendNotification(connecttest.WithRequest(t, context.Background(), req)); err != nil {
		t.Fatalf("SendNotification: %v", err)
	}
	if sender.gotEvent.Severity != platformevents.SeverityInfo {
		t.Errorf("Severity = %q, want INFO (default)", sender.gotEvent.Severity)
	}
}

func TestSendNotificationUsesTheOperatorsChosenSeverity(t *testing.T) {
	sender := &fakeEventSender{}
	srv := newPlatformServerForTestWithSender(&fakeEventReader{}, &fakeReadWriter{}, sender)
	req := withOperator(&notificationv1.SendNotificationRequest{
		Scope: notificationv1.Scope_SCOPE_GLOBAL, Message: "hi", Severity: notificationv1.Severity_SEVERITY_ERROR,
	}, "op-1")

	if _, err := srv.SendNotification(connecttest.WithRequest(t, context.Background(), req)); err != nil {
		t.Fatalf("SendNotification: %v", err)
	}
	if sender.gotEvent.Severity != platformevents.SeverityError {
		t.Errorf("Severity = %q, want ERROR", sender.gotEvent.Severity)
	}
}

func TestWatchNotificationsOnPlatformServerStreamsTheOperatorsOwnNotifications(t *testing.T) {
	events := &fakeEventReader{}
	events.sincePages = [][]notificationrepo.EventWithRead{
		{storedEvent("e1", "GLOBAL", time.Now().UTC())},
	}
	srv := newPlatformServerForTest(events, &fakeReadWriter{})
	client := newPlatformWatchTestServer(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req := withOperator(&notificationv1.WatchNotificationsRequest{}, "op-1")

	stream, err := client.WatchNotifications(connecttest.ClientRequest(ctx, req))
	if err != nil {
		t.Fatalf("WatchNotifications: %v", err)
	}
	defer stream.Close()

	got1, err := stream.Receive()
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if got := got1.GetNotificationId(); got != "e1" {
		t.Fatalf("id = %q, want e1", got)
	}
}
