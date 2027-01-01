package application

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/kubeclient"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// jobGetter is the subset of *JobService VerifyJobOwnership needs.
type jobGetter interface {
	GetJob(ctx context.Context, projectID, environmentID, jobID string) (*paasv1beta1.Job, error)
}

// VerifyJobOwnership succeeds only when jobID exists in environmentID and that
// environment belongs to projectID, and reports the cluster that Project lives
// on. IAM uses it before binding a workload identity subject to a
// ServiceAccount, so one Project's admin cannot bind another Project's Job
// (ADR-0063, ADR-0085). It is read-only and does not use the caller's identity,
// so an Operator may call it too, like VerifyApplicationOwnership (ADR-0127).
func (s *PlatformServer) VerifyJobOwnership(ctx context.Context, req *applicationv1.VerifyJobOwnershipRequest) (*applicationv1.VerifyJobOwnershipResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireOperatorOrTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.jobs == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "application: job ownership is not configured")
	}
	_, err = s.jobs.GetJob(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetJobId())
	switch {
	case err == nil:
		// The request's cluster routing already resolved the Project's cluster
		// to reach the Job, so this does not call Project Service again.
		clusterID, cerr := kubeclient.ClusterFromContext(ctx)
		if cerr != nil {
			s.logger.ErrorContext(ctx, "application: resolve cluster for job ownership check failed", "error", cerr)
			return nil, connect.NewError(connect.CodeInternal, "application: internal error")
		}
		return &applicationv1.VerifyJobOwnershipResponse{ClusterId: clusterID}, nil
	case errors.Is(err, ErrJobNotFound), errors.Is(err, envensure.ErrEnvironmentNotFound):
		return nil, connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvalidArgument):
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	default:
		s.logger.ErrorContext(ctx, "application: verify job ownership failed", "error", err)
		return nil, connect.NewError(connect.CodeInternal, "application: internal error")
	}
}
