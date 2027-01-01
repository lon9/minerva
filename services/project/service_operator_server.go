package project

import (
	"context"

	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029) for
// Project Service's own catalog: DescribeCatalog returns PermissionSpecs,
// guarded by the caller's platform status claims (ADR-0049): only IAM itself
// - calling as a trusted system service via InitializeServiceCatalog - or a
// human Operator may call this. No IAM lookup is involved.
// Project Service is never itself "enabled" per-project (it is the service
// that manages enablement for others, ADR-0030), so it does not implement
// OnProjectServiceEnabled - UnimplementedServiceOperatorServiceHandler
// answers that one with CodeUnimplemented.
type ServiceOperatorServer struct {
	serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler
}

// NewServiceOperatorServer wires a ServiceOperatorServer.
func NewServiceOperatorServer() *ServiceOperatorServer {
	return &ServiceOperatorServer{}
}

var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = (*ServiceOperatorServer)(nil)

func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, PredefinedRoleSpecs, lifecycleSpec)
}

// lifecycleSpec is this service's ADR-0075 lifecycle declaration, returned by
// DescribeCatalog.
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description: "Projects and Environments",
	Enablement:  serviceoperatorv1.Enablement_ENABLEMENT_ALWAYS_ON,
	DependsOn: []*serviceoperatorv1.ServiceDependency{
		{ServiceName: "iam", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
	},
	HandlesProjectDeletion: false,
}
