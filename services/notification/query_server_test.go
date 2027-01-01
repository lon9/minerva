package notification

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/notificationrepo"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

const testEventID = "01J00000000000000000000001"

// fakeEventReader is an in-memory double for the read side of
// notificationrepo.EventRepository that QueryServer needs.
type fakeEventReader struct {
	page     notificationrepo.Page
	listErr  error
	visible  map[string]bool
	visErr   error
	count    int64
	countErr error

	gotListRecipient  string
	gotListOpts       notificationrepo.ListOptions
	gotVisRecipient   string
	gotVisEventID     string
	gotCountRecipient string

	// watermark/sincePages back Watermark/ListSince for WatchNotifications
	// tests (watch_notifications_test.go). mu guards sincePages: unlike the
	// unary-RPC fields above, WatchNotifications' catch-up loop runs
	// concurrently with the test goroutine that feeds it new pages.
	mu           sync.Mutex
	watermark    notificationrepo.Cursor
	watermarkErr error
	sincePages   [][]notificationrepo.EventWithRead
	sinceErr     error
}

func (f *fakeEventReader) List(_ context.Context, recipientID string, opts notificationrepo.ListOptions) (notificationrepo.Page, error) {
	f.gotListRecipient = recipientID
	f.gotListOpts = opts
	return f.page, f.listErr
}

func (f *fakeEventReader) Visible(_ context.Context, recipientID, eventID string) (bool, error) {
	f.gotVisRecipient = recipientID
	f.gotVisEventID = eventID
	if f.visErr != nil {
		return false, f.visErr
	}
	return f.visible[eventID], nil
}

func (f *fakeEventReader) CountUnread(_ context.Context, recipientID string) (int64, error) {
	f.gotCountRecipient = recipientID
	return f.count, f.countErr
}

func (f *fakeEventReader) Watermark(_ context.Context, _ string) (notificationrepo.Cursor, error) {
	return f.watermark, f.watermarkErr
}

// ListSince pops and returns the next scripted page (nil once exhausted,
// meaning "caught up" - WatchNotifications' drain loop then waits for the
// next wake).
func (f *fakeEventReader) ListSince(_ context.Context, _ string, _ notificationrepo.Cursor, _ int) ([]notificationrepo.EventWithRead, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sinceErr != nil {
		return nil, f.sinceErr
	}
	if len(f.sincePages) == 0 {
		return nil, nil
	}
	page := f.sincePages[0]
	f.sincePages = f.sincePages[1:]
	return page, nil
}

// pushSincePage queues one more page for a future ListSince call, safe to
// call concurrently with WatchNotifications' catch-up loop.
func (f *fakeEventReader) pushSincePage(events ...notificationrepo.EventWithRead) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sincePages = append(f.sincePages, events)
}

// fakeReadWriter is an in-memory double for the write side of
// notificationrepo.ReadRepository that QueryServer needs.
type fakeReadWriter struct {
	markReadErr   error
	markAllResult int64
	markAllErr    error

	gotMarkReadRecipient, gotMarkReadEventID string
	gotMarkReadAt                            time.Time
	gotMarkAllRecipient                      string
	gotMarkAllAt                             time.Time
}

func (f *fakeReadWriter) MarkRead(_ context.Context, recipientID, eventID string, readAt time.Time) error {
	f.gotMarkReadRecipient, f.gotMarkReadEventID, f.gotMarkReadAt = recipientID, eventID, readAt
	return f.markReadErr
}

func (f *fakeReadWriter) MarkAllRead(_ context.Context, recipientID string, readAt time.Time) (int64, error) {
	f.gotMarkAllRecipient, f.gotMarkAllAt = recipientID, readAt
	if f.markAllErr != nil {
		return 0, f.markAllErr
	}
	return f.markAllResult, nil
}

func newQueryServerForTest(events *fakeEventReader, reads *fakeReadWriter) *QueryServer {
	srv, err := NewQueryServer(QueryDeps{Events: events, Reads: reads, Broker: NewBroker()})
	if err != nil {
		panic(err)
	}
	return srv
}

// withUser stamps req with the headers Traefik's ForwardAuth would set.
func withUser[T any](req *T, id string) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, id)
	return req
}

