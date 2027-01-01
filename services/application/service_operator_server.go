package application

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
)

// ServiceOperatorServer implements ServiceOperatorService (ADR-0029/0030) for
// application-admin: OnProjectServiceEnabled, called by Project Service's
// EnableService, and DescribeCatalog, returning PermissionSpecs.
//
// OnEnvironmentDeleted removes the Environment CRD (ADR-0068). OnProjectDeleted
// removes every Environment of the project (ADR-0074), which takes their
// Namespaces and workloads with them.
type ServiceOperatorServer struct {
	serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler
	granter        svcoperator.ServiceGroupRoleGranter
	deleter        environmentDeleter
	projectDeleter projectEnvironmentDeleter
	unlinker       githubInstallationUnlinker
	taskPurger     svcoperator.TaskPurger
}

// githubInstallationUnlinker removes a Project's GitHub App links, which live
// outside every Environment and so outlive them.
type githubInstallationUnlinker interface {
	UnlinkProject(ctx context.Context, projectID string) error
}

// WithGitHubInstallationUnlinker makes OnProjectDeleted also unlink the
// Project's GitHub installations once its Environments are gone, so the
// installation can be linked to another Project.
func WithGitHubInstallationUnlinker(u githubInstallationUnlinker) ServiceOperatorOption {
	return func(s *ServiceOperatorServer) { s.unlinker = u }
}

// environmentDeleter is the subset of *EnvironmentDeleter the server needs.
type environmentDeleter interface {
	DeleteEnvironment(ctx context.Context, projectID, environmentID string) error
}

// projectEnvironmentDeleter is the subset of *ProjectEnvironmentDeleter the
// server needs. remaining is how many Environments it found, still terminating
// or just asked to delete.
type projectEnvironmentDeleter interface {
	DeleteProjectEnvironments(ctx context.Context, projectID string) (remaining int, err error)
}

// ServiceOperatorOption configures optional ServiceOperatorServer collaborators.
type ServiceOperatorOption func(*ServiceOperatorServer)

// WithEnvironmentDeleter enables OnEnvironmentDeleted. Without it the RPC
// fails explicitly with FAILED_PRECONDITION rather than reporting success.
func WithEnvironmentDeleter(d environmentDeleter) ServiceOperatorOption {
	return func(s *ServiceOperatorServer) { s.deleter = d }
}

// WithProjectDeleter enables OnProjectDeleted. Without it the RPC fails
// explicitly with FAILED_PRECONDITION rather than reporting success.
func WithProjectDeleter(d projectEnvironmentDeleter) ServiceOperatorOption {
	return func(s *ServiceOperatorServer) { s.projectDeleter = d }
}

// WithTaskPurger enables OnTaskClosed, which deletes the Volumes a closed Task owns (ADR-0157).
// Without it the RPC fails explicitly rather than reporting a cleanup that did not happen.
func WithTaskPurger(p svcoperator.TaskPurger) ServiceOperatorOption {
	return func(s *ServiceOperatorServer) { s.taskPurger = p }
}

var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = (*ServiceOperatorServer)(nil)

// NewServiceOperatorServer wires a ServiceOperatorServer. A nil granter is
// allowed: every OnProjectServiceEnabled call then fails explicitly rather
// than the listener not existing, so a misconfigured instance stays
// diagnosable instead of making Project Service see a connection error.
func NewServiceOperatorServer(granter svcoperator.ServiceGroupRoleGranter, opts ...ServiceOperatorOption) *ServiceOperatorServer {
	s := &ServiceOperatorServer{granter: granter}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// OnProjectServiceEnabled self-grants this service's own principal
// "project.environments.reader" on the project. The grantee is resolved by IAM
// from the caller's token, never from a request field. Idempotent: an
// AlreadyExists from IAM counts as success.
func (s *ServiceOperatorServer) OnProjectServiceEnabled(ctx context.Context, req *serviceoperatorv1.OnProjectServiceEnabledRequest) (*serviceoperatorv1.OnProjectServiceEnabledResponse, error) {
	if err := svcoperator.OnProjectServiceEnabled(ctx, caller.RequestHeaders(ctx), s.granter, "application", req.GetProjectId(), svcoperator.EnvironmentReaderRole); err != nil {
		return nil, err
	}
	return &serviceoperatorv1.OnProjectServiceEnabledResponse{}, nil
}

// OnEnvironmentDeleted deletes the Environment CRD named by the request, which
// makes the Orchestrator delete the Namespace (ADR-0068). Idempotent, so Project
// Service can retry a failed DeleteEnvironment.
func (s *ServiceOperatorServer) OnEnvironmentDeleted(ctx context.Context, req *serviceoperatorv1.OnEnvironmentDeletedRequest) (*serviceoperatorv1.OnEnvironmentDeletedResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.deleter == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "application: environment deletion is not configured (no Kubernetes client)")
	}
	if req.GetClusterId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "application: on environment deleted: cluster_id must not be empty")
	}
	// Project Service says where the Environment is: this service holds no role to look it up
	// for a Project that never enabled Application (IMP-08), and asking every cluster would
	// fail the delete whenever an unrelated one is down.
	err = s.deleter.DeleteEnvironment(kubeclient.WithCluster(ctx, req.GetClusterId()), req.GetProjectId(), req.GetEnvironmentId())
	switch {
	case err == nil:
		return &serviceoperatorv1.OnEnvironmentDeletedResponse{}, nil
	case errors.Is(err, ErrInvalidArgument):
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrEnvironmentProjectMismatch), errors.Is(err, ErrEnvironmentHasProtectedDatabase), errors.Is(err, ErrEnvironmentHasProtectedVolume):
		return nil, connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	default:
		return nil, connecterr.Internal(ctx, nil, "application", err)
	}
}

