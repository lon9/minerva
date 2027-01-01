package function_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/sdk/go/status"
)

func version(id, buildID string, p commonv1.ResourcePhase) *functionv1.FunctionVersion {
	return &functionv1.FunctionVersion{FunctionVersionId: id, BuildId: buildID, Status: &commonv1.ResourceStatus{Phase: p}}
}

func TestWaitFunctionVersion_WaitsForTheVersionOfTheBuildToAppearAndSettle(t *testing.T) {
	// Arrange: the Deployer has not created the version yet on the first two reads, then it is pending, then ready.
	var calls atomic.Int32
	replies := [][]*functionv1.FunctionVersion{
		{version("v-0", "other-build", commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE)},
		{version("v-0", "other-build", commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE)},
		{version("v-1", "b-1", commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS), version("v-0", "other-build", commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE)},
		{version("v-1", "b-1", commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE), version("v-0", "other-build", commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE)},
	}
	client := newTestClient(t, &mockServer{listV: func(*functionv1.ListFunctionVersionsRequest) (*functionv1.ListFunctionVersionsResponse, error) {
		return &functionv1.ListFunctionVersionsResponse{Versions: replies[int(calls.Add(1))-1]}, nil
	}})

	// Act
	v, err := client.WaitFunctionVersion(context.Background(), "p", "e", "fn-1", "b-1", time.Millisecond)

	// Assert
	if err != nil {
		t.Fatalf("WaitFunctionVersion: %v", err)
	}
	if v.GetFunctionVersionId() != "v-1" || !status.Available(v.GetStatus()) || calls.Load() != 4 {
		t.Errorf("version=%v calls=%d, want v-1 AVAILABLE after 4 reads", v, calls.Load())
	}
}

func TestWaitFunctionVersion_ReturnsAFailedVersionWithoutAnError(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{listV: func(*functionv1.ListFunctionVersionsRequest) (*functionv1.ListFunctionVersionsResponse, error) {
		return &functionv1.ListFunctionVersionsResponse{Versions: []*functionv1.FunctionVersion{version("v-1", "b-1", commonv1.ResourcePhase_RESOURCE_PHASE_FAILED)}}, nil
	}})

	// Act
	v, err := client.WaitFunctionVersion(context.Background(), "p", "e", "fn-1", "b-1", time.Millisecond)

	// Assert
	if err != nil || !status.Failed(v.GetStatus()) {
		t.Errorf("version=%v err=%v", v, err)
	}
}

func TestWaitFunctionVersion_StopsWhenTheContextEndsBeforeTheVersionExists(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{listV: func(*functionv1.ListFunctionVersionsRequest) (*functionv1.ListFunctionVersionsResponse, error) {
		return &functionv1.ListFunctionVersionsResponse{}, nil
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()

	// Act
	_, err := client.WaitFunctionVersion(ctx, "p", "e", "fn-1", "b-1", 5*time.Millisecond)

	// Assert
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want DeadlineExceeded", err)
	}
}
