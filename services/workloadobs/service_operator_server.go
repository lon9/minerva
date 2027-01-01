package workloadobs

import (
	"context"

	"github.com/lon9/minerva/pkg/caller"

	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029/0030) for
// workloadobs-admin: OnProjectServiceEnabled, called by Project Service's
// EnableService, and DescribeCatalog, returning PermissionSpecs.
//
// The service holds no per-project state, but it must confirm an Environment
// belongs to the request's Project and find its workload cluster (ADR-0097),
// which it reads from Project Service as its own principal; enabling it for a
// project therefore self-grants "project.environments.reader". OnProjectDeleted
// is deliberately not implemented: logs expire on their own after the 7-day
// retention and IAM refuses every read of a deleted Project (decided
// 2026-10-03), so handles_project_deletion stays false.
type ServiceOperatorServer struct {
	serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler
	granter svcoperator.ServiceGroupRoleGranter
}

var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = (*ServiceOperatorServer)(nil)

// NewServiceOperatorServer wires a ServiceOperatorServer. A nil granter is
// allowed: every OnProjectServiceEnabled call then fails explicitly.
func NewServiceOperatorServer(granter svcoperator.ServiceGroupRoleGranter) *ServiceOperatorServer {
	return &ServiceOperatorServer{granter: granter}
}

// OnProjectServiceEnabled self-grants this service's own principal
// "project.environments.reader" on the project. Only a trusted system service
// (Project Service) may call it.
func (s *ServiceOperatorServer) OnProjectServiceEnabled(ctx context.Context, req *serviceoperatorv1.OnProjectServiceEnabledRequest) (*serviceoperatorv1.OnProjectServiceEnabledResponse, error) {
	if err := svcoperator.OnProjectServiceEnabled(ctx, caller.RequestHeaders(ctx), s.granter, "workloadobs", req.GetProjectId(), svcoperator.EnvironmentReaderRole); err != nil {
		return nil, err
	}
	return &serviceoperatorv1.OnProjectServiceEnabledResponse{}, nil
}

// DescribeCatalog returns PermissionSpecs and the lifecycle declaration. Only
// IAM (as a trusted system service) or an Operator may call it.
func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, nil, lifecycleSpec)
}

// lifecycleSpec is this service's ADR-0075 lifecycle declaration. Workload
// Observability is opt-in per project (ADR-0076) and declares no dependency
// (decided 2026-10-03): a workload that does not exist just yields no data, so
// it need not require Application Service to be enabled.
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description:    "Workload logs and metrics",
	GrantableRoles: []string{svcoperator.EnvironmentReaderRole},
	Enablement:     serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
}
