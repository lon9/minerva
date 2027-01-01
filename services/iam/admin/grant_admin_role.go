package admin

import (
	"context"
	"errors"

	"github.com/lon9/minerva/pkg/rbac"
)

// ErrAdminRoleNotSeeded is returned by GrantAdminRoleBinding when the
// migration-seeded "strategos" basic role (db/migrations/000015) still carries
// its column-default empty permission_bitmask - i.e. no one has ever run
// SeedIAMPermissions in this environment yet. Granting that role anyway
// would let the caller "succeed" while silently leaving principal unable to
// perform any operation, including read, on projectID
// (services/iam/admin/permissions.go's fail-closed CheckPermission guard
// denies every project.* permission_key until the catalog is seeded), with
// nothing surfacing the failure to the caller.
var ErrAdminRoleNotSeeded = errors.New("admin: \"strategos\" basic role has no permissions - IAM permission catalog has not been seeded yet")

// GrantAdminRoleBinding resolves the migration-seeded "strategos" basic role by
// name and creates a RoleBinding granting it to principal on projectID.
// Shared by two callers that are both "principal becomes admin of a
// project" with no other difference:
//   - PlatformServer.GrantProjectAdminRole (ADR-0031), IamPlatformAdminService's
//     guarded RPC a trusted system service calls to grant a project's
//     creator "strategos"
//   - InternalProjectAdminService, which hydralogin.CallbackHandler calls to
//     make the bootstrap Platform Operator (IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL)
//     admin of the internal Project (ADR-0025 Decision 1) on first login
//
// roleID is returned even when the later Create call fails, once GetRoleByName
// itself has succeeded - callers that audit this call (GrantProjectAdminRole)
// rely on that to record which role a refused/failed grant was attempting.
func GrantAdminRoleBinding(ctx context.Context, catalog catalogService, roleBindings platformRoleBindingCreator, projectID string, principal rbac.Principal) (id, roleID string, err error) {
	id, roleID, notSeeded, err := grantRoleBindingByName(ctx, catalog, roleBindings, projectID, principal, "strategos")
	if notSeeded {
		return id, roleID, ErrAdminRoleNotSeeded
	}
	return id, roleID, err
}

// grantRoleBindingByName resolves roleName and creates a RoleBinding granting
// it to principal on projectID - the lookup-then-bind logic
// GrantAdminRoleBinding and GrantRoleToServiceGroup share. roleID is returned even when the later Create call fails, once
// GetRoleByName itself has succeeded, so a refused/failed grant's audit
// record can still name which role it was attempting.
func grantRoleBindingByName(ctx context.Context, catalog catalogService, roleBindings platformRoleBindingCreator, projectID string, principal rbac.Principal, roleName string) (id, roleID string, notSeeded bool, err error) {
	role, err := catalog.GetRoleByName(ctx, roleName)
	if err != nil {
		return "", "", false, err
	}
	roleID = role.ID
	if role.Permissions.IsEmpty() {
		return "", roleID, true, nil
	}
	id, err = roleBindings.Create(ctx, rbac.RoleBinding{
		ProjectID: projectID,
		Principal: principal,
		RoleID:    roleID,
	})
	if err != nil {
		return "", roleID, false, err
	}
	return id, roleID, false, nil
}
