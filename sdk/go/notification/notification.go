package notification

import (
	"context"
	"io"
	"iter"

	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// ListNotificationsFilter holds ListNotifications' optional filters
// (notification-service-design.md 5 章). Zero-value means "unfiltered",
// matching ListNotificationsRequest's own semantics.
type ListNotificationsFilter struct {
	UnreadOnly bool
}

// ListNotifications lazily iterates every Notification visible to the
// calling principal (ForwardAuth-derived, never a request field - design
// doc 2 章), newest first, matching filter.
func (c *Client) ListNotifications(ctx context.Context, filter ListNotificationsFilter) iter.Seq2[*notificationv1.Notification, error] {
	return paging.All(func(pageToken string) ([]*notificationv1.Notification, string, error) {
		resp, err := c.svc.ListNotifications(ctx, &notificationv1.ListNotificationsRequest{
			UnreadOnly: filter.UnreadOnly,
			PageToken:  pageToken,
		})
		if err != nil {
			return nil, "", err
		}
		return resp.Notifications, resp.NextPageToken, nil
	})
}

// WatchNotifications opens a WatchNotifications server-stream and lazily
// yields each Notification as it arrives (design doc 4 章's real-time
// delivery). Unlike ListNotifications, it only delivers notifications that
// occur after the stream starts (see notification.proto's
// WatchNotificationsRequest doc). The server ends it without an error when the
// token expires, so a long-running caller ranges again and uses
// ListNotifications for what arrived in between.
func (c *Client) WatchNotifications(ctx context.Context) iter.Seq2[*notificationv1.Notification, error] {
	return func(yield func(*notificationv1.Notification, error) bool) {
		stream, err := c.svc.WatchNotifications(ctx, &notificationv1.WatchNotificationsRequest{})
		if err != nil {
			yield(nil, err)
			return
		}
		for {
			n, err := stream.Recv()
			if err == io.EOF {
				return
			}
			if err != nil {
				yield(nil, err)
				return
			}
			if !yield(n, nil) {
				return
			}
		}
	}
}

// MarkAsRead marks a single notification read for the calling principal.
func (c *Client) MarkAsRead(ctx context.Context, notificationID string) error {
	_, err := c.svc.MarkAsRead(ctx, &notificationv1.MarkAsReadRequest{NotificationId: notificationID})
	return err
}

// MarkAllAsRead marks every unread notification read for the calling
// principal, returning how many were marked (design doc 5 章's badge-update
// use case).
func (c *Client) MarkAllAsRead(ctx context.Context) (int64, error) {
	resp, err := c.svc.MarkAllAsRead(ctx, &notificationv1.MarkAllAsReadRequest{})
	if err != nil {
		return 0, err
	}
	return resp.MarkedCount, nil
}

// GetUnreadCount returns the calling principal's current unread count.
func (c *Client) GetUnreadCount(ctx context.Context) (int64, error) {
	resp, err := c.svc.GetUnreadCount(ctx, &notificationv1.GetUnreadCountRequest{})
	if err != nil {
		return 0, err
	}
	return resp.UnreadCount, nil
}
