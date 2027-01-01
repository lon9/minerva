package notification_test

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
	"github.com/lon9/minerva/sdk/go/notification"
)

type mockNotificationServer struct {
	notificationv1.UnimplementedNotificationServiceServer
	listNotifications func(context.Context, *notificationv1.ListNotificationsRequest) (*notificationv1.ListNotificationsResponse, error)
	watchNotify       func(*notificationv1.WatchNotificationsRequest, notificationv1.NotificationService_WatchNotificationsServer) error
	markAsRead        func(context.Context, *notificationv1.MarkAsReadRequest) (*notificationv1.MarkAsReadResponse, error)
	markAllAsRead     func(context.Context, *notificationv1.MarkAllAsReadRequest) (*notificationv1.MarkAllAsReadResponse, error)
	getUnreadCount    func(context.Context, *notificationv1.GetUnreadCountRequest) (*notificationv1.GetUnreadCountResponse, error)
}

func (m *mockNotificationServer) ListNotifications(ctx context.Context, req *notificationv1.ListNotificationsRequest) (*notificationv1.ListNotificationsResponse, error) {
	return m.listNotifications(ctx, req)
}

func (m *mockNotificationServer) WatchNotifications(req *notificationv1.WatchNotificationsRequest, stream notificationv1.NotificationService_WatchNotificationsServer) error {
	return m.watchNotify(req, stream)
}

func (m *mockNotificationServer) MarkAsRead(ctx context.Context, req *notificationv1.MarkAsReadRequest) (*notificationv1.MarkAsReadResponse, error) {
	return m.markAsRead(ctx, req)
}

func (m *mockNotificationServer) MarkAllAsRead(ctx context.Context, req *notificationv1.MarkAllAsReadRequest) (*notificationv1.MarkAllAsReadResponse, error) {
	return m.markAllAsRead(ctx, req)
}

func (m *mockNotificationServer) GetUnreadCount(ctx context.Context, req *notificationv1.GetUnreadCountRequest) (*notificationv1.GetUnreadCountResponse, error) {
	return m.getUnreadCount(ctx, req)
}