func wantCode(t *testing.T, err error, want connect.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected %v, got no error", want)
	}
	if got := connect.CodeOf(err); got != want {
		t.Fatalf("code = %v, want %v (err: %v)", got, want, err)
	}
}

func storedEvent(id, scope string, at time.Time) notificationrepo.EventWithRead {
	return notificationrepo.EventWithRead{
		ID:            id,
		EventType:     "project.created",
		SourceService: "project",
		Scope:         scope,
		Severity:      "WARNING",
		OccurredAt:    at,
		Payload:       `{"name":"demo"}`,
	}
}

func TestQueryServerImplementsTheNotificationServiceHandler(t *testing.T) {
	srv := newQueryServerForTest(&fakeEventReader{}, &fakeReadWriter{})
	var _ interface {
		ListNotifications(context.Context, *notificationv1.ListNotificationsRequest) (*notificationv1.ListNotificationsResponse, error)
	} = srv
}

func TestNewQueryServerRefusesToStartWithoutAnEventReader(t *testing.T) {
	_, err := NewQueryServer(QueryDeps{Reads: &fakeReadWriter{}})
	if err == nil {
		t.Fatal("NewQueryServer accepted a nil EventReader")
	}
}

func TestNewQueryServerRefusesToStartWithoutAReadWriter(t *testing.T) {
	_, err := NewQueryServer(QueryDeps{Events: &fakeEventReader{}})
	if err == nil {
		t.Fatal("NewQueryServer accepted a nil ReadWriter")
	}
}

func TestListNotificationsRejectsARequestWithoutACaller(t *testing.T) {
	srv := newQueryServerForTest(&fakeEventReader{}, &fakeReadWriter{})

	_, err := srv.ListNotifications(connecttest.WithRequest(t, context.Background(), &notificationv1.ListNotificationsRequest{}))

	wantCode(t, err, connect.CodeUnauthenticated)
}

func TestListNotificationsRejectsANegativePageSize(t *testing.T) {
	srv := newQueryServerForTest(&fakeEventReader{}, &fakeReadWriter{})
	req := withUser(&notificationv1.ListNotificationsRequest{PageSize: -1}, "user-1")

	_, err := srv.ListNotifications(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInvalidArgument)
}

func TestListNotificationsRejectsAMalformedPageToken(t *testing.T) {
	srv := newQueryServerForTest(&fakeEventReader{}, &fakeReadWriter{})
	req := withUser(&notificationv1.ListNotificationsRequest{PageToken: "not-a-valid-token"}, "user-1")

	_, err := srv.ListNotifications(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInvalidArgument)
}

func TestListNotificationsUsesTheCallersPrincipalAsRecipientAndPassesOptionsThrough(t *testing.T) {
	events := &fakeEventReader{}
	srv := newQueryServerForTest(events, &fakeReadWriter{})
	req := withUser(&notificationv1.ListNotificationsRequest{UnreadOnly: true, PageSize: 10}, "user-1")

	_, err := srv.ListNotifications(connecttest.WithRequest(t, context.Background(), req))

	if err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	if events.gotListRecipient != "user-1" {
		t.Errorf("recipient = %q, want %q", events.gotListRecipient, "user-1")
	}
	if !events.gotListOpts.UnreadOnly || events.gotListOpts.PageSize != 10 {
		t.Errorf("opts = %+v, want UnreadOnly=true PageSize=10", events.gotListOpts)
	}
}

func TestListNotificationsThreadsMinSeverityThroughToListOptions(t *testing.T) {
	events := &fakeEventReader{}
	srv := newQueryServerForTest(events, &fakeReadWriter{})
	req := withUser(&notificationv1.ListNotificationsRequest{MinSeverity: notificationv1.Severity_SEVERITY_WARNING}, "user-1")

	if _, err := srv.ListNotifications(connecttest.WithRequest(t, context.Background(), req)); err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	if events.gotListOpts.MinSeverity != "WARNING" {
		t.Errorf("MinSeverity = %q, want %q", events.gotListOpts.MinSeverity, "WARNING")
	}
}

