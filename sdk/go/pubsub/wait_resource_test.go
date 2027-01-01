package pubsub_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

type waitTopicServer struct {
	pubsubv1.UnimplementedPubSubServiceServer
	statuses []*commonv1.ResourceStatus
	calls    atomic.Int32
}

func (s *waitTopicServer) GetTopic(context.Context, *pubsubv1.GetTopicRequest) (*pubsubv1.Topic, error) {
	i := min(int(s.calls.Add(1)), len(s.statuses)) - 1
	return &pubsubv1.Topic{Status: s.statuses[i]}, nil
}

func TestWaitTopic_PollsUntilThereIsNothingToWaitFor(t *testing.T) {
	progress := &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Provisioning"}
	ends := []*commonv1.ResourceStatus{
		{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE},
		{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED},
	}
	for _, end := range ends {
		// Arrange
		server := &waitTopicServer{statuses: []*commonv1.ResourceStatus{progress, end}}
		client := newTestClient(t, server)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// Act
		got, err := client.WaitTopic(ctx, "p", "t", time.Millisecond)

		// Assert
		if err != nil || server.calls.Load() != 2 || got.GetStatus().GetReason() != end.GetReason() {
			t.Errorf("%v: status=%v calls=%d err=%v", end, got.GetStatus(), server.calls.Load(), err)
		}
	}
}

type waitSubscriptionServer struct {
	pubsubv1.UnimplementedPubSubServiceServer
	statuses []*commonv1.ResourceStatus
	calls    atomic.Int32
}

func (s *waitSubscriptionServer) GetSubscription(context.Context, *pubsubv1.GetSubscriptionRequest) (*pubsubv1.Subscription, error) {
	i := min(int(s.calls.Add(1)), len(s.statuses)) - 1
	return &pubsubv1.Subscription{Status: s.statuses[i]}, nil
}

func TestWaitSubscription_PollsUntilThereIsNothingToWaitFor(t *testing.T) {
	progress := &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Provisioning"}
	ends := []*commonv1.ResourceStatus{
		{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE},
		{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED},
	}
	for _, end := range ends {
		// Arrange
		server := &waitSubscriptionServer{statuses: []*commonv1.ResourceStatus{progress, end}}
		client := newTestClient(t, server)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// Act
		got, err := client.WaitSubscription(ctx, "p", "s", time.Millisecond)

		// Assert
		if err != nil || server.calls.Load() != 2 || got.GetStatus().GetReason() != end.GetReason() {
			t.Errorf("%v: status=%v calls=%d err=%v", end, got.GetStatus(), server.calls.Load(), err)
		}
	}
}
