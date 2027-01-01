package notificationplatform

import (
	"context"
	"io"
	"iter"

	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// ListNotificationsFilter holds ListNotifications' optional filters. The
// zero value means "unfiltered", matching ListNotificationsRequest's own
// semantics.
type ListNotificationsFilter struct {
	UnreadOnly  bool
	MinSeverity notificationv1.Severity
}

// ListNotifications lazily iterates the notifications addressed to the calling
// Operator, newest first, matching filter.
func (c *Client) ListNotifications(ctx context.Context, filter ListNotificationsFilter) iter.Seq2[*notificationv1.Notification, error] {
	return paging.All(func(pageToken string) ([]*notificationv1.Notification, string, error) {
		resp, err := c.admin.ListNotifications(ctx, &notificationv1.ListNotificationsRequest{
			UnreadOnly:  filter.UnreadOnly,
			MinSeverity: filter.MinSeverity,
			PageToken:   pageToken,
		})
		if err != nil {
			return nil, "", err
		}
		return resp.Notifications, resp.NextPageToken, nil
	})
}

// WatchNotifications opens the WatchNotifications server stream and lazily
// yields each notification as it arrives. It only delivers notifications that
// occur after the stream starts. The server ends it without an error when the
// token expires, so a long-running caller ranges again.
func (c *Client) WatchNotifications(ctx context.Context) iter.Seq2[*notificationv1.Notification, error] {
	return func(yield func(*notificationv1.Notification, error) bool) {
		stream, err := c.admin.WatchNotifications(ctx, &notificationv1.WatchNotificationsRequest{})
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

// MarkAsRead marks one notification addressed to the calling Operator as read.
func (c *Client) MarkAsRead(ctx context.Context, notificationID string) error {
	_, err := c.admin.MarkAsRead(ctx, &notificationv1.MarkAsReadRequest{NotificationId: notificationID})
	return err
}

// SendNotification authors and sends a notification to the audience named by
// req's scope, returning the new notification's id.
func (c *Client) SendNotification(ctx context.Context, req *notificationv1.SendNotificationRequest) (string, error) {
	resp, err := c.admin.SendNotification(ctx, req)
	if err != nil {
		return "", err
	}
	return resp.NotificationId, nil
}
