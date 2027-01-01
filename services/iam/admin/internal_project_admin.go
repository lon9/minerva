package admin

import (
	"context"
	"errors"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
)

// InternalProjectAdminService grants a user_id "strategos" on the fixed internal
// Project that homes internal system ServiceAccounts (ADR-0025 Decision 1).
// hydralogin.CallbackHandler.ProjectAdmins calls it alongside registering
// the bootstrap Platform Operator (IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL,
// design doc 10.4), so that same login also gives them a working
// IamAdminService/CheckPermission-backed RoleBinding there - e.g. to
// inspect internal ServiceAccounts' RoleBindings through the ordinary
// Tenant-scoped RPCs, not only IamPlatformAdminService's Operator-only
// surface.
type InternalProjectAdminService struct {
	catalog           catalogService
	roleBindings      platformRoleBindingCreator
	internalProjectID string
}

// NewInternalProjectAdminService wires an InternalProjectAdminService.
func NewInternalProjectAdminService(catalog catalogService, roleBindings platformRoleBindingCreator, internalProjectID string) *InternalProjectAdminService {
	return &InternalProjectAdminService{catalog: catalog, roleBindings: roleBindings, internalProjectID: internalProjectID}
}

// Grant makes userID admin of the internal Project via GrantAdminRoleBinding.
// Safe to call on every login the same way platformOperatorStore.Register is
// (platform_operator.go's "blind idempotent INSERT"): a RoleBinding already
// existing from a prior login is treated as success, not an error.
func (s *InternalProjectAdminService) Grant(ctx context.Context, userID string) error {
	_, _, err := GrantAdminRoleBinding(ctx, s.catalog, s.roleBindings, s.internalProjectID, rbac.Principal{Type: rbac.PrincipalUser, ID: userID})
	if err != nil && !errors.Is(err, repo.ErrRoleBindingAlreadyExists) {
		return err
	}
	return nil
}