func TestListNotifications_IteratesAllPagesAndSendsUnreadOnly(t *testing.T) {
	// Arrange
	var gotReqs []*notificationv1.ListNotificationsRequest
	pages := map[string]*notificationv1.ListNotificationsResponse{
		"":     {Notifications: []*notificationv1.Notification{{NotificationId: "n1"}}, NextPageToken: "next"},
		"next": {Notifications: []*notificationv1.Notification{{NotificationId: "n2"}}, NextPageToken: ""},
	}
	mock := &mockNotificationServer{
		listNotifications: func(_ context.Context, req *notificationv1.ListNotificationsRequest) (*notificationv1.ListNotificationsResponse, error) {
			gotReqs = append(gotReqs, req)
			return pages[req.PageToken], nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var ids []string
	for n, err := range client.ListNotifications(context.Background(), notification.ListNotificationsFilter{UnreadOnly: true}) {
		if err != nil {
			t.Fatalf("ListNotifications: %v", err)
		}
		ids = append(ids, n.NotificationId)
	}

	// Assert
	if len(ids) != 2 || ids[0] != "n1" || ids[1] != "n2" {
		t.Fatalf("ids = %v, want [n1 n2]", ids)
	}
	for _, req := range gotReqs {
		if !req.UnreadOnly {
			t.Errorf("request UnreadOnly = false, want true")
		}
	}
}

func TestListNotifications_YieldsErrorOnFailure(t *testing.T) {
	// Arrange
	wantErr := status.Error(codes.Internal, "boom")
	mock := &mockNotificationServer{
		listNotifications: func(context.Context, *notificationv1.ListNotificationsRequest) (*notificationv1.ListNotificationsResponse, error) {
			return nil, wantErr
		},
	}
	client := newTestClient(t, mock)

	// Act
	var gotErr error
	for _, err := range client.ListNotifications(context.Background(), notification.ListNotificationsFilter{}) {
		gotErr = err
	}

	// Assert
	if gotErr == nil || status.Code(gotErr) != codes.Internal {
		t.Errorf("gotErr = %v, want an Internal status error", gotErr)
	}
}

func TestWatchNotifications_YieldsEachStreamedNotificationInOrder(t *testing.T) {
	// Arrange
	mock := &mockNotificationServer{
		watchNotify: func(_ *notificationv1.WatchNotificationsRequest, stream notificationv1.NotificationService_WatchNotificationsServer) error {
			if err := stream.Send(&notificationv1.Notification{NotificationId: "n1"}); err != nil {
				return err
			}
			if err := stream.Send(&notificationv1.Notification{NotificationId: "n2"}); err != nil {
				return err
			}
			return nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var ids []string
	for n, err := range client.WatchNotifications(context.Background()) {
		if err != nil {
			t.Fatalf("WatchNotifications: %v", err)
		}
		ids = append(ids, n.NotificationId)
	}

	// Assert
	if len(ids) != 2 || ids[0] != "n1" || ids[1] != "n2" {
		t.Fatalf("ids = %v, want [n1 n2]", ids)
	}
}

func TestWatchNotifications_StopsWhenConsumerBreaks(t *testing.T) {
	// Arrange
	mock := &mockNotificationServer{
		watchNotify: func(_ *notificationv1.WatchNotificationsRequest, stream notificationv1.NotificationService_WatchNotificationsServer) error {
			if err := stream.Send(&notificationv1.Notification{NotificationId: "n1"}); err != nil {
				return err
			}
			if err := stream.Send(&notificationv1.Notification{NotificationId: "n2"}); err != nil {
				return err
			}
			return nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var ids []string
	for n, err := range client.WatchNotifications(context.Background()) {
		if err != nil {
			t.Fatalf("WatchNotifications: %v", err)
		}
		ids = append(ids, n.NotificationId)
		break
	}

	// Assert
	if len(ids) != 1 || ids[0] != "n1" {
		t.Fatalf("ids = %v, want [n1]", ids)
	}
}

func TestMarkAsRead_SendsNotificationID(t *testing.T) {
	// Arrange
	var gotReq *notificationv1.MarkAsReadRequest
	mock := &mockNotificationServer{
		markAsRead: func(_ context.Context, req *notificationv1.MarkAsReadRequest) (*notificationv1.MarkAsReadResponse, error) {
			gotReq = req
			return &notificationv1.MarkAsReadResponse{}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.MarkAsRead(context.Background(), "notif-1")

	// Assert
	if err != nil {
		t.Fatalf("MarkAsRead: %v", err)
	}
	if gotReq.NotificationId != "notif-1" {
		t.Errorf("NotificationId = %q, want notif-1", gotReq.NotificationId)
	}
}

func TestMarkAsRead_ReturnsError(t *testing.T) {
	// Arrange
	wantErr := status.Error(codes.NotFound, "not found")
	mock := &mockNotificationServer{
		markAsRead: func(context.Context, *notificationv1.MarkAsReadRequest) (*notificationv1.MarkAsReadResponse, error) {
			return nil, wantErr
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.MarkAsRead(context.Background(), "notif-1")

	// Assert
	if status.Code(err) != codes.NotFound {
		t.Errorf("err = %v, want NotFound", err)
	}
}

func TestMarkAllAsRead_ReturnsMarkedCount(t *testing.T) {
	// Arrange
	mock := &mockNotificationServer{
		markAllAsRead: func(context.Context, *notificationv1.MarkAllAsReadRequest) (*notificationv1.MarkAllAsReadResponse, error) {
			return &notificationv1.MarkAllAsReadResponse{MarkedCount: 3}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	count, err := client.MarkAllAsRead(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("MarkAllAsRead: %v", err)
	}
	if count != 3 {
		t.Errorf("count = %d, want 3", count)
	}
}

func TestGetUnreadCount_ReturnsCount(t *testing.T) {
	// Arrange
	mock := &mockNotificationServer{
		getUnreadCount: func(context.Context, *notificationv1.GetUnreadCountRequest) (*notificationv1.GetUnreadCountResponse, error) {
			return &notificationv1.GetUnreadCountResponse{UnreadCount: 5}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	count, err := client.GetUnreadCount(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("GetUnreadCount: %v", err)
	}
	if count != 5 {
		t.Errorf("count = %d, want 5", count)
	}
}

func TestGetUnreadCount_ReturnsError(t *testing.T) {
	// Arrange
	wantErr := errors.New("boom")
	mock := &mockNotificationServer{
		getUnreadCount: func(context.Context, *notificationv1.GetUnreadCountRequest) (*notificationv1.GetUnreadCountResponse, error) {
			return nil, wantErr
		},
	}
	client := newTestClient(t, mock)

	// Act
	_, err := client.GetUnreadCount(context.Background())

	// Assert
	if err == nil {
		t.Fatalf("expected an error")
	}
}
