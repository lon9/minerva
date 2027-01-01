package ai

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/sdk/go/internal/poll"
	resourcestatus "github.com/lon9/minerva/sdk/go/status"
)

// wait reads a started analysis or design until it finishes. A failed run is
// returned as a gRPC status error carrying the code and message of the failure;
// ctx bounds the wait, and the run goes on if it ends first.
func (c *Client) wait(ctx context.Context, projectID string, run *aiv1.AiRun) (*aiv1.AiRun, error) {
	done := func(r *aiv1.AiRun) bool { return resourcestatus.Settled(r.GetStatus()) }
	if !done(run) {
		id := run.GetAiRunId()
		var err error
		run, err = poll.Until(ctx, poll.DefaultInterval, func(ctx context.Context) (*aiv1.AiRun, error) {
			return c.svc.GetAiRun(ctx, &aiv1.GetAiRunRequest{ProjectId: projectID, AiRunId: id})
		}, done)
		if err != nil {
			return nil, err
		}
	}
	if resourcestatus.Failed(run.GetStatus()) || run.GetResult() == nil {
		return nil, status.Error(codeOf(run.GetStatus().GetReason()), run.GetStatus().GetMessage())
	}
	return run, nil
}

// codeOf is the gRPC code a failed run's reason names, Unknown for a reason
// that is not a code.
func codeOf(reason string) codes.Code {
	for code := codes.Canceled; code <= codes.Unauthenticated; code++ {
		if code.String() == reason {
			return code
		}
	}
	return codes.Unknown
}
