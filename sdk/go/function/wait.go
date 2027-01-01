package function

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/sdk/go/internal/poll"
	"github.com/lon9/minerva/sdk/go/status"
)

// WaitFunctionVersion waits for the FunctionVersion that DeployFunction's Build
// (buildID) produces: it polls every interval (a default when not positive)
// until that version exists and is settled (AVAILABLE, FAILED or STOPPED, such
// as superseded; ADR-0136), and returns it. The version appears only after the
// Build succeeds, so wait for the Build first; a failed Build never produces
// one and this would wait until ctx ends. A FAILED version is returned without
// an error. It stops with ctx's error if ctx ends first.
func (c *Client) WaitFunctionVersion(ctx context.Context, projectID, environmentID, functionID, buildID string, interval time.Duration) (*functionv1.FunctionVersion, error) {
	return poll.Until(ctx, interval,
		func(ctx context.Context) (*functionv1.FunctionVersion, error) {
			for v, err := range c.ListFunctionVersions(ctx, projectID, environmentID, functionID) {
				if err != nil {
					return nil, contextErr(ctx, err)
				}
				if v.GetBuildId() == buildID {
					return v, nil
				}
			}
			return nil, nil
		},
		func(v *functionv1.FunctionVersion) bool { return v != nil && status.Settled(v.GetStatus()) })
}

// contextErr reports an RPC that ended because the wait's deadline passed or
// it was canceled as the context's error. The server can answer
// DEADLINE_EXCEEDED just before the client's own context fires, and callers
// test the result with errors.Is(err, context.DeadlineExceeded).
func contextErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch grpcstatus.Code(err) {
	case codes.DeadlineExceeded:
		return fmt.Errorf("%w: %w", context.DeadlineExceeded, err)
	case codes.Canceled:
		return fmt.Errorf("%w: %w", context.Canceled, err)
	}
	return err
}
