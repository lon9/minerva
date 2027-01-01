package pubsub

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// ProjectPurger removes everything a deleted Project owns in PubSub: its
// Topics, Subscriptions and NATS Account. *Service implements it.
type ProjectPurger interface {
	// PurgeProject is idempotent and returns how many resources are still being
	// removed; zero means the Project is fully gone.
	PurgeProject(ctx context.Context, projectID string) (remaining int, err error)
	svcoperator.TaskPurger
}

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029/0075) for
// pubsub-admin: DescribeCatalog returns the PermissionSpecs and lifecycle,
// OnProjectServiceEnabled has nothing to prepare (the Account is created with
// the first Topic), and OnProjectDeleted purges the Project.
type ServiceOperatorServer struct {
	serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler
	purger ProjectPurger
}

var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = (*ServiceOperatorServer)(nil)

// NewServiceOperatorServer wires a ServiceOperatorServer.
func NewServiceOperatorServer(purger ProjectPurger) *ServiceOperatorServer {
	return &ServiceOperatorServer{purger: purger}
}

// OnProjectDeleted is idempotent: DONE once nothing remains, IN_PROGRESS while
// resources are still being removed, and FAILED (not an RPC error) when the
// purge fails, so Project Service's cascade driver records the reason and retries.
func (s *ServiceOperatorServer) OnProjectDeleted(ctx context.Context, req *serviceoperatorv1.OnProjectDeletedRequest) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if req.GetProjectId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "pubsub: on project deleted: project_id must not be empty")
	}
	remaining, err := s.purger.PurgeProject(ctx, req.GetProjectId())
	return svcoperator.ProjectDeletedResponse(remaining, err), nil
}

// OnTaskClosed deletes what a closed Task owns (ADR-0157).
func (s *ServiceOperatorServer) OnTaskClosed(ctx context.Context, req *serviceoperatorv1.OnTaskClosedRequest) (*serviceoperatorv1.OnTaskClosedResponse, error) {
	return svcoperator.OnTaskClosed(ctx, caller.RequestHeaders(ctx), req, s.purger)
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
		return nil, connect.NewError(connect.CodeInvalidArgument, "pubsub: on project service enabled: project_id must not be empty")
	}
	return &serviceoperatorv1.OnProjectServiceEnabledResponse{}, nil
}

// DescribeCatalog returns PermissionSpecs and the lifecycle declaration. Only
// IAM (as a trusted system service) or an Operator may call it.
func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, PredefinedRoleSpecs, lifecycleSpec)
}

// lifecycleSpec is this service's ADR-0075 lifecycle declaration: opt-in per
// project (ADR-0076), no dependency on another service, and cleans up on
// Project deletion.
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description:            "Topics and subscriptions for event delivery",
	Enablement:             serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
	HandlesProjectDeletion: true,
}
