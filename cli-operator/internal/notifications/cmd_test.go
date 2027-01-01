package notifications_test

import (
	"context"
	"strings"
	"testing"

	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

type fakeAdmin struct {
	notificationv1.UnimplementedNotificationPlatformAdminServiceServer

	notifications []*notificationv1.Notification
	gotList       *notificationv1.ListNotificationsRequest
	gotMark       *notificationv1.MarkAsReadRequest
	gotSend       *notificationv1.SendNotificationRequest
	sendCalls     int
}

func (f *fakeAdmin) ListNotifications(_ context.Context, r *notificationv1.ListNotificationsRequest) (*notificationv1.ListNotificationsResponse, error) {
	f.gotList = r
	return &notificationv1.ListNotificationsResponse{Notifications: f.notifications}, nil
}

func (f *fakeAdmin) MarkAsRead(_ context.Context, r *notificationv1.MarkAsReadRequest) (*notificationv1.MarkAsReadResponse, error) {
	f.gotMark = r
	return &notificationv1.MarkAsReadResponse{}, nil
}

func (f *fakeAdmin) SendNotification(_ context.Context, r *notificationv1.SendNotificationRequest) (*notificationv1.SendNotificationResponse, error) {
	f.sendCalls++
	f.gotSend = r
	return &notificationv1.SendNotificationResponse{NotificationId: "01NEW"}, nil
}

func (f *fakeAdmin) WatchNotifications(_ *notificationv1.WatchNotificationsRequest, s notificationv1.NotificationPlatformAdminService_WatchNotificationsServer) error {
	for _, n := range f.notifications {
		if err := s.Send(n); err != nil {
			return err
		}
	}
	return nil
}

func TestList_PrintsNotificationsAndPassesFilters(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{notifications: []*notificationv1.Notification{
		{NotificationId: "01AAA", EventType: "quota reached", SourceService: "project", Severity: notificationv1.Severity_SEVERITY_WARNING},
	}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "notifications", "list", "--unread-only", "--min-severity", "warning")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if !admin.gotList.UnreadOnly || admin.gotList.MinSeverity != notificationv1.Severity_SEVERITY_WARNING {
		t.Errorf("request = %v, want unread_only and min_severity=WARNING", admin.gotList)
	}
	for _, want := range []string{"ID", "SEVERITY", "01AAA", "quota reached", "WARNING"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}

func TestList_RejectsUnknownSeverity(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "notifications", "list", "--min-severity", "critical")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "info") {
		t.Fatalf("err = %v, want an error naming the valid severities", err)
	}
	if admin.gotList != nil {
		t.Errorf("server was called for an invalid severity")
	}
}

func TestMarkRead_SendsNotificationID(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "notifications", "mark-read", "--notification", "01AAA")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotMark.NotificationId != "01AAA" {
		t.Errorf("request = %v", admin.gotMark)
	}
}

func TestSend_SendsProjectScopedNotificationAndPrintsID(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "notifications", "send", "--scope", "project", "--project", "proj-1", "--message", "maintenance tonight", "--severity", "info")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	got := admin.gotSend
	if got.Scope != notificationv1.Scope_SCOPE_PROJECT || got.ProjectId != "proj-1" || got.Message != "maintenance tonight" || got.Severity != notificationv1.Severity_SEVERITY_INFO {
		t.Errorf("request = %v", got)
	}
	if !strings.Contains(stdout.String(), "01NEW") {
		t.Errorf("output = %q, want the new notification id", stdout.String())
	}
}

func TestSend_RejectsUnknownScope(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "notifications", "send", "--scope", "everyone", "--message", "hi", "--severity", "info")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "project") {
		t.Fatalf("err = %v, want an error naming the valid scopes", err)
	}
	if admin.sendCalls != 0 {
		t.Errorf("server was called %d times, want 0", admin.sendCalls)
	}
}

func TestWatch_PrintsEachStreamedNotification(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{notifications: []*notificationv1.Notification{{NotificationId: "01W1", EventType: "streamed one"}}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "notifications", "watch")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if !strings.Contains(stdout.String(), "01W1") || !strings.Contains(stdout.String(), "streamed one") {
		t.Errorf("output = %q, want the streamed notification", stdout.String())
	}
}