func TestListNotificationsUnspecifiedMinSeverityMeansNoFilter(t *testing.T) {
	events := &fakeEventReader{}
	srv := newQueryServerForTest(events, &fakeReadWriter{})
	req := withUser(&notificationv1.ListNotificationsRequest{}, "user-1")

	if _, err := srv.ListNotifications(connecttest.WithRequest(t, context.Background(), req)); err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	if events.gotListOpts.MinSeverity != "" {
		t.Errorf("MinSeverity = %q, want empty (no filter)", events.gotListOpts.MinSeverity)
	}
}

func TestListNotificationsConvertsStoredEventsToProto(t *testing.T) {
	// Arrange
	at := time.Date(2026, 9, 23, 10, 30, 0, 123_000_000, time.UTC)
	readAt := at.Add(time.Hour)
	projectID := "proj-1"
	e := storedEvent(testEventID, "PROJECT", at)
	e.ProjectID = &projectID
	e.ReadAt = &readAt
	events := &fakeEventReader{page: notificationrepo.Page{Events: []notificationrepo.EventWithRead{e}}}
	srv := newQueryServerForTest(events, &fakeReadWriter{})
	req := withUser(&notificationv1.ListNotificationsRequest{}, "user-1")

	// Act
	resp, err := srv.ListNotifications(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	if len(resp.GetNotifications()) != 1 {
		t.Fatalf("notifications = %d, want 1", len(resp.GetNotifications()))
	}
	got := resp.GetNotifications()[0]
	if got.GetNotificationId() != testEventID || got.GetEventType() != "project.created" || got.GetSourceService() != "project" ||
		got.GetScope() != notificationv1.Scope_SCOPE_PROJECT || got.GetProjectId() != projectID || got.GetPayload() != `{"name":"demo"}` {
		t.Errorf("notification = %v", got)
	}
	if got.GetSeverity() != notificationv1.Severity_SEVERITY_WARNING {
		t.Errorf("severity = %v, want SEVERITY_WARNING", got.GetSeverity())
	}
	if !got.GetOccurTime().AsTime().Equal(at) {
		t.Errorf("occurred_at = %v, want %v", got.GetOccurTime().AsTime(), at)
	}
	if got.GetReadTime() == nil || !got.GetReadTime().AsTime().Equal(readAt) {
		t.Errorf("read_at = %v, want %v", got.GetReadTime(), readAt)
	}
}

func TestListNotificationsLeavesReadAtUnsetForAnUnreadEvent(t *testing.T) {
	events := &fakeEventReader{page: notificationrepo.Page{Events: []notificationrepo.EventWithRead{storedEvent(testEventID, "GLOBAL", time.Now())}}}
	srv := newQueryServerForTest(events, &fakeReadWriter{})
	req := withUser(&notificationv1.ListNotificationsRequest{}, "user-1")

	resp, err := srv.ListNotifications(connecttest.WithRequest(t, context.Background(), req))

	if err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	if resp.GetNotifications()[0].GetReadTime() != nil {
		t.Errorf("read_at = %v, want unset", resp.GetNotifications()[0].GetReadTime())
	}
}

func TestListNotificationsReturnsAnEmptyTokenOnTheLastPage(t *testing.T) {
	events := &fakeEventReader{page: notificationrepo.Page{Events: []notificationrepo.EventWithRead{storedEvent(testEventID, "GLOBAL", time.Now())}}}
	srv := newQueryServerForTest(events, &fakeReadWriter{})
	req := withUser(&notificationv1.ListNotificationsRequest{}, "user-1")

	resp, err := srv.ListNotifications(connecttest.WithRequest(t, context.Background(), req))

	if err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	if resp.GetNextPageToken() != "" {
		t.Errorf("next_page_token = %q, want empty on the last page", resp.GetNextPageToken())
	}
}

func TestListNotificationsPageTokenCarriesTheKeysetCursorBackToTheRepository(t *testing.T) {
	// Arrange: the first page ends at (at, testEventID).
	at := time.Date(2026, 9, 23, 10, 30, 0, 123_000_000, time.UTC)
	first := &fakeEventReader{page: notificationrepo.Page{
		Events: []notificationrepo.EventWithRead{storedEvent(testEventID, "GLOBAL", at)},
		Next:   &notificationrepo.Cursor{OccurredAt: at, ID: testEventID},
	}}
	srv := newQueryServerForTest(first, &fakeReadWriter{})
	resp, err := srv.ListNotifications(connecttest.WithRequest(t, context.Background(), withUser(&notificationv1.ListNotificationsRequest{}, "user-1")))
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	token := resp.GetNextPageToken()
	if token == "" {
		t.Fatal("no next_page_token although the repository reported another page")
	}

	// Act: the caller sends the token back.
	second := &fakeEventReader{}
	srv = newQueryServerForTest(second, &fakeReadWriter{})
	_, err = srv.ListNotifications(connecttest.WithRequest(t, context.Background(), withUser(&notificationv1.ListNotificationsRequest{PageToken: token}, "user-1")))

	// Assert
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	c := second.gotListOpts.Cursor
	if c == nil || !c.OccurredAt.Equal(at) || c.ID != testEventID {
		t.Errorf("cursor = %+v, want (%v, %s)", c, at, testEventID)
	}
}

func TestListNotificationsHidesRepositoryErrorDetails(t *testing.T) {
	events := &fakeEventReader{listErr: errors.New("dial tcp 10.0.0.7:5432: connection refused")}
	srv := newQueryServerForTest(events, &fakeReadWriter{})
	req := withUser(&notificationv1.ListNotificationsRequest{}, "user-1")

	_, err := srv.ListNotifications(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInternal)
	if strings.Contains(err.Error(), "10.0.0.7") {
		t.Errorf("internal address leaked to the caller: %v", err)
	}
}

func TestListNotificationsMapsRepositoryFailuresToConnectCodes(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"client gave up", fmt.Errorf("list: %w", context.Canceled), connect.CodeCanceled},
		{"deadline passed", fmt.Errorf("list: %w", context.DeadlineExceeded), connect.CodeDeadlineExceeded},
		{"anything else", errors.New("boom"), connect.CodeInternal},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			events := &fakeEventReader{listErr: tc.err}
			srv := newQueryServerForTest(events, &fakeReadWriter{})
			req := withUser(&notificationv1.ListNotificationsRequest{}, "user-1")

			_, err := srv.ListNotifications(connecttest.WithRequest(t, context.Background(), req))

			wantCode(t, err, tc.want)
		})
	}
}

