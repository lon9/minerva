package pubsub

import (
	"context"
	"iter"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"

	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateTopic creates a Topic in the Project. The returned Topic is PENDING
// until the convergence loop has created its stream.
func (c *Client) CreateTopic(ctx context.Context, req *pubsubv1.CreateTopicRequest) (*pubsubv1.Topic, error) {
	return c.svc.CreateTopic(ctx, req)
}

// GetTopic returns the Topic identified by topicID.
func (c *Client) GetTopic(ctx context.Context, projectID, topicID string) (*pubsubv1.Topic, error) {
	return c.svc.GetTopic(ctx, &pubsubv1.GetTopicRequest{ProjectId: projectID, TopicId: topicID})
}

// ListTopics lazily iterates the Project's Topics.
func (c *Client) ListTopics(ctx context.Context, projectID string) iter.Seq2[*pubsubv1.Topic, error] {
	return paging.All(func(pageToken string) ([]*pubsubv1.Topic, string, error) {
		resp, err := c.svc.ListTopics(ctx, &pubsubv1.ListTopicsRequest{ProjectId: projectID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Topics, resp.NextPageToken, nil
	})
}

// UpdateTopic changes the fields of req.Resource named in req.UpdateMask
// (retention_seconds, max_bytes, max_msg_bytes; 0 selects the platform default);
// every other field keeps its current value. name is immutable. Lowering a limit
// discards retained messages beyond it. A non-empty req.Resource.Etag makes the
// call fail with Aborted when the Topic changed since that version was read.
func (c *Client) UpdateTopic(ctx context.Context, req *pubsubv1.UpdateTopicRequest) (*pubsubv1.Topic, error) {
	return c.svc.UpdateTopic(ctx, req)
}

// DeleteTopic deletes the Topic and its Subscriptions, discarding retained
// messages.
func (c *Client) DeleteTopic(ctx context.Context, projectID, topicID string) (*pubsubv1.Topic, error) {
	resp, err := c.svc.DeleteTopic(ctx, &pubsubv1.DeleteTopicRequest{ProjectId: projectID, TopicId: topicID})
	if err != nil {
		return nil, err
	}
	return resp.GetTopic(), nil
}

// CreateSubscription creates a Subscription on an ACTIVE Topic.
func (c *Client) CreateSubscription(ctx context.Context, req *pubsubv1.CreateSubscriptionRequest) (*pubsubv1.Subscription, error) {
	return c.svc.CreateSubscription(ctx, req)
}

// GetSubscription returns the Subscription identified by subscriptionID.
func (c *Client) GetSubscription(ctx context.Context, projectID, subscriptionID string) (*pubsubv1.Subscription, error) {
	return c.svc.GetSubscription(ctx, &pubsubv1.GetSubscriptionRequest{ProjectId: projectID, SubscriptionId: subscriptionID})
}

// ListSubscriptions lazily iterates the Project's Subscriptions. A non-empty
// topicID narrows the listing to that Topic.
func (c *Client) ListSubscriptions(ctx context.Context, projectID, topicID string) iter.Seq2[*pubsubv1.Subscription, error] {
	return paging.All(func(pageToken string) ([]*pubsubv1.Subscription, string, error) {
		resp, err := c.svc.ListSubscriptions(ctx, &pubsubv1.ListSubscriptionsRequest{ProjectId: projectID, TopicId: topicID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Subscriptions, resp.NextPageToken, nil
	})
}

// UpdateSubscription changes the fields of req.Resource named in req.UpdateMask
// (ack_wait_seconds, max_deliver; 0 selects the platform default). name,
// topic_id and start_from are immutable; delivery progress is kept. A non-empty
// req.Resource.Etag makes the call fail with Aborted when the Subscription
// changed since that version was read.
func (c *Client) UpdateSubscription(ctx context.Context, req *pubsubv1.UpdateSubscriptionRequest) (*pubsubv1.Subscription, error) {
	return c.svc.UpdateSubscription(ctx, req)
}

// DeleteSubscription deletes the Subscription.
func (c *Client) DeleteSubscription(ctx context.Context, projectID, subscriptionID string) (*pubsubv1.Subscription, error) {
	resp, err := c.svc.DeleteSubscription(ctx, &pubsubv1.DeleteSubscriptionRequest{ProjectId: projectID, SubscriptionId: subscriptionID})
	if err != nil {
		return nil, err
	}
	return resp.GetSubscription(), nil
}

// IssueCredentials signs a short-lived NATS user JWT for the caller's NKey
// public key, limited to the one Topic (PUBLISHER) or Subscription
// (SUBSCRIBER) named in req.
func (c *Client) IssueCredentials(ctx context.Context, req *pubsubv1.IssueCredentialsRequest) (*pubsubv1.IssueCredentialsResponse, error) {
	return c.svc.IssueCredentials(ctx, req)
}

// RevokeCredentials revokes every credential issued so far to userPublicKey.
func (c *Client) RevokeCredentials(ctx context.Context, projectID, userPublicKey string) error {
	_, err := c.svc.RevokeCredentials(ctx, &pubsubv1.RevokeCredentialsRequest{ProjectId: projectID, UserPublicKey: userPublicKey})
	return err
}

// GetUsage returns the Project's retained bytes/messages and open connections.
func (c *Client) GetUsage(ctx context.Context, projectID string) (*pubsubv1.GetUsageResponse, error) {
	return c.svc.GetUsage(ctx, &pubsubv1.GetUsageRequest{ProjectId: projectID})
}

// PublishMessageOption customises PublishMessage.
type PublishMessageOption func(*pubsubv1.PublishMessageRequest)

// WithPublishRequestID makes PublishMessage safe to retry: a repeat with the same
// id on the same Topic within 2 minutes stores no second message (at most 128
// characters).
func WithPublishRequestID(id string) PublishMessageOption {
	return func(req *pubsubv1.PublishMessageRequest) { req.RequestId = id }
}

// PublishMessage publishes one test message to an ACTIVE Topic without issuing
// a credential and returns its sequence in the Topic's stream. Production
// publishers connect to NATS with a PUBLISHER credential instead.
func (c *Client) PublishMessage(ctx context.Context, projectID, topicID string, data []byte, headers map[string]string, opts ...PublishMessageOption) (uint64, error) {
	req := &pubsubv1.PublishMessageRequest{ProjectId: projectID, TopicId: topicID, Data: data, Headers: headers}
	for _, opt := range opts {
		opt(req)
	}
	resp, err := c.svc.PublishMessage(ctx, req)
	if err != nil {
		return 0, err
	}
	return resp.Sequence, nil
}

// PeekMessages reads retained messages of a Topic without consuming them. With
// req.SubscriptionId and no StartSequence it shows what that Subscription has
// not acknowledged yet.
func (c *Client) PeekMessages(ctx context.Context, req *pubsubv1.PeekMessagesRequest) (*pubsubv1.PeekMessagesResponse, error) {
	return c.svc.PeekMessages(ctx, req)
}

// GetLimits returns the Project's Topic and Subscription count limits and how
// many of each it has.
func (c *Client) GetLimits(ctx context.Context, projectID string) ([]*commonv1.ResourceLimit, error) {
	resp, err := c.svc.GetLimits(ctx, &pubsubv1.GetLimitsRequest{ProjectId: projectID})
	if err != nil {
		return nil, err
	}
	return resp.Limits, nil
}
