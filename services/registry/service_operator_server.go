package registry

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029/0030/0075)
// for registry-admin: DescribeCatalog returns PermissionSpecs, the predefined
// roles and the lifecycle declaration, and OnProjectServiceEnabled acknowledges
// Project Service's EnableService.
//
// The registry holds no per-project state (zot is the source of truth, design
// 6章), so enabling it prepares nothing. OnProjectDeleted purges every
// repository of the project (ADR-0075 Decision 3).
type ServiceOperatorServer struct {
	serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler
	purger  ProjectRepositoryPurger
	granter RoleGranter
}

// RoleGranter grants the puller role on a Project to two grantees: the
// Project's own Project agent (ADR-0132) and registry-admin's service group,
// whose members are the per-cluster pull-through cache sync service accounts
// (ADR-0151). *iamv1.IamPlatformAdminServiceClient implements it.
type RoleGranter interface {
	svcoperator.ProjectAgentRoleGranter
	svcoperator.ServiceGroupRoleGranter
}

// ProjectRepositoryPurger deletes all of a project's repositories and reports
// how many still hold tags afterwards. *ProjectPurger implements it.
type ProjectRepositoryPurger interface {
	PurgeProject(ctx context.Context, projectID string) (remaining int, err error)
}

var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = (*ServiceOperatorServer)(nil)

// NewServiceOperatorServer wires a ServiceOperatorServer.
//
// granter binds the puller role to the Project's own Project agent when the
// service is enabled (ADR-0132); nil makes OnProjectServiceEnabled fail
// explicitly rather than enable a Project whose Pods could never pull.
func NewServiceOperatorServer(purger ProjectRepositoryPurger, granter RoleGranter) *ServiceOperatorServer {
	return &ServiceOperatorServer{purger: purger, granter: granter}
}

// OnProjectDeleted purges the project's repositories. It is idempotent: DONE once
// no repository holds a tag, IN_PROGRESS while some still do, and FAILED (not an
// RPC error) when the purge itself fails, so Project Service's cascade driver
// records the reason and retries. zot's own garbage collection of the freed
// blobs is not awaited.
func (s *ServiceOperatorServer) OnProjectDeleted(ctx context.Context, req *serviceoperatorv1.OnProjectDeletedRequest) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if req.GetProjectId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "registry: on project deleted: project_id must not be empty")
	}
	remaining, err := s.purger.PurgeProject(ctx, req.GetProjectId())
	return svcoperator.ProjectDeletedResponse(remaining, err), nil
}

// OnProjectServiceEnabled grants the read-only puller role to the Project's own
// Project agent, so the kubelet can pull the Project's images (ADR-0132), and to
// registry-admin's service group, so the per-cluster pull-through cache can sync
// them (ADR-0151). The registry holds no other per-project state. Idempotent. Only a trusted system
// service (Project Service) may call it.
func (s *ServiceOperatorServer) OnProjectServiceEnabled(ctx context.Context, req *serviceoperatorv1.OnProjectServiceEnabledRequest) (*serviceoperatorv1.OnProjectServiceEnabledResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if req.GetProjectId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "registry: on project service enabled: project_id must not be empty")
	}
	// A nil granter must stay a true nil interface for the helpers to fail explicitly.
	var agents svcoperator.ProjectAgentRoleGranter
	var group svcoperator.ServiceGroupRoleGranter
	if s.granter != nil {
		agents, group = s.granter, s.granter
	}
	if err := svcoperator.GrantRolesToProjectAgent(ctx, agents, "registry", req.GetProjectId(), PullerRoleName); err != nil {
		return nil, err
	}
	if err := svcoperator.GrantRolesToServiceGroup(ctx, group, "registry", req.GetProjectId(), PullerRoleName); err != nil {
		return nil, err
	}
	return &serviceoperatorv1.OnProjectServiceEnabledResponse{}, nil
}

// DescribeCatalog returns the catalog declaration. Only IAM (as a trusted
// system service) or an Operator may call it.
func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, PredefinedRoleSpecs, lifecycleSpec)
}

// lifecycleSpec is the ADR-0075 declaration: a workload feature, opt-in per
// project (ADR-0076), with no dependencies, and purges its repositories on
// Project deletion. It declares the puller role grantable so IAM lets it bind
// that role to a Project's own Project agent when enabled (ADR-0132).
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description:            "Container image registry",
	Enablement:             serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
	HandlesProjectDeletion: true,
	GrantableRoles:         []string{PullerRoleName},
}
