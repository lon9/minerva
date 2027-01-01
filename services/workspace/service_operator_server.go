package workspace

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// deleter is the subset of *Service the cleanup hooks need.
type deleter interface {
	DeleteProjectWorkspaces(ctx context.Context, projectID string) (int, error)
	DeleteEnvironmentWorkspaces(ctx context.Context, projectID, environmentID string) error
}

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029/0030) for workspace-admin.
// The service reads each Environment's workload cluster from Project Service as its own principal
// (ADR-0097), so enabling it for a project self-grants "project.environments.reader".
type ServiceOperatorServer struct {
	serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler
	granter svcoperator.ServiceGroupRoleGranter
	deleter deleter
}

var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = (*ServiceOperatorServer)(nil)

// NewServiceOperatorServer wires a ServiceOperatorServer. A nil deleter leaves the cleanup
// hooks answering FAILED_PRECONDITION.
func NewServiceOperatorServer(granter svcoperator.ServiceGroupRoleGranter, d deleter) *ServiceOperatorServer {
	return &ServiceOperatorServer{granter: granter, deleter: d}
}

// OnProjectServiceEnabled self-grants this service's own principal "project.environments.reader".
func (s *ServiceOperatorServer) OnProjectServiceEnabled(ctx context.Context, req *serviceoperatorv1.OnProjectServiceEnabledRequest) (*serviceoperatorv1.OnProjectServiceEnabledResponse, error) {
	if err := svcoperator.OnProjectServiceEnabled(ctx, caller.RequestHeaders(ctx), s.granter, "workspace", req.GetProjectId(), svcoperator.EnvironmentReaderRole); err != nil {
		return nil, err
	}
	return &serviceoperatorv1.OnProjectServiceEnabledResponse{}, nil
}

// OnProjectDeleted deletes every workspace of the project (ADR-0074). Idempotent: DONE once none
// remain, IN_PROGRESS while some are still going, FAILED (not an RPC error) when a delete fails.
func (s *ServiceOperatorServer) OnProjectDeleted(ctx context.Context, req *serviceoperatorv1.OnProjectDeletedRequest) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	if err := s.requireSystemService(caller.RequestHeaders(ctx)); err != nil {
		return nil, err
	}
	if req.GetProjectId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "workspace: on project deleted: project_id must not be empty")
	}
	if req.GetClusterId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "workspace: on project deleted: cluster_id must not be empty")
	}
	remaining, err := s.deleter.DeleteProjectWorkspaces(kubeclient.WithCluster(ctx, req.GetClusterId()), req.GetProjectId())
	return svcoperator.ProjectDeletedResponse(remaining, err), nil
}

// OnEnvironmentDeleted deletes the workspaces of an Environment being deleted (ADR-0068).
func (s *ServiceOperatorServer) OnEnvironmentDeleted(ctx context.Context, req *serviceoperatorv1.OnEnvironmentDeletedRequest) (*serviceoperatorv1.OnEnvironmentDeletedResponse, error) {
	if err := s.requireSystemService(caller.RequestHeaders(ctx)); err != nil {
		return nil, err
	}
	err := s.deleter.DeleteEnvironmentWorkspaces(ctx, req.GetProjectId(), req.GetEnvironmentId())
	switch {
	case err == nil:
		return &serviceoperatorv1.OnEnvironmentDeletedResponse{}, nil
	case errors.Is(err, ErrInvalidArgument):
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, envensure.ErrProjectMismatch):
		return nil, connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	default:
		return nil, connecterr.Internal(ctx, nil, "workspace", err)
	}
}

func (s *ServiceOperatorServer) requireSystemService(header caller.Headers) error {
	c, err := caller.FromHeaders(header)
	if err != nil {
		return err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return err
	}
	if s.deleter == nil {
		return connect.NewError(connect.CodeFailedPrecondition, "workspace: cleanup is not configured (no Kubernetes client)")
	}
	return nil
}

// DescribeCatalog returns the permissions, roles and lifecycle declaration.
func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, PredefinedRoleSpecs, lifecycleSpec)
}

// lifecycleSpec is this service's ADR-0075 lifecycle declaration: opt-in per project (ADR-0076).
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description:    "Run commands in isolated workspaces",
	GrantableRoles: []string{svcoperator.EnvironmentReaderRole},
	Enablement:     serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
	DependsOn: []*serviceoperatorv1.ServiceDependency{
		{ServiceName: "iam", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
		{ServiceName: "application", Kind: serviceoperatorv1.ServiceDependency_KIND_CLEANUP},
	},
	HandlesProjectDeletion: true,
}
