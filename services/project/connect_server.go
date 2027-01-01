package project

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/svcgraph"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/permcheck"
	"github.com/lon9/minerva/pkg/platformevents"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/project/v1/projectv1connect"
)

// projectService is the subset of *Service the Connect handler needs for
// Project RPCs.
type projectService interface {
	CreateProject(ctx context.Context, name, createdBy, organizationID string) (projectrepo.Project, error)
	GetProject(ctx context.Context, id string) (projectrepo.Project, error)
	ListProjects(ctx context.Context, callerID, organizationID string, pageSize int, pageToken string) ([]projectrepo.Project, string, error)
	DeleteProject(ctx context.Context, id string) error
	UndeleteProject(ctx context.Context, id string) (projectrepo.Project, error)
	UpdateProject(ctx context.Context, id, name, tag string) (projectrepo.Project, error)
}

// environmentService is the subset of *EnvironmentService the Connect
// handler needs for Environment RPCs.
type environmentService interface {
	CreateEnvironment(ctx context.Context, projectID, name string, labels map[string]string) (projectrepo.Environment, error)
	CreateOwnedEnvironment(ctx context.Context, projectID, taskID, name string, labels map[string]string) (projectrepo.Environment, error)
	ListEnvironments(ctx context.Context, projectID, name string) ([]projectrepo.Environment, error)
	GetEnvironment(ctx context.Context, id string) (projectrepo.Environment, error)
	UpdateEnvironment(ctx context.Context, id, name string, labels map[string]string, ifUpdatedAt time.Time) (projectrepo.Environment, error)
	DeleteEnvironment(ctx context.Context, id string) error
}

// serviceEnablementService is the subset of *ServiceEnablementService the
// Connect handler needs for the EnableService/DisableService/
// ListEnabledServices RPCs (ADR-0030).
type serviceEnablementService interface {
	EnableService(ctx context.Context, projectID, serviceName, enabledBy string) (projectrepo.ServiceEnablement, error)
	DisableService(ctx context.Context, projectID, serviceName string) error
	ListEnabledServices(ctx context.Context, projectID string) ([]projectrepo.ServiceEnablement, error)
	ListAvailableServices(ctx context.Context) ([]AvailableService, []string, error)
}

// permissionChecker is the subset of *pkg/authz.Client (dialed against the
// local Node Agent, falling back to IAM Authz directly - design doc 6.6)
// Project Service needs to enforce that a caller may act on a given Project
// (docs/todo/project-service-implementation-todo.md's "known gap": GetProject/
// DeleteProject/CreateEnvironment/ListEnvironments/DeleteEnvironment called
// no CheckPermission at all). Mirrors services/iam/admin's identically-named
// interface exactly - kept as its own copy rather than an imported shared
// type so this package never needs to know pkg/authz.Client's Close/
// embedding details, only this one call.
type permissionChecker interface {
	CheckPermission(ctx context.Context, in *iamv1.CheckPermissionRequest, opts ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error)
}

// Server implements projectv1connect.ProjectServiceHandler by translating
// proto requests/responses to/from *Service/*EnvironmentService
// (single-process design - project-service-design.md 2章, unlike IAM's
// Admin/Authz split).
//
// Its RPCs are split across sibling files by concern, mirroring
// services/iam/admin's Server/PlatformServer split: connect_project.go
// (Project CRUD), connect_environment.go (Environment CRUD), and
// connect_service_enablement.go (EnableService/DisableService/
// ListEnabledServices). This file holds only the struct itself, its
// constructor, and the caller-authorization/error-mapping helpers shared
// across every one of those files.
type Server struct {
	projects     projectService
	environments environmentService
	enablements  serviceEnablementService
	// tasks is nil unless WithTasks is applied (ADR-0157).
	tasks         taskService
	authz         permissionChecker
	audit         auditlog.Recorder
	notifications platformevents.Recorder
	// environmentStatus is nil unless WithEnvironmentStatus is applied.
	environmentStatus EnvironmentStatusReader
	// suspender is nil unless WithEnvironmentSuspend is applied (DES-20).
	suspender EnvironmentSuspender
	logger    *slog.Logger
}