func TestGetUnreadCountRejectsARequestWithoutACaller(t *testing.T) {
	srv := newQueryServerForTest(&fakeEventReader{}, &fakeReadWriter{})

	_, err := srv.GetUnreadCount(connecttest.WithRequest(t, context.Background(), &notificationv1.GetUnreadCountRequest{}))

	wantCode(t, err, connect.CodeUnauthenticated)
}

func TestGetUnreadCountReturnsTheCallersUnreadCount(t *testing.T) {
	events := &fakeEventReader{count: 3}
	srv := newQueryServerForTest(events, &fakeReadWriter{})
	req := withUser(&notificationv1.GetUnreadCountRequest{}, "user-1")

	resp, err := srv.GetUnreadCount(connecttest.WithRequest(t, context.Background(), req))

	if err != nil {
		t.Fatalf("GetUnreadCount: %v", err)
	}
	if resp.GetUnreadCount() != 3 {
		t.Errorf("unread_count = %d, want 3", resp.GetUnreadCount())
	}
	if events.gotCountRecipient != "user-1" {
		t.Errorf("recipient = %q, want %q", events.gotCountRecipient, "user-1")
	}
}

func TestGetUnreadCountHidesRepositoryErrorDetails(t *testing.T) {
	events := &fakeEventReader{countErr: errors.New("dial tcp 10.0.0.7:5432: connection refused")}
	srv := newQueryServerForTest(events, &fakeReadWriter{})
	req := withUser(&notificationv1.GetUnreadCountRequest{}, "user-1")

	_, err := srv.GetUnreadCount(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInternal)
}

func TestMarkAsReadRejectsARequestWithoutACaller(t *testing.T) {
	srv := newQueryServerForTest(&fakeEventReader{}, &fakeReadWriter{})

	_, err := srv.MarkAsRead(connecttest.WithRequest(t, context.Background(), &notificationv1.MarkAsReadRequest{NotificationId: testEventID}))

	wantCode(t, err, connect.CodeUnauthenticated)
}

