package config

import (
	"context"

	"github.com/lon9/minerva/pkg/caller"

	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029/0030) for
// config-admin: OnProjectServiceEnabled, called by Project Service's
// EnableService, and DescribeCatalog, returning PermissionSpecs.
//
// OnProjectDeleted and OnEnvironmentDeleted are not implemented
// (handles_project_deletion stays false): ConfigRevisions and Secrets live in the
// Environment's Namespace, which Application Service's deletion hooks remove.
type ServiceOperatorServer struct {
	serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler
	granter svcoperator.ServiceGroupRoleGranter
}

var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = (*ServiceOperatorServer)(nil)

// NewServiceOperatorServer wires a ServiceOperatorServer. A nil granter is
// allowed: every OnProjectServiceEnabled call then fails explicitly rather
// than the listener not existing, so a misconfigured instance stays
// diagnosable instead of making Project Service see a connection error.
func NewServiceOperatorServer(granter svcoperator.ServiceGroupRoleGranter) *ServiceOperatorServer {
	return &ServiceOperatorServer{granter: granter}
}

// OnProjectServiceEnabled self-grants this service's own principal
// "project.environments.reader" on the project. The grantee is resolved by IAM
// from the caller's token, never from a request field. Idempotent: an
// AlreadyExists from IAM counts as success.
func (s *ServiceOperatorServer) OnProjectServiceEnabled(ctx context.Context, req *serviceoperatorv1.OnProjectServiceEnabledRequest) (*serviceoperatorv1.OnProjectServiceEnabledResponse, error) {
	if err := svcoperator.OnProjectServiceEnabled(ctx, caller.RequestHeaders(ctx), s.granter, "config", req.GetProjectId(), svcoperator.EnvironmentReaderRole); err != nil {
		return nil, err
	}
	return &serviceoperatorv1.OnProjectServiceEnabledResponse{}, nil
}

// DescribeCatalog returns PermissionSpecs and the lifecycle declaration. Only
// IAM (as a trusted system service) or an Operator may call it.
func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, nil, lifecycleSpec)
}

// lifecycleSpec is this service's ADR-0075 lifecycle declaration. Config is a
// workload feature, opt-in per project (ADR-0076); it feeds Applications' Releases
// (ADR-0078), so it depends on Application, and needs IAM.
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description:    "Per-Environment configuration",
	GrantableRoles: []string{svcoperator.EnvironmentReaderRole},
	Enablement:     serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
	DependsOn: []*serviceoperatorv1.ServiceDependency{
		{ServiceName: "iam", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
		{ServiceName: "application", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
		{ServiceName: "database", Kind: serviceoperatorv1.ServiceDependency_KIND_SOFT},
		{ServiceName: "kv", Kind: serviceoperatorv1.ServiceDependency_KIND_SOFT},
		{ServiceName: "secret", Kind: serviceoperatorv1.ServiceDependency_KIND_SOFT},
	},
}
