package release_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	releasev1 "github.com/lon9/minerva/proto/paas/release/v1"
	"github.com/lon9/minerva/sdk/go/status"
)

func TestWaitRelease_ReturnsWhenTheReleaseBecomesActive(t *testing.T) {
	// Arrange
	var calls atomic.Int32
	phases := []commonv1.ResourcePhase{
		commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS,
		commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE,
	}
	client := newTestClient(t, &mockReleaseServer{
		getRelease: func(context.Context, *releasev1.GetReleaseRequest) (*releasev1.Release, error) {
			i := int(calls.Add(1)) - 1
			return &releasev1.Release{ReleaseId: "r-1", Status: &commonv1.ResourceStatus{Phase: phases[i]}}, nil
		},
	})

	// Act
	r, err := client.WaitRelease(context.Background(), "p", "e", "r-1", time.Millisecond)

	// Assert
	if err != nil || !status.Available(r.GetStatus()) || calls.Load() != 2 {
		t.Errorf("status=%v calls=%d err=%v", r.GetStatus(), calls.Load(), err)
	}
}

func TestWaitRelease_TreatsFailedAndStoppedAsFinal(t *testing.T) {
	for _, phase := range []commonv1.ResourcePhase{
		commonv1.ResourcePhase_RESOURCE_PHASE_FAILED,
		commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED,
	} {
		t.Run(phase.String(), func(t *testing.T) {
			// Arrange
			client := newTestClient(t, &mockReleaseServer{
				getRelease: func(context.Context, *releasev1.GetReleaseRequest) (*releasev1.Release, error) {
					return &releasev1.Release{Status: &commonv1.ResourceStatus{Phase: phase}}, nil
				},
			})

			// Act
			r, err := client.WaitRelease(context.Background(), "p", "e", "r-1", time.Millisecond)

			// Assert
			if err != nil || r.GetStatus().GetPhase() != phase {
				t.Errorf("status=%v err=%v", r.GetStatus(), err)
			}
		})
	}
}

func TestWaitRelease_StopsWhenOnlyTheUserCanMoveItForward(t *testing.T) {
	// Arrange
	var calls atomic.Int32
	client := newTestClient(t, &mockReleaseServer{
		getRelease: func(context.Context, *releasev1.GetReleaseRequest) (*releasev1.Release, error) {
			calls.Add(1)
			return &releasev1.Release{Status: &commonv1.ResourceStatus{
				Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "NonRootRequired",
			}}, nil
		},
	})

	// Act
	r, err := client.WaitRelease(context.Background(), "p", "e", "r-1", time.Millisecond)

	// Assert
	if err != nil || r.GetStatus().GetReason() != "NonRootRequired" || calls.Load() != 1 {
		t.Errorf("status=%v calls=%d err=%v", r.GetStatus(), calls.Load(), err)
	}
}
