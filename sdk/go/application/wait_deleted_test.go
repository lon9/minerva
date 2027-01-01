package application_test

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

type goneVolumeServer struct {
	applicationv1.UnimplementedVolumeServiceServer
}

func (goneVolumeServer) GetVolume(context.Context, *applicationv1.GetVolumeRequest) (*applicationv1.Volume, error) {
	return nil, grpcstatus.Error(codes.NotFound, "gone")
}

func TestWaitVolumeDeleted_ReturnsOnceItIsNotFound(t *testing.T) {
	// Arrange
	client := newVolumeTestClient(t, goneVolumeServer{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Act
	err := client.WaitVolumeDeleted(ctx, "p", "e", "v", time.Millisecond)

	// Assert
	if err != nil {
		t.Fatalf("WaitVolumeDeleted: %v", err)
	}
}
