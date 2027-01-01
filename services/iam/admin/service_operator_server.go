package admin

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// projectDataDeleter is the subset of *ProjectDeletionService
// ServiceOperatorServer needs.
type projectDataDeleter interface {
	DeleteProjectData(ctx context.Context, projectID string) error
}

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029/0075) for
// IAM itself, so IAM joins the service registry and the Project deletion
// cascade through the same generic path as every other service: an Operator
// registers "iam" and runs InitializeServiceCatalog, which calls DescribeCatalog
// here and stores the lifecycle below. IAM never gets OnProjectServiceEnabled
// (it is ALWAYS_ON), so UnimplementedServiceOperatorServiceHandler answers
// that one with CodeUnimplemented.
type ServiceOperatorServer struct {
	serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler
	deleter projectDataDeleter
}

var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = (*ServiceOperatorServer)(nil)

func NewServiceOperatorServer(deleter projectDataDeleter) *ServiceOperatorServer {
	return &ServiceOperatorServer{deleter: deleter}
}

// iamLifecycleSpec is IAM's ADR-0075 lifecycle declaration. IAM depends on no
// service - every other service HARD-depends on IAM (authorization), which
// makes IAM the graph's sink and so the last stage of the deletion cascade.
var iamLifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description:            "Identity, roles and access control",
	Enablement:             serviceoperatorv1.Enablement_ENABLEMENT_ALWAYS_ON,
	HandlesProjectDeletion: true,
}

// DescribeCatalog returns PermissionSpecs, PredefinedRoleSpecs and the
// lifecycle. Guarded like every other service's: IAM's own
// InitializeServiceCatalog (as a trusted system service) or an Operator.
func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, PredefinedRoleSpecs, iamLifecycleSpec)
}

// OnProjectDeleted removes everything IAM holds for the project (ADR-0074
// addendum (a)). Only a trusted system service (Project Service's cascade
// driver) may call it - an Operator's manual retry goes through Project
// Service's RetryProjectDeletionTask, never straight here.
//
// A failed deletion is answered as STATUS_FAILED with the reason rather than
// an RPC error: the driver records the reason on the task and retries with
// backoff, and the Operator Console shows it.
func (s *ServiceOperatorServer) OnProjectDeleted(ctx context.Context, req *serviceoperatorv1.OnProjectDeletedRequest) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	projectID := req.GetProjectId()
	if projectID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "iam: on project deleted: project_id must not be empty")
	}
	if err := s.deleter.DeleteProjectData(ctx, projectID); err != nil {
		return &serviceoperatorv1.OnProjectDeletedResponse{
			Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED,
			Reason: err.Error(),
		}, nil
	}
	return &serviceoperatorv1.OnProjectDeletedResponse{Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE}, nil
}
