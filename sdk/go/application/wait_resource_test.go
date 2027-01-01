package application_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

type waitVolumeServer struct {
	applicationv1.UnimplementedVolumeServiceServer
	statuses []*commonv1.ResourceStatus
	calls    atomic.Int32
}

func (s *waitVolumeServer) GetVolume(context.Context, *applicationv1.GetVolumeRequest) (*applicationv1.Volume, error) {
	i := min(int(s.calls.Add(1)), len(s.statuses)) - 1
	return &applicationv1.Volume{Status: s.statuses[i]}, nil
}

func TestWaitVolume_PollsUntilThereIsNothingToWaitFor(t *testing.T) {
	progress := &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Provisioning"}
	ends := []*commonv1.ResourceStatus{
		{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE},
		{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED},
		{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "WaitingForFirstConsumer"},
	}
	for _, end := range ends {
		// Arrange
		server := &waitVolumeServer{statuses: []*commonv1.ResourceStatus{progress, end}}
		client := newVolumeTestClient(t, server)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// Act
		got, err := client.WaitVolume(ctx, "p", "e", "v", time.Millisecond)

		// Assert
		if err != nil || server.calls.Load() != 2 || got.GetStatus().GetReason() != end.GetReason() {
			t.Errorf("%v: status=%v calls=%d err=%v", end, got.GetStatus(), server.calls.Load(), err)
		}
	}
}
