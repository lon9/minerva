package storage

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029/0030) for
// storage-admin: OnProjectServiceEnabled, called by Project Service's
// EnableService, and DescribeCatalog, returning PermissionSpecs and the
// predefined roles.
//
// Storage holds no per-project state until a bucket is created (the storage
// Namespace is made lazily), so enabling it has nothing to prepare.
// OnProjectDeleted purges every Bucket of the project (ADR-0075 Decision 3).
type ServiceOperatorServer struct {
	serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler
	purger ProjectBucketPurger
}

// ProjectBucketPurger deletes all of a project's Buckets and reports how many
// still exist afterwards. *Service implements it.
type ProjectBucketPurger interface {
	PurgeProjectBuckets(ctx context.Context, projectID string) (remaining int, err error)
	svcoperator.TaskPurger
}

var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = (*ServiceOperatorServer)(nil)

// NewServiceOperatorServer wires a ServiceOperatorServer.
func NewServiceOperatorServer(purger ProjectBucketPurger) *ServiceOperatorServer {
	return &ServiceOperatorServer{purger: purger}
}

// OnProjectDeleted purges the project's Buckets. It is idempotent: DONE once
// none remain, IN_PROGRESS while storage-controller is still removing their
// SeaweedFS buckets, and FAILED (not an RPC error) when the purge itself
// fails, so Project Service's cascade driver records the reason and retries.
func (s *ServiceOperatorServer) OnProjectDeleted(ctx context.Context, req *serviceoperatorv1.OnProjectDeletedRequest) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if req.GetProjectId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "storage: on project deleted: project_id must not be empty")
	}
	remaining, err := s.purger.PurgeProjectBuckets(ctx, req.GetProjectId())
	return svcoperator.ProjectDeletedResponse(remaining, err), nil
}

// OnTaskClosed deletes what a closed Task owns (ADR-0157).
func (s *ServiceOperatorServer) OnTaskClosed(ctx context.Context, req *serviceoperatorv1.OnTaskClosedRequest) (*serviceoperatorv1.OnTaskClosedResponse, error) {
	return svcoperator.OnTaskClosed(ctx, caller.RequestHeaders(ctx), req, s.purger)
}

// OnProjectServiceEnabled acknowledges the enablement of Storage Service for a
// project. Only a trusted system service (Project Service) may call it.
func (s *ServiceOperatorServer) OnProjectServiceEnabled(ctx context.Context, req *serviceoperatorv1.OnProjectServiceEnabledRequest) (*serviceoperatorv1.OnProjectServiceEnabledResponse, error) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if req.GetProjectId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "storage: on project service enabled: project_id must not be empty")
	}
	return &serviceoperatorv1.OnProjectServiceEnabledResponse{}, nil
}

// DescribeCatalog returns PermissionSpecs, the predefined roles and the
// lifecycle declaration. Only IAM (as a trusted system service) or an Operator
// may call it.
func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, PredefinedRoleSpecs, lifecycleSpec)
}

// lifecycleSpec is this service's ADR-0075 lifecycle declaration. Storage is a
// workload feature, opt-in per project (ADR-0076), with no dependencies, and
// cleans up on Project deletion.
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description:            "Object storage buckets",
	Enablement:             serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
	HandlesProjectDeletion: true,
}
