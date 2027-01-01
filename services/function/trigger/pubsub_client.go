package trigger

import (
	"context"
	"iter"

	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

// pubsubClient adapts the generated PubSubService client to PubSubAPI, paging
// through the list RPCs.
type pubsubClient struct {
	svc pubsubv1.PubSubServiceClient
}

// NewPubSubAPI wraps a PubSubService client.
func NewPubSubAPI(svc pubsubv1.PubSubServiceClient) PubSubAPI { return pubsubClient{svc: svc} }

func (c pubsubClient) ListTopics(ctx context.Context, projectID string) iter.Seq2[*pubsubv1.Topic, error] {
	return func(yield func(*pubsubv1.Topic, error) bool) {
		token := ""
		for {
			resp, err := c.svc.ListTopics(ctx, &pubsubv1.ListTopicsRequest{ProjectId: projectID, PageToken: token})
			if err != nil {
				yield(nil, err)
				return
			}
			for _, t := range resp.GetTopics() {
				if !yield(t, nil) {
					return
				}
			}
			if token = resp.GetNextPageToken(); token == "" {
				return
			}
		}
	}
}

func (c pubsubClient) ListSubscriptions(ctx context.Context, projectID, topicID string) iter.Seq2[*pubsubv1.Subscription, error] {
	return func(yield func(*pubsubv1.Subscription, error) bool) {
		token := ""
		for {
			resp, err := c.svc.ListSubscriptions(ctx, &pubsubv1.ListSubscriptionsRequest{ProjectId: projectID, TopicId: topicID, PageToken: token})
			if err != nil {
				yield(nil, err)
				return
			}
			for _, s := range resp.GetSubscriptions() {
				if !yield(s, nil) {
					return
				}
			}
			if token = resp.GetNextPageToken(); token == "" {
				return
			}
		}
	}
}

func (c pubsubClient) IssueCredentials(ctx context.Context, req *pubsubv1.IssueCredentialsRequest) (*pubsubv1.IssueCredentialsResponse, error) {
	return c.svc.IssueCredentials(ctx, req)
}
