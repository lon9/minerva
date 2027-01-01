package manifest

import (
	"context"
	"log/slog"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029/0075) for
// manifest-admin. Enabling the service prepares nothing; deleting a Project
// removes its templates. A Project that disabled the service is not told of its
// deletion, as with every opt-in service.
type ServiceOperatorServer struct {
	serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler
	templates TemplateStore
}

var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = (*ServiceOperatorServer)(nil)

// NewServiceOperatorServer wires a ServiceOperatorServer.
func NewServiceOperatorServer(templates TemplateStore) *ServiceOperatorServer {
	return &ServiceOperatorServer{templates: templates}
}

// OnProjectDeleted removes every template of the Project. It is idempotent; a
// failure is reported as FAILED so Project Service retries it.
func (s *ServiceOperatorServer) OnProjectDeleted(ctx context.Context, req *serviceoperatorv1.OnProjectDeletedRequest) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if err := validID("project_id", req.GetProjectId()); err != nil {
		return nil, err
	}
	if err := s.templates.DeleteProject(ctx, req.GetProjectId()); err != nil {
		slog.ErrorContext(ctx, "manifest: templates of a deleted project", "project_id", req.GetProjectId(), "error", err)
		return &serviceoperatorv1.OnProjectDeletedResponse{
			Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED, Reason: "the templates could not be removed",
		}, nil
	}
	return &serviceoperatorv1.OnProjectDeletedResponse{Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE}, nil
}

// OnProjectServiceEnabled acknowledges the enablement.
func (s *ServiceOperatorServer) OnProjectServiceEnabled(ctx context.Context, req *serviceoperatorv1.OnProjectServiceEnabledRequest) (*serviceoperatorv1.OnProjectServiceEnabledResponse, error) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	return &serviceoperatorv1.OnProjectServiceEnabledResponse{}, nil
}

// DescribeCatalog returns the permissions and the lifecycle declaration.
func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, _ *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, nil, lifecycleSpec)
}

// lifecycleSpec: on for every Project, because enabling it would prepare nothing
// and grant nothing a caller lacks (ADR-0076, ADR-0179). Needs IAM for the
// permission check.
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description: "Apply declarative manifests from the Web Console and MCP clients",
	Enablement:  serviceoperatorv1.Enablement_ENABLEMENT_ALWAYS_ON,
	DependsOn: []*serviceoperatorv1.ServiceDependency{
		{ServiceName: "iam", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
	},
	HandlesProjectDeletion: true,
}
