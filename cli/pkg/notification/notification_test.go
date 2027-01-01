package notification_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

type fakeNotificationServer struct {
	notificationv1.UnimplementedNotificationServiceServer

	gotListReq          *notificationv1.ListNotificationsRequest
	gotMarkAsReadReq    *notificationv1.MarkAsReadRequest
	gotMarkAllAsReadReq *notificationv1.MarkAllAsReadRequest
	markedCount         int64
	unreadCount         int64
	listErr             error
	markAsReadErr       error
	watchCalls          int
}

func (f *fakeNotificationServer) ListNotifications(ctx context.Context, req *notificationv1.ListNotificationsRequest) (*notificationv1.ListNotificationsResponse, error) {
	f.gotListReq = req
	if f.listErr != nil {
		return nil, f.listErr
	}
	return &notificationv1.ListNotificationsResponse{Notifications: []*notificationv1.Notification{
		{NotificationId: "notif-1", EventType: "project.created", SourceService: "project-admin", Scope: notificationv1.Scope_SCOPE_PROJECT,
			Payload: `{"release_id":"rel-1","application_id":"app-1"}`},
		{NotificationId: "notif-2", EventType: "release.rollout_failed", SourceService: "orchestrator", Scope: notificationv1.Scope_SCOPE_PROJECT,
			Payload: `{"application_id":"app-2","name":"shop-api"}`},
	}}, nil
}

// WatchNotifications ends the first stream cleanly, as the server does when
// the token expires, and refuses the second so that `watch` returns.
func (f *fakeNotificationServer) WatchNotifications(req *notificationv1.WatchNotificationsRequest, stream notificationv1.NotificationService_WatchNotificationsServer) error {
	f.watchCalls++
	if f.watchCalls > 1 {
		return status.Error(codes.PermissionDenied, "stop")
	}
	if err := stream.Send(&notificationv1.Notification{NotificationId: "notif-1", EventType: "project.created"}); err != nil {
		return err
	}
	if err := stream.Send(&notificationv1.Notification{NotificationId: "notif-2", EventType: "project.deleted"}); err != nil {
		return err
	}
	return nil
}

func (f *fakeNotificationServer) MarkAsRead(ctx context.Context, req *notificationv1.MarkAsReadRequest) (*notificationv1.MarkAsReadResponse, error) {
	f.gotMarkAsReadReq = req
	if f.markAsReadErr != nil {
		return nil, f.markAsReadErr
	}
	return &notificationv1.MarkAsReadResponse{}, nil
}

func (f *fakeNotificationServer) MarkAllAsRead(ctx context.Context, req *notificationv1.MarkAllAsReadRequest) (*notificationv1.MarkAllAsReadResponse, error) {
	f.gotMarkAllAsReadReq = req
	return &notificationv1.MarkAllAsReadResponse{MarkedCount: f.markedCount}, nil
}

func (f *fakeNotificationServer) GetUnreadCount(ctx context.Context, req *notificationv1.GetUnreadCountRequest) (*notificationv1.GetUnreadCountResponse, error) {
	return &notificationv1.GetUnreadCountResponse{UnreadCount: f.unreadCount}, nil
}

func TestNotificationsList_RendersResultsAndSendsUnreadOnly(t *testing.T) {
	// Arrange
	fake := &fakeNotificationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execNotificationCommand(t, f, stdout, "notifications", "list", "--unread-only")

	// Assert
	if err != nil {
		t.Fatalf("execNotificationCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if !fake.gotListReq.UnreadOnly {
		t.Errorf("ListNotifications saw UnreadOnly = false, want true")
	}
	if !strings.Contains(stdout.String(), "application/app-1") || !strings.Contains(stdout.String(), "application/shop-api") {
		t.Errorf("stdout = %q, want the resource the notification is about", stdout.String())
	}
	if !strings.Contains(stdout.String(), "notif-1") {
		t.Errorf("stdout = %q, want it to contain notif-1", stdout.String())
	}
}

func TestNotificationsList_ReturnsFriendlyErrorOnFailure(t *testing.T) {
	// Arrange
	fake := &fakeNotificationServer{listErr: context.DeadlineExceeded}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execNotificationCommand(t, f, stdout, "notifications", "list")

	// Assert
	if err == nil {
		t.Fatalf("expected an error")
	}
}

func TestNotificationsWatch_ReopensAStreamTheServerEnded(t *testing.T) {
	// Arrange
	fake := &fakeNotificationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execNotificationCommand(t, f, stdout, "notifications", "watch")

	// Assert
	if err == nil {
		t.Fatalf("expected the second stream's error")
	}
	if fake.watchCalls != 2 {
		t.Errorf("WatchNotifications calls = %d, want 2", fake.watchCalls)
	}
	out := stdout.String()
	if !strings.Contains(out, "notif-1") || !strings.Contains(out, "notif-2") {
		t.Errorf("stdout = %q, want it to contain both notif-1 and notif-2", out)
	}
}

func TestNotificationsMarkRead_SendsNotificationID(t *testing.T) {
	// Arrange
	fake := &fakeNotificationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execNotificationCommand(t, f, stdout, "notifications", "mark-read", "notif-1")

	// Assert
	if err != nil {
		t.Fatalf("execNotificationCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.gotMarkAsReadReq.NotificationId != "notif-1" {
		t.Errorf("NotificationId = %q, want notif-1", fake.gotMarkAsReadReq.NotificationId)
	}
	if !strings.Contains(stdout.String(), "notif-1") {
		t.Errorf("stdout = %q, want confirmation mentioning notif-1", stdout.String())
	}
}

func TestNotificationsMarkAllRead_PrintsMarkedCount(t *testing.T) {
	// Arrange
	fake := &fakeNotificationServer{markedCount: 4}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execNotificationCommand(t, f, stdout, "notifications", "mark-all-read")

	// Assert
	if err != nil {
		t.Fatalf("execNotificationCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if !strings.Contains(stdout.String(), "4") {
		t.Errorf("stdout = %q, want it to mention the marked count 4", stdout.String())
	}
}

func TestNotificationsUnreadCount_PrintsCount(t *testing.T) {
	// Arrange
	fake := &fakeNotificationServer{unreadCount: 7}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execNotificationCommand(t, f, stdout, "notifications", "unread-count")

	// Assert
	if err != nil {
		t.Fatalf("execNotificationCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if strings.TrimSpace(stdout.String()) != "7" {
		t.Errorf("stdout = %q, want \"7\"", stdout.String())
	}
}
