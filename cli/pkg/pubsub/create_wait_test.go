package pubsub_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/pubsub"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

type waitTopicServer struct {
	pubsubv1.UnimplementedPubSubServiceServer
	status *commonv1.ResourceStatus
}

func (s *waitTopicServer) CreateTopic(context.Context, *pubsubv1.CreateTopicRequest) (*pubsubv1.Topic, error) {
	return &pubsubv1.Topic{Name: "n", Status: s.status}, nil
}

func (s *waitTopicServer) GetTopic(context.Context, *pubsubv1.GetTopicRequest) (*pubsubv1.Topic, error) {
	return &pubsubv1.Topic{Name: "n", Status: s.status}, nil
}

func TestTopicsCreate_Wait(t *testing.T) {
	for _, tc := range []struct {
		phase   commonv1.ResourcePhase
		reason  string
		wantErr bool
	}{
		{commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "", false},
		{commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "Broken", true},
	} {
		// Arrange
		status := &commonv1.ResourceStatus{Phase: tc.phase, Reason: tc.reason}
		f, stdout := clitest.NewFactory(t, func(s *grpc.Server) { pubsubv1.RegisterPubSubServiceServer(s, &waitTopicServer{status: status}) })

		// Act
		err := clitest.Exec(t, clitest.NewRootCmd(pubsub.NewCommand(f)), stdout, "pubsub", "topics", "create", "n", "--project", "11111111-1111-1111-1111-111111111111", "--wait")

		// Assert
		if (err != nil) != tc.wantErr {
			t.Errorf("%v %q: err = %v\noutput:\n%s", tc.phase, tc.reason, err, stdout.String())
		}
		if tc.wantErr && err != nil && !strings.Contains(err.Error(), "did not become ready") {
			t.Errorf("unexpected error: %v", err)
		}
	}
}

type waitSubscriptionServer struct {
	pubsubv1.UnimplementedPubSubServiceServer
	status *commonv1.ResourceStatus
}

func (s *waitSubscriptionServer) CreateSubscription(context.Context, *pubsubv1.CreateSubscriptionRequest) (*pubsubv1.Subscription, error) {
	return &pubsubv1.Subscription{Name: "n", Status: s.status}, nil
}

func (s *waitSubscriptionServer) GetSubscription(context.Context, *pubsubv1.GetSubscriptionRequest) (*pubsubv1.Subscription, error) {
	return &pubsubv1.Subscription{Name: "n", Status: s.status}, nil
}

func (s *waitSubscriptionServer) ListTopics(context.Context, *pubsubv1.ListTopicsRequest) (*pubsubv1.ListTopicsResponse, error) {
	return &pubsubv1.ListTopicsResponse{Topics: []*pubsubv1.Topic{{TopicId: "top-1", Name: "t"}}}, nil
}

func TestSubscriptionsCreate_Wait(t *testing.T) {
	for _, tc := range []struct {
		phase   commonv1.ResourcePhase
		reason  string
		wantErr bool
	}{
		{commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "", false},
		{commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "Broken", true},
	} {
		// Arrange
		status := &commonv1.ResourceStatus{Phase: tc.phase, Reason: tc.reason}
		f, stdout := clitest.NewFactory(t, func(s *grpc.Server) { pubsubv1.RegisterPubSubServiceServer(s, &waitSubscriptionServer{status: status}) })

		// Act
		err := clitest.Exec(t, clitest.NewRootCmd(pubsub.NewCommand(f)), stdout, "pubsub", "subscriptions", "create", "n", "--topic", "t", "--project", "11111111-1111-1111-1111-111111111111", "--wait")

		// Assert
		if (err != nil) != tc.wantErr {
			t.Errorf("%v %q: err = %v\noutput:\n%s", tc.phase, tc.reason, err, stdout.String())
		}
		if tc.wantErr && err != nil && !strings.Contains(err.Error(), "did not become ready") {
			t.Errorf("unexpected error: %v", err)
		}
	}
}
