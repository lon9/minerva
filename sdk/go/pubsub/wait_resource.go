package pubsub

import (
	"context"
	"time"

	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/sdk/go/internal/poll"
	"github.com/lon9/minerva/sdk/go/status"
)

// WaitTopic polls GetTopic until the Topic is settled or blocked.
func (c *Client) WaitTopic(ctx context.Context, projectID, topicID string, interval time.Duration) (*pubsubv1.Topic, error) {
	return poll.Until(ctx, interval,
		func(ctx context.Context) (*pubsubv1.Topic, error) {
			return c.GetTopic(ctx, projectID, topicID)
		},
		func(r *pubsubv1.Topic) bool {
			s := r.GetStatus()
			return status.Settled(s) || status.Blocked(s)
		})
}

// WaitSubscription polls GetSubscription until the Subscription is settled or blocked.
func (c *Client) WaitSubscription(ctx context.Context, projectID, subscriptionID string, interval time.Duration) (*pubsubv1.Subscription, error) {
	return poll.Until(ctx, interval,
		func(ctx context.Context) (*pubsubv1.Subscription, error) {
			return c.GetSubscription(ctx, projectID, subscriptionID)
		},
		func(r *pubsubv1.Subscription) bool {
			s := r.GetStatus()
			return status.Settled(s) || status.Blocked(s)
		})
}
