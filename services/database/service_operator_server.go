package database

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029/0030) for database-admin:
// OnProjectServiceEnabled, called by Project Service's EnableService, DescribeCatalog, returning
// PermissionSpecs and the lifecycle declaration, OnProjectDeleted (ADR-0074) and
// OnEnvironmentDeleted (ADR-0068).
//
// Database Service holds no per-project state of its own, but it must find each Environment's
// workload cluster (ADR-0097), which it reads from Project Service as its own principal;
// enabling it for a project therefore self-grants "project.environments.reader".
type ServiceOperatorServer struct {
	serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler
	granter        svcoperator.ServiceGroupRoleGranter
	projectDeleter projectDatabaseDeleter
	envDeleter     environmentDatabaseDeleter
}

// environmentDatabaseDeleter is the subset of *Service the server needs for OnEnvironmentDeleted.
type environmentDatabaseDeleter interface {
	DeleteEnvironmentDatabases(ctx context.Context, projectID, environmentID string) error
}

// projectDatabaseDeleter is the subset of *ProjectDatabaseDeleter the server needs. remaining is
// how many Databases it found, still terminating or just asked to delete.
type projectDatabaseDeleter interface {
	DeleteProjectDatabases(ctx context.Context, projectID string) (remaining int, err error)
}

// ServiceOperatorOption configures optional ServiceOperatorServer collaborators.
type ServiceOperatorOption func(*ServiceOperatorServer)

// WithProjectDeleter enables OnProjectDeleted. Without it the RPC fails explicitly with
// FAILED_PRECONDITION rather than reporting success: a Project would otherwise be deleted with
// its Databases still running.
func WithProjectDeleter(d projectDatabaseDeleter) ServiceOperatorOption {
	return func(s *ServiceOperatorServer) { s.projectDeleter = d }
}

// WithEnvironmentDeleter enables OnEnvironmentDeleted. Without it the RPC fails explicitly with
// FAILED_PRECONDITION rather than reporting success: an Environment would otherwise be deleted
// with its Databases' quota, backups and protection unsettled.
func WithEnvironmentDeleter(d environmentDatabaseDeleter) ServiceOperatorOption {
	return func(s *ServiceOperatorServer) { s.envDeleter = d }
}

var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = (*ServiceOperatorServer)(nil)

// NewServiceOperatorServer wires a ServiceOperatorServer. A nil granter is allowed: every
// OnProjectServiceEnabled call then fails explicitly rather than the listener not existing, so a
// misconfigured instance stays diagnosable instead of making Project Service see a connection
// error.
func NewServiceOperatorServer(granter svcoperator.ServiceGroupRoleGranter, opts ...ServiceOperatorOption) *ServiceOperatorServer {
	s := &ServiceOperatorServer{granter: granter}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// OnProjectServiceEnabled self-grants this service's own principal "project.environments.reader"
// on the project. The grantee is resolved by IAM from the caller's token, never from a request
// field. Only a trusted system service (Project Service) may call it.
func (s *ServiceOperatorServer) OnProjectServiceEnabled(ctx context.Context, req *serviceoperatorv1.OnProjectServiceEnabledRequest) (*serviceoperatorv1.OnProjectServiceEnabledResponse, error) {
	if err := svcoperator.OnProjectServiceEnabled(ctx, caller.RequestHeaders(ctx), s.granter, "database", req.GetProjectId(), svcoperator.EnvironmentReaderRole); err != nil {
		return nil, err
	}
	return &serviceoperatorv1.OnProjectServiceEnabledResponse{}, nil
}

// OnProjectDeleted deletes every Database of the project, whatever its deletion protection, so
// the Orchestrator removes their CloudNativePG Clusters and volumes (ADR-0074). Idempotent: DONE
// once none remain, IN_PROGRESS while Databases are still going, and FAILED (not an RPC error)
// when a delete fails, so Project Service's cascade driver records the reason and retries. The
// quota is released by Project Service itself.
func (s *ServiceOperatorServer) OnProjectDeleted(ctx context.Context, req *serviceoperatorv1.OnProjectDeletedRequest) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.projectDeleter == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "database: project deletion is not configured (no Kubernetes client)")
	}
	if req.GetProjectId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "database: on project deleted: project_id must not be empty")
	}
	if req.GetClusterId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "database: on project deleted: cluster_id must not be empty")
	}
	remaining, err := s.projectDeleter.DeleteProjectDatabases(kubeclient.WithCluster(ctx, req.GetClusterId()), req.GetProjectId())
	return svcoperator.ProjectDeletedResponse(remaining, err), nil
}

// OnEnvironmentDeleted settles the Databases of an Environment that Project Service is deleting
// (ADR-0068): it refuses while one has deletion protection, and otherwise deletes them, returns
// their quota units and schedules their backups for removal. Project Service calls this before
// Application's hook removes the Environment CRD and Namespace. Idempotent.
func (s *ServiceOperatorServer) OnEnvironmentDeleted(ctx context.Context, req *serviceoperatorv1.OnEnvironmentDeletedRequest) (*serviceoperatorv1.OnEnvironmentDeletedResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.envDeleter == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "database: environment deletion is not configured (no Kubernetes client)")
	}
	err = s.envDeleter.DeleteEnvironmentDatabases(ctx, req.GetProjectId(), req.GetEnvironmentId())
	switch {
	case err == nil:
		return &serviceoperatorv1.OnEnvironmentDeletedResponse{}, nil
	case errors.Is(err, ErrInvalidArgument):
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrEnvironmentHasProtectedDatabase), errors.Is(err, envensure.ErrProjectMismatch):
		return nil, connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	default:
		return nil, connecterr.Internal(ctx, nil, "database", err)
	}
}

// DescribeCatalog returns PermissionSpecs and the lifecycle declaration. Only IAM (as a trusted
// system service) or an Operator may call it.
func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, nil, lifecycleSpec)
}

// lifecycleSpec is this service's ADR-0075 lifecycle declaration. Database is a workload
// feature, opt-in per project (ADR-0076), and needs IAM. It deletes the project's Databases on
// Project deletion. Application will depend on it once Config's database_ref exists (Phase 3);
// that dependency is declared on Application's side.
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description:    "Run managed PostgreSQL databases",
	GrantableRoles: []string{svcoperator.EnvironmentReaderRole},
	Enablement:     serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
	DependsOn: []*serviceoperatorv1.ServiceDependency{
		{ServiceName: "iam", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
		{ServiceName: "application", Kind: serviceoperatorv1.ServiceDependency_KIND_CLEANUP},
	},
	HandlesProjectDeletion: true,
}