// Server must implement the full generated Connect handler interface -
// this compile-time assertion catches a missing/mismatched RPC method
// immediately rather than only at wiring time in cmd/project-admin.
var _ projectv1connect.ProjectServiceHandler = (*Server)(nil)

// NewServer wires a Server from *Service, *EnvironmentService,
// *ServiceEnablementService, and a permissionChecker (typically constructed
// by cmd/project-admin).
func NewServer(projects projectService, environments environmentService, enablements serviceEnablementService, authz permissionChecker, opts ...ServerOption) *Server {
	s := &Server{projects: projects, environments: environments, enablements: enablements, authz: authz, audit: auditlog.Discard, notifications: platformevents.Discard, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// callerPrincipalID resolves the caller's identity from Traefik's
// ForwardAuth response headers (design doc 3章) - never from a request
// field, so a caller can't create a Project on behalf of a different User.
func callerPrincipalID(ctx context.Context) (string, error) {
	return caller.PrincipalIDFromContext(ctx)
}

// requirePermission resolves req's caller principal and denies unless that
// principal holds permissionKey within projectID
// (docs/todo/project-service-implementation-todo.md's "known gap": Project
// Service's own RPCs called no CheckPermission at all). Per design doc 6.6
// (mirrored from services/iam/admin.requirePermission), any CheckPermission
// error - an unreachable Node Agent/IAM Authz included - is treated as a
// deny (fail-closed), never as "allowed". Its detail is logged via s.logger,
// never returned to the caller.
func (s *Server) requirePermission(ctx context.Context, projectID, permissionKey string) error {
	return permcheck.Require(ctx, s.logger, s.authz, "project", projectID, permissionKey)
}

// requireName refuses an empty or whitespace-only name for the rename RPCs.
func requireName(name string) error {
	if strings.TrimSpace(name) == "" {
		return connect.NewError(connect.CodeInvalidArgument, "name must not be empty")
	}
	return nil
}

// connectError maps this package's domain errors to Connect status codes.
// Any error not recognized here is logged and returned as a generic
// CodeInternal, so internal detail never reaches the client.
func (s *Server) connectError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	var unregistered *svcgraph.UnregisteredDependencyError
	var dependents *DependentServicesError
	switch {
	case errors.As(err, &unregistered), errors.As(err, &dependents), errors.Is(err, svcgraph.ErrCycle):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, projectrepo.ErrInvalidState):
		return connecterr.WithReason(connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err), connecterr.ReasonStateConflict)
	case errors.Is(err, projectrepo.ErrTaskNotOpen):
		return connecterr.WithReason(connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err), connecterr.ReasonStateConflict)
	case errors.Is(err, ErrInvalidTask), errors.Is(err, etag.ErrRequired):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrInternalProject), errors.Is(err, ErrEnvironmentDeletionRefused):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrEnvironmentCleanupUnavailable):
		// The chain under the sentinel names internal addresses, so only the sentinel is shown.
		s.logger.WarnContext(ctx, "project: environment cleanup unreachable", "error", err)
		return connecterr.WithReason(connect.NewError(connect.CodeUnavailable, ErrEnvironmentCleanupUnavailable.Error()).WithCause(err), connecterr.ReasonUnavailable)
	case errors.Is(err, projectrepo.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, projectrepo.ErrNameTaken), errors.Is(err, projectrepo.ErrAlreadyEnabled):
		return connect.NewError(connect.CodeAlreadyExists, err.Error()).WithCause(err)
	case errors.Is(err, fieldmask.ErrInvalidMask):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, etag.ErrMismatch):
		return connect.NewError(connect.CodeAborted, err.Error()).WithCause(err)
	case errors.Is(err, ErrNotOrganizationMember):
		return connect.NewError(connect.CodePermissionDenied, err.Error()).WithCause(err)
	case errors.Is(err, projectrepo.ErrNoClusterCapacity):
		return connect.NewError(connect.CodeResourceExhausted, err.Error()).WithCause(err)
	default:
		return connecterr.Internal(ctx, s.logger, "project", err)
	}
}
