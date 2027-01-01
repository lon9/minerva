package storage_test

import (
	"context"
	"testing"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

type limitsServer struct {
	storagev1.UnimplementedStorageServiceServer
	gotProject string
}

func (s *limitsServer) GetLimits(_ context.Context, req *storagev1.GetLimitsRequest) (*storagev1.GetLimitsResponse, error) {
	s.gotProject = req.GetProjectId()
	return &storagev1.GetLimitsResponse{Limits: []*commonv1.ResourceLimit{{Resource: "buckets", Limit: 20, Used: 3}}}, nil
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
	if len(limits) != 1 || limits[0].GetResource() != "buckets" || limits[0].GetLimit() != 20 || limits[0].GetUsed() != 3 {
		t.Errorf("limits = %v", limits)
	}
}