// OnProjectDeleted deletes every Environment of the project, which makes the
// Orchestrator delete their Namespaces (ADR-0074). Idempotent: DONE once none
// remain, IN_PROGRESS while Namespaces are still going, and FAILED (not an RPC
// error) when a delete fails, so Project Service's cascade driver records the
// reason and retries.
func (s *ServiceOperatorServer) OnProjectDeleted(ctx context.Context, req *serviceoperatorv1.OnProjectDeletedRequest) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.projectDeleter == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "application: project deletion is not configured (no Kubernetes client)")
	}
	if req.GetProjectId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "application: on project deleted: project_id must not be empty")
	}
	if req.GetClusterId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "application: on project deleted: cluster_id must not be empty")
	}
	// Everything the Project runs is on its cluster; asking the others would hold the deletion
	// whenever one of them is down.
	remaining, err := s.projectDeleter.DeleteProjectEnvironments(kubeclient.WithCluster(ctx, req.GetClusterId()), req.GetProjectId())
	if err != nil {
		return &serviceoperatorv1.OnProjectDeletedResponse{
			Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED, Reason: err.Error(),
		}, nil
	}
	status := serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE
	if remaining > 0 {
		status = serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS
	} else if s.unlinker != nil {
		// The Environments (and their credentials) are gone, so nothing uses the links.
		if err := s.unlinker.UnlinkProject(ctx, req.GetProjectId()); err != nil {
			return &serviceoperatorv1.OnProjectDeletedResponse{
				Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED, Reason: err.Error(),
			}, nil
		}
	}
	return &serviceoperatorv1.OnProjectDeletedResponse{Status: status}, nil
}

// DescribeCatalog returns PermissionSpecs, the predefined roles and the lifecycle declaration. Only
// IAM (as a trusted system service) or an Operator may call it.
func (s *ServiceOperatorServer) DescribeCatalog(ctx context.Context, req *serviceoperatorv1.DescribeCatalogRequest) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return svcoperator.DescribeCatalog(ctx, PermissionSpecs, PredefinedRoleSpecs, lifecycleSpec)
}

// lifecycleSpec is this service's ADR-0075 lifecycle declaration. Application
// is a workload feature, opt-in per project (ADR-0076), and needs IAM. It
// deletes the project's Environments on Project deletion, and must do so before
// registry and storage: build-controller's finalizers delete registry tags while
// the Namespaces go (soft dependencies only order the deletion stages).
var lifecycleSpec = &serviceoperatorv1.ServiceLifecycleSpec{
	Description:    "Run applications in Environments",
	GrantableRoles: []string{svcoperator.EnvironmentReaderRole},
	Enablement:     serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
	DependsOn: []*serviceoperatorv1.ServiceDependency{
		{ServiceName: "iam", Kind: serviceoperatorv1.ServiceDependency_KIND_HARD},
		{ServiceName: "registry", Kind: serviceoperatorv1.ServiceDependency_KIND_SOFT},
		{ServiceName: "storage", Kind: serviceoperatorv1.ServiceDependency_KIND_SOFT},
	},
	HandlesProjectDeletion: true,
}

// OnTaskClosed deletes what a closed Task owns: its Volumes (ADR-0157, ADR-0176 decision 4). The
// Task's Environments are already gone by now, with the Volumes in them.
func (s *ServiceOperatorServer) OnTaskClosed(ctx context.Context, req *serviceoperatorv1.OnTaskClosedRequest) (*serviceoperatorv1.OnTaskClosedResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.taskPurger == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "application: task cleanup is not configured (no Kubernetes client)")
	}
	if req.GetClusterId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "application: on task closed: cluster_id must not be empty")
	}
	return svcoperator.OnTaskClosed(kubeclient.WithCluster(ctx, req.GetClusterId()), caller.RequestHeaders(ctx), req, s.taskPurger)
}
