package project_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/project"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type waitEnvironmentServer struct {
	projectv1.UnimplementedProjectServiceServer
	status *commonv1.ResourceStatus
}

func (s *waitEnvironmentServer) CreateEnvironment(context.Context, *projectv1.CreateEnvironmentRequest) (*projectv1.Environment, error) {
	return &projectv1.Environment{Name: "n", Status: s.status}, nil
}

func (s *waitEnvironmentServer) GetEnvironment(context.Context, *projectv1.GetEnvironmentRequest) (*projectv1.Environment, error) {
	return &projectv1.Environment{Name: "n", Status: s.status}, nil
}

func TestEnvironmentsCreate_Wait(t *testing.T) {
	for _, tc := range []struct {
		phase   commonv1.ResourcePhase
		reason  string
		wantErr bool
	}{
		{commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "", false},
		{commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "Broken", true},
		{commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "AwaitingProvisioning", false},
		{commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "NoWorkloadServiceEnabled", false},
	} {
		// Arrange
		status := &commonv1.ResourceStatus{Phase: tc.phase, Reason: tc.reason}
		f, stdout := clitest.NewFactory(t, func(s *grpc.Server) {
			projectv1.RegisterProjectServiceServer(s, &waitEnvironmentServer{status: status})
		})

		// Act
		err := clitest.Exec(t, clitest.NewRootCmd(project.NewCommand(f)), stdout, "projects", "environments", "create", "--project", "11111111-1111-1111-1111-111111111111", "--name", "n", "--wait")

		// Assert
		if (err != nil) != tc.wantErr {
			t.Errorf("%v %q: err = %v\noutput:\n%s", tc.phase, tc.reason, err, stdout.String())
		}
		if tc.wantErr && err != nil && !strings.Contains(err.Error(), "did not become ready") {
			t.Errorf("unexpected error: %v", err)
		}
	}
}
