package function

import (
	"context"
	"errors"
	"log/slog"

	"connectrpc.com/connect/v2"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/kubeclient"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/proto/paas/function/v1/functionv1connect"
)

// functionGetter is the subset of *Service PlatformServer needs.
type functionGetter interface {
	GetFunction(ctx context.Context, projectID, environmentID, functionID string) (*paasv1beta1.Function, error)
}

// PlatformServer implements FunctionPlatformService: internal-only RPCs for
// other platform services, served on function-admin's internal listener and
// guarded by the trusted_system_service claim alone. It answers only "does this
// Function belong to this Project", never returns the Function, so a trusted
// caller learns no more than it already had to know.
type PlatformServer struct {
	functions functionGetter
	logger    *slog.Logger
}

var _ functionv1connect.FunctionPlatformServiceHandler = (*PlatformServer)(nil)

func NewPlatformServer(functions functionGetter) *PlatformServer {
	return &PlatformServer{functions: functions, logger: slog.Default()}
}

// VerifyFunctionOwnership succeeds only when functionID exists in environmentID
// and that environment belongs to projectID, and reports the cluster that
// Project lives on. IAM uses it before binding a workload identity subject to a
// ServiceAccount, so one Project's admin cannot bind another Project's Function
// (ADR-0063).
func (s *PlatformServer) VerifyFunctionOwnership(ctx context.Context, req *functionv1.VerifyFunctionOwnershipRequest) (*functionv1.VerifyFunctionOwnershipResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	_, err = s.functions.GetFunction(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetFunctionId())
	switch {
	case err == nil:
		// The request's cluster routing already resolved the Project's cluster
		// to reach the Function, so this does not call Project Service again.
		clusterID, cerr := kubeclient.ClusterFromContext(ctx)
		if cerr != nil {
			s.logger.ErrorContext(ctx, "function: resolve cluster for ownership check failed", "error", cerr)
			return nil, connect.NewError(connect.CodeInternal, "function: internal error")
		}
		return &functionv1.VerifyFunctionOwnershipResponse{ClusterId: clusterID}, nil
	case errors.Is(err, ErrFunctionNotFound), errors.Is(err, envensure.ErrEnvironmentNotFound):
		return nil, connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvalidArgument):
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	default:
		s.logger.ErrorContext(ctx, "function: verify ownership failed", "error", err)
		return nil, connect.NewError(connect.CodeInternal, "function: internal error")
	}
}
