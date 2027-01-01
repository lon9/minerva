package pubsub_test

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

type goneTopicServer struct {
	pubsubv1.UnimplementedPubSubServiceServer
}

func (goneTopicServer) GetTopic(context.Context, *pubsubv1.GetTopicRequest) (*pubsubv1.Topic, error) {
	return nil, grpcstatus.Error(codes.NotFound, "gone")
}

func TestWaitTopicDeleted_ReturnsOnceItIsNotFound(t *testing.T) {
	// Arrange
	client := newTestClient(t, goneTopicServer{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Act
	err := client.WaitTopicDeleted(ctx, "p", "t", time.Millisecond)

	// Assert
	if err != nil {
		t.Fatalf("WaitTopicDeleted: %v", err)
	}
}

type goneSubscriptionServer struct {
	pubsubv1.UnimplementedPubSubServiceServer
}

func (goneSubscriptionServer) GetSubscription(context.Context, *pubsubv1.GetSubscriptionRequest) (*pubsubv1.Subscription, error) {
	return nil, grpcstatus.Error(codes.NotFound, "gone")
}

func TestWaitSubscriptionDeleted_ReturnsOnceItIsNotFound(t *testing.T) {
	// Arrange
	client := newTestClient(t, goneSubscriptionServer{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Act
	err := client.WaitSubscriptionDeleted(ctx, "p", "s", time.Millisecond)

	// Assert
	if err != nil {
		t.Fatalf("WaitSubscriptionDeleted: %v", err)
	}
}
