package build_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	"github.com/lon9/minerva/sdk/go/status"
)

func TestWaitBuild_ReturnsOnceTheBuildReachesAFinalPhase(t *testing.T) {
	// Arrange
	var calls atomic.Int32
	phases := []commonv1.ResourcePhase{
		commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS,
		commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS,
		commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE,
	}
	client := newTestClient(t, &mockBuildServer{
		getBuild: func(context.Context, *buildv1.GetBuildRequest) (*buildv1.Build, error) {
			i := int(calls.Add(1)) - 1
			return &buildv1.Build{BuildId: "b-1", Status: &commonv1.ResourceStatus{Phase: phases[i]}}, nil
		},
	})

	// Act
	b, err := client.WaitBuild(context.Background(), "p", "e", "b-1", time.Millisecond)

	// Assert
	if err != nil {
		t.Fatalf("WaitBuild: %v", err)
	}
	if !status.Available(b.GetStatus()) || calls.Load() != 3 {
		t.Errorf("status=%v calls=%d, want AVAILABLE after 3 reads", b.GetStatus(), calls.Load())
	}
}

func TestWaitBuild_ReturnsAFailedBuildWithoutAnError(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockBuildServer{
		getBuild: func(context.Context, *buildv1.GetBuildRequest) (*buildv1.Build, error) {
			return &buildv1.Build{Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, Reason: "Failed"}}, nil
		},
	})

	// Act
	b, err := client.WaitBuild(context.Background(), "p", "e", "b-1", time.Millisecond)

	// Assert
	if err != nil || !status.Failed(b.GetStatus()) {
		t.Errorf("status=%v err=%v", b.GetStatus(), err)
	}
}

func TestWaitBuild_StopsWhenTheContextEnds(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockBuildServer{
		getBuild: func(context.Context, *buildv1.GetBuildRequest) (*buildv1.Build, error) {
			return &buildv1.Build{Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Running"}}, nil
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()

	// Act
	_, err := client.WaitBuild(ctx, "p", "e", "b-1", 5*time.Millisecond)

	// Assert
	if err == nil {
		t.Fatal("WaitBuild returned nil after the context ended")
	}
}
