package notificationplatform_test

import (
	"context"
	"testing"

	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
	"github.com/lon9/minerva/sdk/go/notificationplatform"
)

type mockServer struct {
	notificationv1.UnimplementedNotificationPlatformAdminServiceServer
	list     func(*notificationv1.ListNotificationsRequest) (*notificationv1.ListNotificationsResponse, error)
	watch    func(*notificationv1.WatchNotificationsRequest, notificationv1.NotificationPlatformAdminService_WatchNotificationsServer) error
	markRead func(*notificationv1.MarkAsReadRequest) (*notificationv1.MarkAsReadResponse, error)
	send     func(*notificationv1.SendNotificationRequest) (*notificationv1.SendNotificationResponse, error)
}

func (m *mockServer) ListNotifications(_ context.Context, r *notificationv1.ListNotificationsRequest) (*notificationv1.ListNotificationsResponse, error) {
	return m.list(r)
}
func (m *mockServer) WatchNotifications(r *notificationv1.WatchNotificationsRequest, s notificationv1.NotificationPlatformAdminService_WatchNotificationsServer) error {
	return m.watch(r, s)
}
func (m *mockServer) MarkAsRead(_ context.Context, r *notificationv1.MarkAsReadRequest) (*notificationv1.MarkAsReadResponse, error) {
	return m.markRead(r)
}
func (m *mockServer) SendNotification(_ context.Context, r *notificationv1.SendNotificationRequest) (*notificationv1.SendNotificationResponse, error) {
	return m.send(r)
}

func TestListNotifications_PassesFiltersAndFollowsPageTokens(t *testing.T) {
	// Arrange
	var seen []*notificationv1.ListNotificationsRequest
	client := newTestClient(t, &mockServer{
		list: func(r *notificationv1.ListNotificationsRequest) (*notificationv1.ListNotificationsResponse, error) {
			seen = append(seen, r)
			if r.PageToken == "" {
				return &notificationv1.ListNotificationsResponse{Notifications: []*notificationv1.Notification{{NotificationId: "n1"}}, NextPageToken: "p2"}, nil
			}
			return &notificationv1.ListNotificationsResponse{Notifications: []*notificationv1.Notification{{NotificationId: "n2"}}}, nil
		},
	})
	filter := notificationplatform.ListNotificationsFilter{
		UnreadOnly:  true,
		MinSeverity: notificationv1.Severity_SEVERITY_WARNING,
	}

	// Act
	var ids []string
	for n, err := range client.ListNotifications(context.Background(), filter) {
		if err != nil {
			t.Fatalf("ListNotifications: %v", err)
		}
		ids = append(ids, n.NotificationId)
	}

	// Assert
	if len(ids) != 2 || ids[0] != "n1" || ids[1] != "n2" {
		t.Fatalf("ids = %v, want [n1 n2]", ids)
	}
	if len(seen) != 2 {
		t.Fatalf("server calls = %d, want 2", len(seen))
	}
	first := seen[0]
	if !first.UnreadOnly || first.MinSeverity != notificationv1.Severity_SEVERITY_WARNING {
		t.Fatalf("first request = %v, want the filters passed through", first)
	}
}

func TestWatchNotifications_YieldsEachStreamedNotificationUntilEOF(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{
		watch: func(_ *notificationv1.WatchNotificationsRequest, s notificationv1.NotificationPlatformAdminService_WatchNotificationsServer) error {
			for _, id := range []string{"w1", "w2"} {
				if err := s.Send(&notificationv1.Notification{NotificationId: id}); err != nil {
					return err
				}
			}
			return nil
		},
	})

	// Act
	var ids []string
	for n, err := range client.WatchNotifications(context.Background()) {
		if err != nil {
			t.Fatalf("WatchNotifications: %v", err)
		}
		ids = append(ids, n.NotificationId)
	}

	// Assert
	if len(ids) != 2 || ids[0] != "w1" || ids[1] != "w2" {
		t.Fatalf("ids = %v, want [w1 w2]", ids)
	}
}

func TestMarkAsRead_SendsNotificationID(t *testing.T) {
	// Arrange
	var got *notificationv1.MarkAsReadRequest
	client := newTestClient(t, &mockServer{
		markRead: func(r *notificationv1.MarkAsReadRequest) (*notificationv1.MarkAsReadResponse, error) {
			got = r
			return &notificationv1.MarkAsReadResponse{}, nil
		},
	})

	// Act
	err := client.MarkAsRead(context.Background(), "01HZZZZZZZZZZZZZZZZZZZZZZZ")

	// Assert
	if err != nil {
		t.Fatalf("MarkAsRead: %v", err)
	}
	if got.NotificationId != "01HZZZZZZZZZZZZZZZZZZZZZZZ" {
		t.Fatalf("notification_id = %q, want the id passed through", got.NotificationId)
	}
}

func TestSendNotification_ReturnsServerAssignedID(t *testing.T) {
	// Arrange
	var got *notificationv1.SendNotificationRequest
	client := newTestClient(t, &mockServer{
		send: func(r *notificationv1.SendNotificationRequest) (*notificationv1.SendNotificationResponse, error) {
			got = r
			return &notificationv1.SendNotificationResponse{NotificationId: "new-id"}, nil
		},
	})
	req := &notificationv1.SendNotificationRequest{
		Scope:     notificationv1.Scope_SCOPE_PROJECT,
		ProjectId: "proj-1",
		Message:   "maintenance tonight",
		Severity:  notificationv1.Severity_SEVERITY_WARNING,
	}

	// Act
	id, err := client.SendNotification(context.Background(), req)

	// Assert
	if err != nil {
		t.Fatalf("SendNotification: %v", err)
	}
	if id != "new-id" {
		t.Fatalf("id = %q, want new-id", id)
	}
	if got.GetProjectId() != "proj-1" || got.GetMessage() != "maintenance tonight" {
		t.Fatalf("request = %v, want it passed through", got)
	}
}
