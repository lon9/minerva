package admin

import (
	"context"
	"errors"
	"fmt"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
)

// defaultAccessRequestPageSize/maxAccessRequestPageSize follow the same
// AIP-158 fallback/clamp policy as UserService's page size constants.
const (
	defaultAccessRequestPageSize = 50
	maxAccessRequestPageSize     = 200
)

// ErrAccessRequestNotPending is returned by AccessRequestService.Approve when
// the target request is not (or is no longer) pending - design doc 10.5
// only allows a decision to be made once, and Approve must reject a
// duplicate/late decision before creating a role binding rather than after.
var ErrAccessRequestNotPending = errors.New("admin: access request is not pending")

// accessRequestStore is the subset of *repo.ProjectAccessRequestRepository
// AccessRequestService needs.
type accessRequestStore interface {
	Create(ctx context.Context, req repo.ProjectAccessRequest) (string, error)
	GetByID(ctx context.Context, id string) (repo.ProjectAccessRequest, error)
	Approve(ctx context.Context, id, deciderID string) error
	Reject(ctx context.Context, id, deciderID string) error
	ListByProject(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.ProjectAccessRequest, string, error)
	Withdraw(ctx context.Context, id, requesterID string) error
	ListByOperatorRequester(ctx context.Context, pageSize int, pageToken string) ([]repo.ProjectAccessRequest, string, error)
}

// accessRequestRoleBindingCreator is the subset of *RoleBindingService
// AccessRequestService needs to grant the requested role on approval
// (design doc 10.5: "承認処理は内部で通常のCreateRoleBindingを呼び出す"),
// reusing its existing L2 cache invalidation rather than writing to
// role_bindings directly.
type accessRequestRoleBindingCreator interface {
	Create(ctx context.Context, binding rbac.RoleBinding) (string, error)
}

// AccessRequestService implements IAM Admin's Access Request RPCs
// (iam_admin.proto, design doc 10.5): a Platform Operator (or any principal
// without an existing RoleBinding) requests a role on a Tenant Project, and
// someone who already holds RoleBinding-management authority on that
// Project approves or rejects it.
type AccessRequestService struct {
	requests     accessRequestStore
	roleBindings accessRequestRoleBindingCreator
}

func NewAccessRequestService(requests accessRequestStore, roleBindings accessRequestRoleBindingCreator) *AccessRequestService {
	return &AccessRequestService{requests: requests, roleBindings: roleBindings}
}

// Create records a new pending request. requester is never taken from a
// caller-supplied field at the Connect layer - see connect_access_request.go.
func (s *AccessRequestService) Create(ctx context.Context, projectID string, requester rbac.Principal, roleID, reason string) (repo.ProjectAccessRequest, error) {
	id, err := s.requests.Create(ctx, repo.ProjectAccessRequest{
		ProjectID:              projectID,
		RequesterPrincipalType: requester.Type,
		RequesterPrincipalID:   requester.ID,
		RequestedRoleID:        roleID,
		Reason:                 reason,
	})
	if err != nil {
		return repo.ProjectAccessRequest{}, err
	}
	return s.requests.GetByID(ctx, id)
}

// Get loads a single access request by id - used by the Connect layer to
// resolve a request's ProjectID before authorizing ListAccessRequests/
// Approve/Reject (design doc 10.5: only someone who already holds
// RoleBinding-management authority on that project may decide it).
func (s *AccessRequestService) Get(ctx context.Context, id string) (repo.ProjectAccessRequest, error) {
	return s.requests.GetByID(ctx, id)
}

// List clamps pageSize into [1, maxAccessRequestPageSize] before delegating
// to the repository's project-scoped keyset pagination.
func (s *AccessRequestService) List(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.ProjectAccessRequest, string, error) {
	pageSize = clampPageSize(pageSize, defaultAccessRequestPageSize, maxAccessRequestPageSize)
	return s.requests.ListByProject(ctx, projectID, pageSize, pageToken)
}

// Approve grants the request's requested role to its requester on its
// project - by creating the same role_bindings row CreateRoleBinding would
// (design doc 10.5) - and then marks the request approved.
//
// The role binding is created before the request is marked decided: if
// marking decided then fails, the binding still exists (mirroring
// RoleBindingService.Create's convention of surfacing, rather than undoing,
// a partially-completed write), and a retried Approve call fails loudly on
// the role_bindings unique constraint instead of silently granting the role
// twice. id's pending status is checked upfront so an already-decided
// request is rejected before touching role bindings at all, rather than
// only being caught by the repository's atomic pending-only UPDATE.
func (s *AccessRequestService) Approve(ctx context.Context, id, deciderID string) (repo.ProjectAccessRequest, error) {
	req, err := s.requests.GetByID(ctx, id)
	if err != nil {
		return repo.ProjectAccessRequest{}, err
	}
	if req.Status != repo.ProjectAccessRequestStatusPending {
		return repo.ProjectAccessRequest{}, fmt.Errorf("%w: %s", ErrAccessRequestNotPending, id)
	}

	binding := rbac.RoleBinding{
		ProjectID: req.ProjectID,
		Principal: rbac.Principal{Type: req.RequesterPrincipalType, ID: req.RequesterPrincipalID},
		RoleID:    req.RequestedRoleID,
	}
	if _, err := s.roleBindings.Create(ctx, binding); err != nil {
		return repo.ProjectAccessRequest{}, fmt.Errorf("admin: access request %s: creating role binding: %w", id, err)
	}

	if err := s.requests.Approve(ctx, id, deciderID); err != nil {
		return repo.ProjectAccessRequest{}, fmt.Errorf("admin: access request %s: role binding created but marking approved failed: %w", id, err)
	}
	return s.requests.GetByID(ctx, id)
}

// Reject marks the request rejected without ever creating a role binding
// (design doc 10.5).
func (s *AccessRequestService) Reject(ctx context.Context, id, deciderID string) (repo.ProjectAccessRequest, error) {
	if err := s.requests.Reject(ctx, id, deciderID); err != nil {
		return repo.ProjectAccessRequest{}, err
	}
	return s.requests.GetByID(ctx, id)
}

// Withdraw lets requesterID retract their own still-pending request
// (ADR-0023 task 4). Unlike Approve/Reject, it takes no deciderID - a
// withdrawal is the requester's own action, not someone else's decision -
// and the repository's Withdraw enforces requesterID must match the
// request's own requester (returning repo.ErrNotFound otherwise, the same
// as an already-decided request).
func (s *AccessRequestService) Withdraw(ctx context.Context, id, requesterID string) (repo.ProjectAccessRequest, error) {
	if err := s.requests.Withdraw(ctx, id, requesterID); err != nil {
		return repo.ProjectAccessRequest{}, err
	}
	return s.requests.GetByID(ctx, id)
}

// ListForOperators is List's counterpart for IamPlatformAdminService's
// project_id-less ListAccessRequests (ADR-0023 Decision 2): the shared queue
// of every request made by a principal currently registered as a Platform
// Operator, across all projects.
func (s *AccessRequestService) ListForOperators(ctx context.Context, pageSize int, pageToken string) ([]repo.ProjectAccessRequest, string, error) {
	pageSize = clampPageSize(pageSize, defaultAccessRequestPageSize, maxAccessRequestPageSize)
	return s.requests.ListByOperatorRequester(ctx, pageSize, pageToken)
}
