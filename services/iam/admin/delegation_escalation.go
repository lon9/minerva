package admin

import (
	"context"
	"fmt"
	"slices"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
)

// IMP-24 (CF-11, SEC-007): the delegated admin permissions (iam.roles.create,
// iam.roles.update, iam.groupmembers.create) can each hand out permissions, so each
// is bounded by what the caller holds, as CreateRoleBinding already is. They
// are enforced together with the other binding checks, under
// WithRoleBindingValidation.

// requireCallerMayGrantKeys refuses a custom role that would carry a
// permission the caller does not hold in the Project.
func (s *Server) requireCallerMayGrantKeys(ctx context.Context, projectID string, keys []string) error {
	if !s.validateBindingTargets {
		return nil
	}
	return s.requireCallerHoldsKeys(ctx, projectID, keys, "put these permissions in a role")
}

// requireCallerMayAddPermissions is requireCallerMayGrantKeys for an update:
// only the permissions the role does not already carry are new. Keeping one is
// not a grant, so a caller may still trim a role they could not have created.
func (s *Server) requireCallerMayAddPermissions(ctx context.Context, role repo.Role, requested []string) error {
	// A role without a Project is not a custom role; the service refuses the
	// update itself.
	if !s.validateBindingTargets || role.ProjectID == nil {
		return nil
	}
	catalog, err := s.loadCatalog(ctx)
	if err != nil {
		return s.connectError(ctx, err)
	}
	have := make(map[string]struct{})
	for _, k := range catalog.Keys(role.Permissions) {
		have[k] = struct{}{}
	}
	projectID := *role.ProjectID
	var added []string
	for _, k := range requested {
		if _, ok := have[k]; !ok {
			added = append(added, k)
		}
	}
	return s.requireCallerMayGrantKeys(ctx, projectID, added)
}

// requireCallerMayJoinGroupMember refuses adding a member to a group that
// carries a permission the caller does not hold: joining the group is how the
// member receives its roles, and those of every group containing it.
func (s *Server) requireCallerMayJoinGroupMember(ctx context.Context, projectID, groupID string) error {
	if !s.validateBindingTargets {
		return nil
	}
	keys, err := s.keysBoundTo(ctx, projectID, rbac.Principal{Type: rbac.PrincipalGroup, ID: groupID})
	if err != nil {
		return s.connectError(ctx, err)
	}
	return s.requireCallerHoldsKeys(ctx, projectID, keys, "add a member to a group whose roles carry permissions you lack")
}

// keysBoundTo returns, sorted, the permissions that the Project's RoleBindings
// give principal directly or through any group containing it. It reads the
// bindings themselves and not the effective permissions, which are cached and
// which a Project pending deletion narrows only for the time being.
func (s *Server) keysBoundTo(ctx context.Context, projectID string, principal rbac.Principal) ([]string, error) {
	groupIDs, err := s.ancestors.ResolveAncestorGroupIDs(ctx, principal)
	if err != nil {
		return nil, fmt.Errorf("resolve groups of %s: %w", principal.ID, err)
	}
	principals := []rbac.Principal{principal}
	for _, id := range groupIDs {
		principals = append(principals, rbac.Principal{Type: rbac.PrincipalGroup, ID: id})
	}
	var roleIDs []string
	for _, p := range principals {
		bindings, err := s.roleBindings.ListByPrincipal(ctx, projectID, p)
		if err != nil {
			return nil, fmt.Errorf("list role bindings of %s: %w", p.ID, err)
		}
		for _, b := range bindings {
			roleIDs = append(roleIDs, b.RoleID)
		}
	}
	if len(roleIDs) == 0 {
		return nil, nil
	}
	catalog, err := s.loadCatalog(ctx)
	if err != nil {
		return nil, err
	}
	slices.Sort(roleIDs)
	var keys []string
	for _, id := range slices.Compact(roleIDs) {
		role, err := s.roles.Get(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("role %s: %w", id, err)
		}
		keys = append(keys, catalog.Keys(role.Permissions)...)
	}
	slices.Sort(keys)
	return slices.Compact(keys), nil
}

// requireCallerHoldsServiceAccount refuses to let a caller take over a
// ServiceAccount that holds a permission the caller lacks (SEC-007): its new
// key, or a workload bound to it, acts with every one of its permissions. A
// trusted system service is refused outright, its trust not being a permission.
// action names what was attempted.
//
// Only the roles held in the account's own Project are compared. A role
// another Project granted to it is that Project trusting this one's
// ServiceAccount managers.
func (s *Server) requireCallerHoldsServiceAccount(ctx context.Context, projectID, serviceAccountID, action string) error {
	if !s.validateBindingTargets {
		return nil
	}
	if s.trustedAccounts != nil {
		trusted, err := s.trustedAccounts.FilterRegistered(ctx, []string{serviceAccountID})
		if err != nil {
			return s.connectError(ctx, fmt.Errorf("read trusted system services: %w", err))
		}
		if len(trusted) > 0 {
			return connect.Errorf(connect.CodePermissionDenied, "admin: cannot %s: it is a trusted system service", action)
		}
	}
	keys, err := s.keysBoundTo(ctx, projectID, rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: serviceAccountID})
	if err != nil {
		return s.connectError(ctx, err)
	}
	return s.requireCallerHoldsKeys(ctx, projectID, keys, action)
}
