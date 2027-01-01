package admin

import (
	"context"
	"errors"
	"fmt"

	"github.com/lon9/minerva/pkg/connecterr"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/permcheck"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// ErrInvalidRoleBinding is a CreateRoleBinding request whose principal or role
// cannot be bound: a malformed id, or a custom role that belongs to another
// Project.
var ErrInvalidRoleBinding = errors.New("admin: invalid role binding")

// validateRoleBinding checks what the role_bindings table cannot (principal_id
// has no foreign key, and a custom role's project is "left to the caller"):
//
//   - principal_id and role_id are UUIDs;
//   - the principal exists. Which Project owns it is deliberately not checked:
//     granting a role in Project B to a principal of Project A is how a Project
//     shares a service (Registry, Storage, PubSub) with another one;
//   - the role exists, and a custom role is bound only in the Project that owns it.
func (s *Server) validateRoleBinding(ctx context.Context, b rbac.RoleBinding) error {
	if !isUUID(b.Principal.ID) {
		return fmt.Errorf("%w: principal id %q is not a UUID", ErrInvalidRoleBinding, b.Principal.ID)
	}
	if !isUUID(b.RoleID) {
		return fmt.Errorf("%w: role id %q is not a UUID", ErrInvalidRoleBinding, b.RoleID)
	}
	if err := s.principalExists(ctx, b.Principal); err != nil {
		return fmt.Errorf("principal %v %s: %w", b.Principal.Type, b.Principal.ID, err)
	}
	role, err := s.roles.Get(ctx, b.RoleID)
	if err != nil {
		return fmt.Errorf("role %s: %w", b.RoleID, err)
	}
	if role.Type == "custom" && (role.ProjectID == nil || *role.ProjectID != b.ProjectID) {
		return fmt.Errorf("%w: role %s is a custom role of another Project", ErrInvalidRoleBinding, b.RoleID)
	}
	return s.requireCallerHoldsRole(ctx, b.ProjectID, role)
}

// checkRoleBindingTarget runs validateRoleBinding, when enabled, for every RPC
// through which a caller creates a role binding, and returns a Connect error.
func (s *Server) checkRoleBindingTarget(ctx context.Context, b rbac.RoleBinding) error {
	if !s.validateBindingTargets {
		return nil
	}
	err := s.validateRoleBinding(ctx, b)
	if err == nil {
		return nil
	}
	// A refusal from the held-permission check is already a Connect error.
	var connectErr *connect.Error
	if errors.As(err, &connectErr) {
		return err
	}
	return s.connectError(ctx, err)
}

// requireCallerHoldsRole refuses to bind a role carrying a permission the
// caller does not hold in the Project (no privilege escalation): holding only
// iam.rolebindings.create must not let someone grant themselves, or anyone, an
// admin role. A permission denied only because the Project has not enabled its
// service still counts as held (DENY_REASON_SERVICE_NOT_ENABLED means the
// caller has it), otherwise no admin could bind a role spanning a service the
// Project has not turned on. A check that fails is a refusal.
func (s *Server) requireCallerHoldsRole(ctx context.Context, projectID string, role repo.Role) error {
	catalog, err := s.loadCatalog(ctx)
	if err != nil {
		return err
	}
	return s.requireCallerHoldsKeys(ctx, projectID, catalog.Keys(role.Permissions), fmt.Sprintf("bind role %q", role.Name))
}

// requireCallerHoldsKeys is the held-permission check behind every delegated
// admin RPC that can hand out permissions (CreateRoleBinding, and IMP-24's
// CreateCustomRole, UpdateCustomRole and AddGroupMember): the caller must hold
// each of keys in the Project, or the call is refused. action names what was
// attempted, for the error message.
//
// The caller's permissions are read once, whatever the number of keys. Keys of
// services the Project has not enabled count as held.
func (s *Server) requireCallerHoldsKeys(ctx context.Context, projectID string, keys []string, action string) error {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return nil
	}
	principalType := iamv1.PrincipalType_PRINCIPAL_TYPE_USER
	if c.Principal.Type == rbac.PrincipalServiceAccount {
		principalType = iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT
	}
	resp, err := s.authz.ListEffectivePermissions(ctx, &iamv1.ListEffectivePermissionsRequest{
		ProjectId: projectID,
		Principal: &iamv1.Principal{PrincipalType: principalType, PrincipalId: c.Principal.ID},
	})
	if err != nil {
		s.logger.ErrorContext(ctx, "admin: read held permissions failed, denying", "error", err)
		return connecterr.Cause(connect.CodePermissionDenied, fmt.Errorf("admin: read held permissions: %w", permcheck.ErrCheckFailed))
	}
	held := make(map[string]bool, len(resp.GetPermissionKeys())+len(resp.GetServiceDisabledPermissionKeys()))
	for _, list := range [][]string{resp.GetPermissionKeys(), resp.GetServiceDisabledPermissionKeys()} {
		for _, key := range list {
			held[key] = true
		}
	}
	for _, key := range keys {
		if !held[key] {
			return connect.Errorf(connect.CodePermissionDenied,
				"admin: cannot %s: you do not hold the permission %s in this Project", action, key)
		}
	}
	return nil
}

func (s *Server) principalExists(ctx context.Context, p rbac.Principal) error {
	var err error
	switch p.Type {
	case rbac.PrincipalUser:
		_, err = s.users.GetUser(ctx, p.ID)
	case rbac.PrincipalServiceAccount:
		_, err = s.serviceAccounts.Get(ctx, p.ID)
	case rbac.PrincipalGroup:
		_, err = s.groups.Get(ctx, p.ID)
	case rbac.PrincipalProjectAgent:
		// Derived from a verified Pod token, never stored: the id is a Project id
		// (a UUID, checked by the caller). IAM does not own Projects, so there is
		// nothing to look up; a binding for a nonexistent Project matches nothing.
		return nil
	default:
		return fmt.Errorf("%w: unknown principal type %v", ErrInvalidRoleBinding, p.Type)
	}
	if errors.Is(err, repo.ErrNotFound) {
		return fmt.Errorf("does not exist: %w", repo.ErrNotFound)
	}
	return err
}

func isUUID(s string) bool {
	_, err := uuid.Parse(s)
	return err == nil
}
