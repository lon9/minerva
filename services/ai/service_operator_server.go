package ai

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// ProjectPurger removes the credential a deleted Project owns (its sealed API
// key, and by cascade its daily usage).
type ProjectPurger interface {
	// PurgeProject is idempotent: a Project with no credential is not an error.
	PurgeProject(ctx context.Context, projectID string) error
}

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029/0075) for
// ai-admin: DescribeCatalog returns the PermissionSpecs and lifecycle,
// OnProjectServiceEnabled has nothing to prepare, and OnProjectDeleted removes
// the Project's credential.
type ServiceOperatorServer struct {
	serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler
	purger ProjectPurger
}

var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = (*ServiceOperatorServer)(nil)

// NewServiceOperatorServer wires a ServiceOperatorServer.
func NewServiceOperatorServer(purger ProjectPurger) *ServiceOperatorServer {
	return &ServiceOperatorServer{purger: purger}
}

// OnProjectDeleted is idempotent: DONE once the credential is gone, and FAILED
// (not an RPC error) when the purge fails, so Project Service's cascade driver
// records the reason and retries.
func (s *ServiceOperatorServer) OnProjectDeleted(ctx context.Context, req *serviceoperatorv1.OnProjectDeletedRequest) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if req.GetProjectId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "ai: on project deleted: project_id must not be empty")
	}
	if err := s.purger.PurgeProject(ctx, req.GetProjectId()); err != nil {
		return &serviceoperatorv1.OnProjectDeletedResponse{
			Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED, Reason: err.Error(),
		}, nil
	}
	return &serviceoperatorv1.OnProjectDeletedResponse{Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE}, nil
}

// OnProjectServiceEnabled acknowledges the enablement. Only a trusted system
// service (Project Service) may call it.
func (s *ServiceOperatorServer) OnProjectServiceEnabled(ctx context.Context, req *serviceoperatorv1.OnProjectServiceEnabledRequest) (*serviceoperatorv1.OnProjectServiceEnabledResponse, error) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if req.GetProjectId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "ai: on project service enabled: project_id must not be empty")
	}
	return &serviceoperatorv1.OnProjectServiceEnabledResponse{}, nil
}

// DescribeCatalog returns PermissionSpecs and the lifecycle declaration. Only
// IAM (as a trusted system service) or an Operator may call it.
func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, nil, lifecycleSpec)
}

// lifecycleSpec is this service's ADR-0075 lifecycle declaration: opt-in per
// project (ADR-0076), needs IAM, and deletes the Project's credential on
// Project deletion.
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description: "Analyze failures and answer questions with your own LLM API key",
	Enablement:  serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
	DependsOn: []*serviceoperatorv1.ServiceDependency{
		{ServiceName: "iam", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
	},
	HandlesProjectDeletion: true,
}
