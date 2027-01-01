package admin

import (
	"context"
	"errors"
	"log/slog"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/permcheck"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/iam/v1/iamv1connect"
	"github.com/lon9/minerva/services/iam/workloadidentity"
)

// userService is the subset of *UserService the Connect handler needs.
type userService interface {
	GetUser(ctx context.Context, id string) (repo.User, error)
	ListUsersByIDs(ctx context.Context, ids []string) ([]repo.User, error)
}

// serviceAccountService is the subset of *ServiceAccountService the Connect
// handler needs.
type serviceAccountService interface {
	Create(ctx context.Context, projectID, name string) (repo.ServiceAccount, string, string, error)
	CreateWithoutCredentials(ctx context.Context, projectID, name string, labels map[string]string) (repo.ServiceAccount, error)
	Get(ctx context.Context, id string) (repo.ServiceAccount, error)
	List(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.ServiceAccount, string, error)
	Delete(ctx context.Context, id string) error
	RotateKey(ctx context.Context, id string) (clientID, newSecret string, err error)
}

// groupService is the subset of *GroupService the Connect handler needs.
type groupService interface {
	Create(ctx context.Context, projectID, name string) (repo.Group, error)
	Get(ctx context.Context, id string) (repo.Group, error)
	List(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.Group, string, error)
	Delete(ctx context.Context, id string) error
}

// groupMembershipService is the subset of *GroupMembershipService the
// Connect handler needs.
type groupMembershipService interface {
	AddMember(ctx context.Context, groupID string, member rbac.Principal) error
	RemoveMember(ctx context.Context, groupID string, member rbac.Principal) error
	ListMembers(ctx context.Context, groupID string, pageSize int, pageToken string) ([]rbac.Principal, string, error)
}

// roleService is the subset of *CustomRoleService the Connect handler needs.
type roleService interface {
	Create(ctx context.Context, projectID, name string, permissionKeys []string, labels map[string]string) (repo.Role, error)
	Get(ctx context.Context, id string) (repo.Role, error)
	List(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.Role, string, error)
	Update(ctx context.Context, id, name string, permissionKeys []string, tag string) (repo.Role, error)
	Delete(ctx context.Context, id string) error
}

// roleBindingService is the subset of *RoleBindingService the Connect
// handler needs.
type roleBindingService interface {
	Create(ctx context.Context, binding rbac.RoleBinding) (string, error)
	Get(ctx context.Context, id string) (repo.RoleBinding, error)
	Delete(ctx context.Context, id string) error
	List(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.RoleBinding, string, error)
	// ListByPrincipal returns the bindings that give principal a role in the
	// Project: what AddGroupMember checks the caller already holds.
	ListByPrincipal(ctx context.Context, projectID string, principal rbac.Principal) ([]rbac.RoleBinding, error)
}

// accessRequestService is the subset of *AccessRequestService the Connect
// handler needs. Create moved to PlatformServer's platformAccessRequests
// interface (ADR-0023) - IamAdminService.Server no longer calls it.
type accessRequestService interface {
	Get(ctx context.Context, id string) (repo.ProjectAccessRequest, error)
	List(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.ProjectAccessRequest, string, error)
	Approve(ctx context.Context, id, deciderID string) (repo.ProjectAccessRequest, error)
	Reject(ctx context.Context, id, deciderID string) (repo.ProjectAccessRequest, error)
}

// permissionChecker is the subset of *pkg/authz.Client (dialed against the
// local Node Agent, falling back to IAM Authz directly - design doc 6.6)
// IAM Admin needs to enforce that a caller may perform a given write within
// a project (docs/todo/iam-implementation-todo.md "IAM Admin自身のRPCに認可
// チェックが一つも存在しない"). It is exactly IamAuthzServiceClient's
// CheckPermission method, kept as its own interface here so Server never
// needs to know pkg/authz.Client's Close/embedding details, only these
// calls. ListEffectivePermissions serves the delegation checks and
// ListServiceAccountPermissions.
type permissionChecker interface {
	CheckPermission(ctx context.Context, in *iamv1.CheckPermissionRequest, opts ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error)
	ListEffectivePermissions(ctx context.Context, in *iamv1.ListEffectivePermissionsRequest, opts ...grpc.CallOption) (*iamv1.ListEffectivePermissionsResponse, error)
}

// Server implements iamv1connect.IamAdminServiceHandler (ADR-0014, Phase 9
// task 2) by translating proto requests/responses to/from the already
// domain-typed *Service methods Phase 5 built. It never accepts a
// caller-supplied principal for GetCurrentUser - that RPC resolves the
// caller's own identity from Traefik's ForwardAuth headers instead, so a
// browser client can never ask to view a different principal's user record
// (web-console-design.md 9章).
type Server struct {
	users           userService
	serviceAccounts serviceAccountService
	groups          groupService
	groupMembers    groupMembershipService
	roles           roleService
	roleBindings    roleBindingService
	permissions     permissionCatalogReader
	accessRequests  accessRequestService
	authz           permissionChecker
	// orgMembers scopes ListUsers to an Organization's members; nil leaves
	// ListUsers Unimplemented rather than unscoped (WithOrganizationMembers).
	orgMembers organizationMembers
	// mcpClients is nil unless WithMCPClients is given.
	mcpClients    mcpClientService
	audit         auditlog.Recorder
	notifications platformevents.Recorder
	logger        *slog.Logger

	// ancestors is set with validateBindingTargets.
	ancestors ancestorGroups
	// validateBindingTargets is set by WithRoleBindingValidation.
	validateBindingTargets bool

	// trustedAccounts is nil unless WithTrustedServiceAccounts is given.
	trustedAccounts trustedServiceAccountRegistry
	// serviceGroups and internalProjectID are set together by WithServiceGroups.
	serviceGroups     groupsInProject
	internalProjectID string

	// Set together by WithWorkloadIdentityBindings; nil leaves the
	// WorkloadIdentityBinding RPCs Unimplemented.
	workloadBindings  workloadIdentityBindingService
	applicationOwners applicationOwnershipVerifier
	// functionOwners is nil when Function Service is not configured; binding a
	// Function is then Unimplemented while Applications still work.
	functionOwners functionOwnershipVerifier
}

