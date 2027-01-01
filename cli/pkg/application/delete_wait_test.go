package application_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	"github.com/lon9/minerva/cli/pkg/application"
	"github.com/lon9/minerva/cli/pkg/clitest"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

type goneServerVolume struct {
	applicationv1.UnimplementedVolumeServiceServer
	deleting string
}

func (s *goneServerVolume) DeleteVolume(context.Context, *applicationv1.DeleteVolumeRequest) (*applicationv1.DeleteVolumeResponse, error) {
	return &applicationv1.DeleteVolumeResponse{}, nil
}

func (s *goneServerVolume) GetVolume(context.Context, *applicationv1.GetVolumeRequest) (*applicationv1.Volume, error) {
	if s.deleting != "" {
		return &applicationv1.Volume{Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, Reason: s.deleting}}, nil
	}
	return nil, grpcstatus.Error(codes.NotFound, "gone")
}

func TestVolumeDelete_Wait(t *testing.T) {
	for _, tc := range []struct {
		deleting string
		wantErr  bool
	}{{"", false}, {"DeletionBlocked", true}} {
		// Arrange
		server := &goneServerVolume{deleting: tc.deleting}
		f, stdout := clitest.NewFactory(t, func(s *grpc.Server) { applicationv1.RegisterVolumeServiceServer(s, server) })

		// Act
		err := clitest.Exec(t, clitest.NewRootCmd(application.NewVolumesCommand(f)), stdout, "volumes", "delete", "33333333-3333-3333-3333-333333333333", "--yes", "--project", "11111111-1111-1111-1111-111111111111", "--environment", "22222222-2222-2222-2222-222222222222", "--wait")

		// Assert
		if (err != nil) != tc.wantErr {
			t.Errorf("deleting=%q: err = %v\noutput:\n%s", tc.deleting, err, stdout.String())
		}
		if tc.wantErr && err != nil && !strings.Contains(err.Error(), "DeletionBlocked") {
			t.Errorf("unexpected error: %v", err)
		}
	}
}
