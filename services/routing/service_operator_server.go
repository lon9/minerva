package routing

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// ProjectPurger releases every custom domain of a deleted project. *Service
// implements it.
type ProjectPurger interface {
	PurgeProject(ctx context.Context, projectID string) (remaining int, err error)
	svcoperator.TaskPurger
}

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029/0075) for
// routing-admin: DescribeCatalog returns the PermissionSpecs and lifecycle,
// OnTaskClosed deletes what a closed Task owns (ADR-0157).
func (s *ServiceOperatorServer) OnTaskClosed(ctx context.Context, req *serviceoperatorv1.OnTaskClosedRequest) (*serviceoperatorv1.OnTaskClosedResponse, error) {
	return svcoperator.OnTaskClosed(ctx, caller.RequestHeaders(ctx), req, s.purger)
}

// OnProjectServiceEnabled self-grants the Project reader role (domains are
// created on demand), and OnProjectDeleted releases the project's domains.
type ServiceOperatorServer struct {
	serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler
	granter svcoperator.ServiceGroupRoleGranter
	purger  ProjectPurger
}

var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = (*ServiceOperatorServer)(nil)

// NewServiceOperatorServer wires a ServiceOperatorServer. A nil granter is
// allowed: every OnProjectServiceEnabled call then fails explicitly.
func NewServiceOperatorServer(granter svcoperator.ServiceGroupRoleGranter, purger ProjectPurger) *ServiceOperatorServer {
	return &ServiceOperatorServer{granter: granter, purger: purger}
}

// OnProjectDeleted is idempotent: DONE once no domain remains, IN_PROGRESS while
// some are still being released, and FAILED (not an RPC error) when the purge
// fails, so Project Service's cascade driver records the reason and retries.
func (s *ServiceOperatorServer) OnProjectDeleted(ctx context.Context, req *serviceoperatorv1.OnProjectDeletedRequest) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if req.GetProjectId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "routing: on project deleted: project_id must not be empty")
	}
	remaining, err := s.purger.PurgeProject(ctx, req.GetProjectId())
	return svcoperator.ProjectDeletedResponse(remaining, err), nil
}

// OnProjectServiceEnabled self-grants this service's own principal
// "project.projects.reader" on the project (the grantee is resolved by IAM from
// the caller's token). Only a trusted system service (Project Service) may call it.
func (s *ServiceOperatorServer) OnProjectServiceEnabled(ctx context.Context, req *serviceoperatorv1.OnProjectServiceEnabledRequest) (*serviceoperatorv1.OnProjectServiceEnabledResponse, error) {
	if err := svcoperator.OnProjectServiceEnabled(ctx, caller.RequestHeaders(ctx), s.granter, "routing", req.GetProjectId(), svcoperator.ProjectReaderRole); err != nil {
		return nil, err
	}
	return &serviceoperatorv1.OnProjectServiceEnabledResponse{}, nil
}

// DescribeCatalog returns PermissionSpecs and the lifecycle declaration. Only
// IAM (as a trusted system service) or an Operator may call it.
func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, nil, lifecycleSpec)
}

// lifecycleSpec is this service's ADR-0075 lifecycle declaration: opt-in per
// project (ADR-0076), depends on IAM and Application, and cleans up on Project
// deletion. Function is a soft dependency: a custom domain may target a Function
// (ADR-0112), so Routing's claims must go before the Function does.
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description:            "Routes and custom domains for Applications and Functions",
	GrantableRoles:         []string{svcoperator.ProjectReaderRole},
	Enablement:             serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
	HandlesProjectDeletion: true,
	DependsOn: []*serviceoperatorv1.ServiceDependency{
		{ServiceName: "iam", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
		{ServiceName: "application", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
		{ServiceName: "function", Kind: serviceoperatorv1.ServiceDependency_KIND_SOFT},
	},
}
