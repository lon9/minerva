package pubsub_test

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/lon9/minerva/db/pubsubrepo"
	"github.com/lon9/minerva/pkg/etag"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/services/pubsub"
)

// updateTopic updates with the etag of the resource as it is now, the way a caller that
// has just read it would. A test that cares about the etag sets resource.Etag itself.
func updateTopic(t testing.TB, s *pubsub.Service, ctx context.Context, in pubsub.UpdateTopicInput) (pubsubrepo.Topic, error) {
	if in.Resource.GetEtag() == "" {
		resource := &pubsubv1.Topic{}
		if in.Resource != nil {
			resource = proto.Clone(in.Resource).(*pubsubv1.Topic)
		}
		resource.Etag = "unreadable"
		if current, errGet := s.GetTopic(ctx, in.ProjectID, in.TopicID); errGet == nil {
			resource.Etag = etag.FromTime(current.UpdatedAt)
		}
		in.Resource = resource
	}
	return s.UpdateTopic(ctx, in)
}

// updateSubscription updates with the etag of the resource as it is now, the way a caller that
// has just read it would. A test that cares about the etag sets resource.Etag itself.
func updateSubscription(t testing.TB, s *pubsub.Service, ctx context.Context, in pubsub.UpdateSubscriptionInput) (pubsubrepo.Subscription, error) {
	if in.Resource.GetEtag() == "" {
		resource := &pubsubv1.Subscription{}
		if in.Resource != nil {
			resource = proto.Clone(in.Resource).(*pubsubv1.Subscription)
		}
		resource.Etag = "unreadable"
		if current, errGet := s.GetSubscription(ctx, in.ProjectID, in.SubscriptionID); errGet == nil {
			resource.Etag = etag.FromTime(current.UpdatedAt)
		}
		in.Resource = resource
	}
	return s.UpdateSubscription(ctx, in)
}
