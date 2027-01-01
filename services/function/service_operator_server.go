package function

import (
	"context"

	"github.com/lon9/minerva/pkg/caller"

	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/services/pubsub"
)

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029/0030) for
// function-admin: OnProjectServiceEnabled, called by Project Service's
// EnableService, and DescribeCatalog, returning PermissionSpecs and the
// predefined roles.
//
// Function Service holds no per-project state of its own, but it must find each
// Environment's workload cluster (ADR-0097), which it reads from Project Service
// as its own principal; enabling it for a project therefore self-grants
// "project.environments.reader". Project deletion needs no handler: Application's
// OnProjectDeleted removes the Environments, and the Namespaces take the
// Functions with them; the quota is released by Project Service itself. Function
// declares Application as a CLEANUP dependency so that call is made even for a
// Project that never enabled Application.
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
// "project.environments.reader" and "pubsub.subscriber" on the project (the
// latter is for function-trigger-dispatcher, a member of the same service group;
// ADR-0110). The grantee is resolved by IAM
// from the caller's token, never from a request field. Only a trusted system
// service (Project Service) may call it.
func (s *ServiceOperatorServer) OnProjectServiceEnabled(ctx context.Context, req *serviceoperatorv1.OnProjectServiceEnabledRequest) (*serviceoperatorv1.OnProjectServiceEnabledResponse, error) {
	if err := svcoperator.OnProjectServiceEnabled(ctx, caller.RequestHeaders(ctx), s.granter, "function", req.GetProjectId(), svcoperator.EnvironmentReaderRole, pubsub.SubscriberRoleName); err != nil {
		return nil, err
	}
	return &serviceoperatorv1.OnProjectServiceEnabledResponse{}, nil
}

// DescribeCatalog returns PermissionSpecs, the predefined roles and the
// lifecycle declaration. Only IAM (as a trusted system service) or an Operator
// may call it.
func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, PredefinedRoleSpecs, lifecycleSpec)
}

// lifecycleSpec is this service's ADR-0075 lifecycle declaration. Function is a
// workload feature, opt-in per project (ADR-0076), and needs IAM plus PubSub:
// OnProjectServiceEnabled self-grants PubSub's subscriber role, which IAM only
// knows once PubSub is registered. Build is a soft dependency (source-based
// Functions build via Build; image-only Functions do not need it), so it only
// orders the deletion stages.
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description:    "Run functions on HTTP and event triggers",
	GrantableRoles: []string{svcoperator.EnvironmentReaderRole, pubsub.SubscriberRoleName},
	Enablement:     serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
	DependsOn: []*serviceoperatorv1.ServiceDependency{
		{ServiceName: "iam", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
		{ServiceName: "pubsub", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
		{ServiceName: "build", Kind: serviceoperatorv1.ServiceDependency_KIND_SOFT},
		{ServiceName: "application", Kind: serviceoperatorv1.ServiceDependency_KIND_CLEANUP},
	},
}
