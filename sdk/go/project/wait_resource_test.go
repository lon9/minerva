package project_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type waitEnvironmentServer struct {
	projectv1.UnimplementedProjectServiceServer
	statuses []*commonv1.ResourceStatus
	calls    atomic.Int32
}

func (s *waitEnvironmentServer) GetEnvironment(context.Context, *projectv1.GetEnvironmentRequest) (*projectv1.Environment, error) {
	i := min(int(s.calls.Add(1)), len(s.statuses)) - 1
	return &projectv1.Environment{Status: s.statuses[i]}, nil
}

func TestWaitEnvironment_PollsUntilThereIsNothingToWaitFor(t *testing.T) {
	progress := &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Provisioning"}
	ends := []*commonv1.ResourceStatus{
		{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE},
		{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED},
		{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "AwaitingProvisioning"},
		{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "NoWorkloadServiceEnabled"},
	}
	for _, end := range ends {
		// Arrange
		server := &waitEnvironmentServer{statuses: []*commonv1.ResourceStatus{progress, end}}
		client := newTestClient(t, server)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// Act
		got, err := client.WaitEnvironment(ctx, "p", "e", time.Millisecond)

		// Assert
		if err != nil || server.calls.Load() != 2 || got.GetStatus().GetReason() != end.GetReason() {
			t.Errorf("%v: status=%v calls=%d err=%v", end, got.GetStatus(), server.calls.Load(), err)
		}
	}
}
