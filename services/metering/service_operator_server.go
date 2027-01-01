package metering

import (
	"context"

	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029) for metering-admin:
// DescribeCatalog returns PermissionSpecs and the lifecycle declaration, guarded by the caller's
// platform status claims (only IAM as a trusted system service, or an Operator).
//
// Metering holds no per-project resource, so it does not implement OnProjectServiceEnabled (no
// self-grant is needed). It does not implement OnProjectDeleted either: usage is kept after a
// Project is deleted because it is the basis of billing (design 7章), and
// UnimplementedServiceOperatorServiceHandler answers both with CodeUnimplemented.
type ServiceOperatorServer struct {
	serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler
}

var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = (*ServiceOperatorServer)(nil)

// NewServiceOperatorServer wires a ServiceOperatorServer.
func NewServiceOperatorServer() *ServiceOperatorServer { return &ServiceOperatorServer{} }

// DescribeCatalog returns PermissionSpecs and the lifecycle declaration.
func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, nil, lifecycleSpec)
}

// lifecycleSpec is this service's ADR-0075 lifecycle declaration. Usage is visible to every
// Project from the start, so it is always on (ADR-0076) and needs IAM for authorization.
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description: "Usage metering of compute, build and storage",
	Enablement:  serviceoperatorv1.Enablement_ENABLEMENT_ALWAYS_ON,
	DependsOn: []*serviceoperatorv1.ServiceDependency{
		{ServiceName: "iam", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
	},
	HandlesProjectDeletion: false,
}
