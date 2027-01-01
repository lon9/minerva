package build

import (
	"context"

	"github.com/lon9/minerva/pkg/caller"

	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// grantedRoles are the predefined roles Build Service self-grants to its service
// group on a project (ADR-0098): the registry roles for pushing an image
// (ADR-0069/0073) and for removing a deleted Build's tag (ADR-0083), and the
// Environment reader that finds an Environment's workload cluster (ADR-0097). They
// are also what DescribeCatalog declares grantable.
var grantedRoles = []string{
	"registry.repositories.publisher",
	"registry.repositories.tagCleaner",
	svcoperator.EnvironmentReaderRole,
}

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029/0030) for
// build-admin: OnProjectServiceEnabled, called by Project Service's
// EnableService, and DescribeCatalog, returning PermissionSpecs.
//
// Build Service is one trusted ServiceAccount shared by build-admin and
// build-controller, so the publisher role granted here to build-admin's caller
// identity is the one build-controller's registry token request is checked
// against. OnProjectDeleted and OnEnvironmentDeleted are not implemented yet
// (handles_project_deletion stays false).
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

// OnProjectServiceEnabled grants this service's group grantedRoles on the project.
// The grantee is resolved by IAM from the caller's token, never from a request
// field. Each grant is independent and idempotent (AlreadyExists counts as
// success): a project enabled before a role existed has only the older bindings and
// must still get the others. Only a trusted system service (Project Service) may
// call it.
func (s *ServiceOperatorServer) OnProjectServiceEnabled(ctx context.Context, req *serviceoperatorv1.OnProjectServiceEnabledRequest) (*serviceoperatorv1.OnProjectServiceEnabledResponse, error) {
	if err := svcoperator.OnProjectServiceEnabled(ctx, caller.RequestHeaders(ctx), s.granter, "build", req.GetProjectId(), grantedRoles...); err != nil {
		return nil, err
	}
	return &serviceoperatorv1.OnProjectServiceEnabledResponse{}, nil
}

// DescribeCatalog returns PermissionSpecs and the lifecycle declaration. Only
// IAM (as a trusted system service) or an Operator may call it.
func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, nil, lifecycleSpec)
}

// lifecycleSpec is this service's ADR-0075 lifecycle declaration. Build is a
// workload feature, opt-in per project (ADR-0076), and needs IAM plus
// Registry: OnProjectServiceEnabled self-grants Registry's publisher and
// tagCleaner roles, which IAM only knows once Registry is registered.
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description:    "Build container images from source",
	GrantableRoles: grantedRoles,
	Enablement:     serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
	DependsOn: []*serviceoperatorv1.ServiceDependency{
		{ServiceName: "iam", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
		{ServiceName: "registry", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
		{ServiceName: "application", Kind: serviceoperatorv1.ServiceDependency_KIND_CLEANUP},
	},
}
