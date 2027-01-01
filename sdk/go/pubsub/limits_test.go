package pubsub_test

import (
	"context"
	"testing"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

type limitsServer struct {
	pubsubv1.UnimplementedPubSubServiceServer
	gotProject string
}

func (s *limitsServer) GetLimits(_ context.Context, req *pubsubv1.GetLimitsRequest) (*pubsubv1.GetLimitsResponse, error) {
	s.gotProject = req.GetProjectId()
	return &pubsubv1.GetLimitsResponse{Limits: []*commonv1.ResourceLimit{{Resource: "topics", Limit: 20, Used: 3}}}, nil
}

func TestGetLimits_SendsTheProjectAndReturnsTheLimits(t *testing.T) {
	// Arrange
	srv := &limitsServer{}
	client := newTestClient(t, srv)

	// Act
	limits, err := client.GetLimits(context.Background(), "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("GetLimits: %v", err)
	}
	if srv.gotProject != "proj-1" {
		t.Errorf("project = %q, want proj-1", srv.gotProject)
	}
	if len(limits) != 1 || limits[0].GetResource() != "topics" || limits[0].GetLimit() != 20 || limits[0].GetUsed() != 3 {
		t.Errorf("limits = %v", limits)
	}
}