func TestMarkAsReadRejectsAMalformedNotificationID(t *testing.T) {
	srv := newQueryServerForTest(&fakeEventReader{}, &fakeReadWriter{})
	req := withUser(&notificationv1.MarkAsReadRequest{NotificationId: "not-a-ulid"}, "user-1")

	_, err := srv.MarkAsRead(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInvalidArgument)
}

func TestMarkAsReadReturnsNotFoundWhenTheEventIsNotVisibleToTheCaller(t *testing.T) {
	events := &fakeEventReader{visible: map[string]bool{}}
	reads := &fakeReadWriter{}
	srv := newQueryServerForTest(events, reads)
	req := withUser(&notificationv1.MarkAsReadRequest{NotificationId: testEventID}, "user-1")

	_, err := srv.MarkAsRead(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeNotFound)
	if reads.gotMarkReadEventID != "" {
		t.Errorf("MarkRead was called although the event is not visible")
	}
}

func TestMarkAsReadMarksTheEventReadForTheCallerWhenVisible(t *testing.T) {
	events := &fakeEventReader{visible: map[string]bool{testEventID: true}}
	reads := &fakeReadWriter{}
	srv := newQueryServerForTest(events, reads)
	req := withUser(&notificationv1.MarkAsReadRequest{NotificationId: testEventID}, "user-1")
	before := time.Now().Add(-time.Second)

	_, err := srv.MarkAsRead(connecttest.WithRequest(t, context.Background(), req))

	if err != nil {
		t.Fatalf("MarkAsRead: %v", err)
	}
	if reads.gotMarkReadRecipient != "user-1" || reads.gotMarkReadEventID != testEventID {
		t.Errorf("MarkRead called with (%q, %q), want (user-1, %s)", reads.gotMarkReadRecipient, reads.gotMarkReadEventID, testEventID)
	}
	if reads.gotMarkReadAt.Before(before) {
		t.Errorf("read_at = %v, want at or after %v", reads.gotMarkReadAt, before)
	}
}

func TestMarkAsReadHidesRepositoryErrorDetails(t *testing.T) {
	events := &fakeEventReader{visible: map[string]bool{testEventID: true}}
	reads := &fakeReadWriter{markReadErr: errors.New("dial tcp 10.0.0.7:5432: connection refused")}
	srv := newQueryServerForTest(events, reads)
	req := withUser(&notificationv1.MarkAsReadRequest{NotificationId: testEventID}, "user-1")

	_, err := srv.MarkAsRead(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInternal)
}

func TestMarkAllAsReadRejectsARequestWithoutACaller(t *testing.T) {
	srv := newQueryServerForTest(&fakeEventReader{}, &fakeReadWriter{})

	_, err := srv.MarkAllAsRead(connecttest.WithRequest(t, context.Background(), &notificationv1.MarkAllAsReadRequest{}))

	wantCode(t, err, connect.CodeUnauthenticated)
}

func TestMarkAllAsReadReturnsTheMarkedCountForTheCaller(t *testing.T) {
	reads := &fakeReadWriter{markAllResult: 5}
	srv := newQueryServerForTest(&fakeEventReader{}, reads)
	req := withUser(&notificationv1.MarkAllAsReadRequest{}, "user-1")

	resp, err := srv.MarkAllAsRead(connecttest.WithRequest(t, context.Background(), req))

	if err != nil {
		t.Fatalf("MarkAllAsRead: %v", err)
	}
	if resp.GetMarkedCount() != 5 {
		t.Errorf("marked_count = %d, want 5", resp.GetMarkedCount())
	}
	if reads.gotMarkAllRecipient != "user-1" {
		t.Errorf("recipient = %q, want %q", reads.gotMarkAllRecipient, "user-1")
	}
}

func TestMarkAllAsReadHidesRepositoryErrorDetails(t *testing.T) {
	reads := &fakeReadWriter{markAllErr: errors.New("dial tcp 10.0.0.7:5432: connection refused")}
	srv := newQueryServerForTest(&fakeEventReader{}, reads)
	req := withUser(&notificationv1.MarkAllAsReadRequest{}, "user-1")

	_, err := srv.MarkAllAsRead(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInternal)
}