// Server must implement the full generated Connect handler interface -
// this compile-time assertion catches a missing/mismatched RPC method
// immediately rather than only at wiring time in cmd/iam-admin.
var _ iamv1connect.IamAdminServiceHandler = (*Server)(nil)

// NewServer wires a Server from IAM Admin's existing per-resource services
// (typically *UserService, *ServiceAccountService, etc., constructed by
// cmd/iam-admin) plus a permission-catalog reader used to translate every
// Role response's permission_bitmask back into permission_keys (design doc
// 9: the bitmask itself never crosses this boundary).
func NewServer(
	users userService,
	serviceAccounts serviceAccountService,
	groups groupService,
	groupMembers groupMembershipService,
	roles roleService,
	roleBindings roleBindingService,
	permissions permissionCatalogReader,
	accessRequests accessRequestService,
	authz permissionChecker,
	opts ...ServerOption,
) *Server {
	s := &Server{
		users:           users,
		serviceAccounts: serviceAccounts,
		groups:          groups,
		groupMembers:    groupMembers,
		roles:           roles,
		roleBindings:    roleBindings,
		permissions:     permissions,
		accessRequests:  accessRequests,
		authz:           authz,
		audit:           auditlog.Discard,
		notifications:   platformevents.Discard,
		logger:          slog.Default(),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// callerFromRequest resolves the request's caller - principal and platform
// status - from Traefik's ForwardAuth response headers (design doc 3,
// ADR-0012 fail-closed, ADR-0049), never from a request field. A missing
// header means either ForwardAuth was bypassed or ForwardAuth itself is
// unreachable, and the handler must fail closed rather than proceed with an
// empty identity.
func callerFromRequest(ctx context.Context) (caller.Caller, error) {
	return caller.FromContext(ctx)
}

// callerPrincipalID is the caller's principal id, for RPCs (GetCurrentUser,
// access request decisions) that record who acted.
func callerPrincipalID(ctx context.Context) (string, error) {
	return caller.PrincipalIDFromContext(ctx)
}

// requirePermission resolves req's caller principal and denies unless that
// principal holds permissionKey within projectID (docs/todo/iam-implementation-todo.md
// "IAM Admin自身のRPCに認可チェックが一つも存在しない"). Per design doc 6.6,
// any CheckPermission error - an unreachable Node Agent/IAM Authz included -
// is treated as a deny (fail-closed), never as "allowed": a caller must
// never be granted a mutating IAM Admin RPC just because the authorization
// backend happened to be unavailable. Its detail is logged via s.logger,
// never returned to the caller.
func (s *Server) requirePermission(ctx context.Context, projectID, permissionKey string) error {
	return permcheck.Require(ctx, s.logger, s.authz, "admin", projectID, permissionKey)
}

// connectError maps this package's domain errors to Connect status codes so
// callers get an actionable code instead of a blanket CodeUnknown/Internal.
// Any error not recognized here is logged and returned as a generic
// CodeInternal, so internal detail never reaches the client.
func (s *Server) connectError(ctx context.Context, err error) error {
	return mapConnectError(ctx, s.logger, err)
}

// mapConnectError is the mapping shared by Server and PlatformServer.
func mapConnectError(ctx context.Context, logger *slog.Logger, err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, repo.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, repo.ErrRoleBindingAlreadyExists), errors.Is(err, repo.ErrRoleAlreadyExists), errors.Is(err, repo.ErrServiceAccountAlreadyExists), errors.Is(err, workloadidentity.ErrBindingAlreadyExists):
		return connect.NewError(connect.CodeAlreadyExists, err.Error()).WithCause(err)
	case errors.Is(err, workloadidentity.ErrBindingNotFound), errors.Is(err, ErrApplicationNotOwned), errors.Is(err, ErrFunctionNotOwned), errors.Is(err, ErrJobNotOwned):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, workloadidentity.ErrInvalidBinding):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, etag.ErrMismatch):
		return connect.NewError(connect.CodeAborted, err.Error()).WithCause(err)
	case errors.Is(err, etag.ErrRequired), errors.Is(err, ErrRoleNotCustom), errors.Is(err, ErrInvalidRoleBinding), errors.Is(err, fieldmask.ErrInvalidMask):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, repo.ErrRoleInUse):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrAccessRequestNotPending):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrNoClientCredentials):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrLastPlatformOperator), errors.Is(err, ErrLastIdentityProvider), errors.Is(err, repo.ErrIdentityProviderFromConfig):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvalidIdentityProvider):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, repo.ErrIdentityProviderIDConflict):
		return connect.NewError(connect.CodeAlreadyExists, err.Error()).WithCause(err)
	case errors.Is(err, ErrSystemManagedRoleBinding):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrAdminRoleNotSeeded):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrGrantableRoleNotSeeded), errors.Is(err, ErrServiceGroupNotSet), errors.Is(err, ErrServiceDeclarationMissing):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrRoleNotGrantable):
		return connect.NewError(connect.CodePermissionDenied, err.Error()).WithCause(err)
	default:
		return connecterr.Internal(ctx, logger, "iam", err)
	}
}
