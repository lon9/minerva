package pubsub_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/pubsub"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

type goneServerTopic struct {
	pubsubv1.UnimplementedPubSubServiceServer
	deleting string
}

func (s *goneServerTopic) DeleteTopic(context.Context, *pubsubv1.DeleteTopicRequest) (*pubsubv1.DeleteTopicResponse, error) {
	return &pubsubv1.DeleteTopicResponse{Topic: &pubsubv1.Topic{}}, nil
}

func (s *goneServerTopic) GetTopic(context.Context, *pubsubv1.GetTopicRequest) (*pubsubv1.Topic, error) {
	if s.deleting != "" {
		return &pubsubv1.Topic{Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, Reason: s.deleting}}, nil
	}
	return nil, grpcstatus.Error(codes.NotFound, "gone")
}

func TestTopicDelete_Wait(t *testing.T) {
	for _, tc := range []struct {
		deleting string
		wantErr  bool
	}{{"", false}, {"DeletionBlocked", true}} {
		// Arrange
		server := &goneServerTopic{deleting: tc.deleting}
		f, stdout := clitest.NewFactory(t, func(s *grpc.Server) { pubsubv1.RegisterPubSubServiceServer(s, server) })

		// Act
		err := clitest.Exec(t, clitest.NewRootCmd(pubsub.NewCommand(f)), stdout, "pubsub", "topics", "delete", "33333333-3333-3333-3333-333333333333", "--yes", "--project", "11111111-1111-1111-1111-111111111111", "--wait")

		// Assert
		if (err != nil) != tc.wantErr {
			t.Errorf("deleting=%q: err = %v\noutput:\n%s", tc.deleting, err, stdout.String())
		}
		if tc.wantErr && err != nil && !strings.Contains(err.Error(), "DeletionBlocked") {
			t.Errorf("unexpected error: %v", err)
		}
	}
}

type goneServerSubscription struct {
	pubsubv1.UnimplementedPubSubServiceServer
	deleting string
}

func (s *goneServerSubscription) DeleteSubscription(context.Context, *pubsubv1.DeleteSubscriptionRequest) (*pubsubv1.DeleteSubscriptionResponse, error) {
	return &pubsubv1.DeleteSubscriptionResponse{Subscription: &pubsubv1.Subscription{}}, nil
}

func (s *goneServerSubscription) GetSubscription(context.Context, *pubsubv1.GetSubscriptionRequest) (*pubsubv1.Subscription, error) {
	if s.deleting != "" {
		return &pubsubv1.Subscription{Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, Reason: s.deleting}}, nil
	}
	return nil, grpcstatus.Error(codes.NotFound, "gone")
}

func TestSubscriptionDelete_Wait(t *testing.T) {
	for _, tc := range []struct {
		deleting string
		wantErr  bool
	}{{"", false}, {"DeletionBlocked", true}} {
		// Arrange
		server := &goneServerSubscription{deleting: tc.deleting}
		f, stdout := clitest.NewFactory(t, func(s *grpc.Server) { pubsubv1.RegisterPubSubServiceServer(s, server) })

		// Act
		err := clitest.Exec(t, clitest.NewRootCmd(pubsub.NewCommand(f)), stdout, "pubsub", "subscriptions", "delete", "33333333-3333-3333-3333-333333333333", "--yes", "--project", "11111111-1111-1111-1111-111111111111", "--wait")

		// Assert
		if (err != nil) != tc.wantErr {
			t.Errorf("deleting=%q: err = %v\noutput:\n%s", tc.deleting, err, stdout.String())
		}
		if tc.wantErr && err != nil && !strings.Contains(err.Error(), "DeletionBlocked") {
			t.Errorf("unexpected error: %v", err)
		}
	}
}
