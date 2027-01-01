package routing_test

import (
	"context"
	"testing"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
)

type limitsServer struct {
	routingv1.UnimplementedRoutingServiceServer
	gotProject string
}

func (s *limitsServer) GetLimits(_ context.Context, req *routingv1.GetLimitsRequest) (*routingv1.GetLimitsResponse, error) {
	s.gotProject = req.GetProjectId()
	return &routingv1.GetLimitsResponse{Limits: []*commonv1.ResourceLimit{{Resource: "custom_domains", Limit: 20, Used: 3}}}, nil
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
	if len(limits) != 1 || limits[0].GetResource() != "custom_domains" || limits[0].GetLimit() != 20 || limits[0].GetUsed() != 3 {
		t.Errorf("limits = %v", limits)
	}
}
