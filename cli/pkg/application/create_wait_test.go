package application_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/application"
	"github.com/lon9/minerva/cli/pkg/clitest"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

type waitVolumeServer struct {
	applicationv1.UnimplementedVolumeServiceServer
	status *commonv1.ResourceStatus
}

func (s *waitVolumeServer) CreateVolume(context.Context, *applicationv1.CreateVolumeRequest) (*applicationv1.Volume, error) {
	return &applicationv1.Volume{Name: "n", Status: s.status}, nil
}

func (s *waitVolumeServer) GetVolume(context.Context, *applicationv1.GetVolumeRequest) (*applicationv1.Volume, error) {
	return &applicationv1.Volume{Name: "n", Status: s.status}, nil
}

func TestVolumesCreate_Wait(t *testing.T) {
	for _, tc := range []struct {
		phase   commonv1.ResourcePhase
		reason  string
		wantErr bool
	}{
		{commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "", false},
		{commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "Broken", true},
		{commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "WaitingForFirstConsumer", false},
	} {
		// Arrange
		status := &commonv1.ResourceStatus{Phase: tc.phase, Reason: tc.reason}
		f, stdout := clitest.NewFactory(t, func(s *grpc.Server) { applicationv1.RegisterVolumeServiceServer(s, &waitVolumeServer{status: status}) })

		// Act
		err := clitest.Exec(t, clitest.NewRootCmd(application.NewVolumesCommand(f)), stdout, "volumes", "create", "--project", "11111111-1111-1111-1111-111111111111", "--environment", "22222222-2222-2222-2222-222222222222", "--name", "n", "--size-gb", "1", "--wait")

		// Assert
		if (err != nil) != tc.wantErr {
			t.Errorf("%v %q: err = %v\noutput:\n%s", tc.phase, tc.reason, err, stdout.String())
		}
		if tc.wantErr && err != nil && !strings.Contains(err.Error(), "did not become ready") {
			t.Errorf("unexpected error: %v", err)
		}
	}
}
