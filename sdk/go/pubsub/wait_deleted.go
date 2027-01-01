package pubsub

import (
	"context"
	"time"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	"github.com/lon9/minerva/sdk/go/internal/poll"
)

// WaitTopicDeleted waits until the Topic is gone, and fails when its deletion is blocked.
func (c *Client) WaitTopicDeleted(ctx context.Context, projectID, topicID string, interval time.Duration) error {
	return poll.Gone(ctx, interval, func(ctx context.Context) (*commonv1.ResourceStatus, error) {
		r, err := c.GetTopic(ctx, projectID, topicID)
		return r.GetStatus(), err
	})
}

// WaitSubscriptionDeleted waits until the Subscription is gone, and fails when its deletion is blocked.
func (c *Client) WaitSubscriptionDeleted(ctx context.Context, projectID, subscriptionID string, interval time.Duration) error {
	return poll.Gone(ctx, interval, func(ctx context.Context) (*commonv1.ResourceStatus, error) {
		r, err := c.GetSubscription(ctx, projectID, subscriptionID)
		return r.GetStatus(), err
	})
}
