package ai_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	"github.com/lon9/minerva/sdk/go/ai"
)

func inProgress() *aiv1.AiRun {
	return &aiv1.AiRun{AiRunId: "run-1", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS}}
}

func TestAnalyzeFailure_WaitsForTheStartedRun(t *testing.T) {
	var asked *aiv1.GetAiRunRequest
	client := newTestClient(t, &mockServer{start: inProgress(), getRun: func(r *aiv1.GetAiRunRequest) (*aiv1.AiRun, error) {
		asked = r
		return &aiv1.AiRun{
			Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE},
			Result: &aiv1.AiRun_Analysis{Analysis: &aiv1.AnalyzeFailureResult{Summary: "s"}},
		}, nil
	}})

	got, err := client.AnalyzeFailure(context.Background(), "p-1", "e-1", ai.BuildTarget("b-1"))

	if err != nil || got.GetSummary() != "s" {
		t.Fatalf("got %v, %v", got, err)
	}
	if asked.GetProjectId() != "p-1" || asked.GetAiRunId() != "run-1" {
		t.Errorf("asked %v", asked)
	}
}

func TestAnalyzeFailure_ReportsAFailedRunByItsCode(t *testing.T) {
	client := newTestClient(t, &mockServer{start: inProgress(), getRun: func(*aiv1.GetAiRunRequest) (*aiv1.AiRun, error) {
		return &aiv1.AiRun{Status: &commonv1.ResourceStatus{
			Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, Reason: "ResourceExhausted", Message: "ai: usage limit reached",
		}}, nil
	}})

	_, err := client.AnalyzeFailure(context.Background(), "p-1", "e-1", ai.BuildTarget("b-1"))

	if status.Code(err) != codes.ResourceExhausted || status.Convert(err).Message() != "ai: usage limit reached" {
		t.Fatalf("err = %v", err)
	}
}
