package secret

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029/0075) for
// secret-admin. Enabling the service prepares nothing.
type ServiceOperatorServer struct {
	serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler
	service *Service
}

var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = (*ServiceOperatorServer)(nil)

// NewServiceOperatorServer wires a ServiceOperatorServer.
func NewServiceOperatorServer(service *Service) *ServiceOperatorServer {
	return &ServiceOperatorServer{service: service}
}

// systemProject admits only a trusted system service and returns the project id.
func systemProject(ctx context.Context, projectID string) error {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return err
	}
	if projectID == "" {
		return connect.NewError(connect.CodeInvalidArgument, "secret: project_id must not be empty")
	}
	return nil
}

// OnProjectDeleted removes every secret of the Project, with no grace period
// (ADR-0153 Decision 9). It is idempotent; a failure is reported as FAILED (not
// an RPC error) so Project Service records the reason and retries.
func (s *ServiceOperatorServer) OnProjectDeleted(ctx context.Context, req *serviceoperatorv1.OnProjectDeletedRequest) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	if err := systemProject(ctx, req.GetProjectId()); err != nil {
		return nil, err
	}
	if err := s.service.DeleteProject(ctx, req.GetProjectId()); err != nil {
		return &serviceoperatorv1.OnProjectDeletedResponse{
			Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED, Reason: err.Error(),
		}, nil
	}
	return &serviceoperatorv1.OnProjectDeletedResponse{Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE}, nil
}

// OnTaskClosed deletes what a closed Task owns (ADR-0157).
func (s *ServiceOperatorServer) OnTaskClosed(ctx context.Context, req *serviceoperatorv1.OnTaskClosedRequest) (*serviceoperatorv1.OnTaskClosedResponse, error) {
	return svcoperator.OnTaskClosed(ctx, caller.RequestHeaders(ctx), req, s.service)
}

// OnProjectServiceEnabled acknowledges the enablement.
func (s *ServiceOperatorServer) OnProjectServiceEnabled(ctx context.Context, req *serviceoperatorv1.OnProjectServiceEnabledRequest) (*serviceoperatorv1.OnProjectServiceEnabledResponse, error) {
	if err := systemProject(ctx, req.GetProjectId()); err != nil {
		return nil, err
	}
	return &serviceoperatorv1.OnProjectServiceEnabledResponse{}, nil
}

// DescribeCatalog returns the permissions, the secret.accessor role and the
// lifecycle declaration.
func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, PredefinedRoleSpecs, lifecycleSpec)
}

// lifecycleSpec is this service's ADR-0075 lifecycle declaration: opt-in per
// project, needs IAM, and deletes the Project's secrets on Project deletion.
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description: "Store secrets and let workloads read them at run time",
	Enablement:  serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
	DependsOn: []*serviceoperatorv1.ServiceDependency{
		{ServiceName: "iam", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
	},
	HandlesProjectDeletion: true,
}
