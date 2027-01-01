package rbac_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
)

func roleBinding(projectID string, principal rbac.Principal, roleID string) rbac.RoleBinding {
	return rbac.RoleBinding{ProjectID: projectID, Principal: principal, RoleID: roleID}
}

func TestEffectivePermissions_directBindingInScope(t *testing.T) {
	// Arrange
	bindings := []rbac.RoleBinding{roleBinding("proj-1", userPrincipal("u1"), "role-viewer")}
	roleBitmasks := map[string]rbac.PermissionSet{
		"role-viewer": rbac.NewPermissionSet().WithBit(1),
	}

	// Act
	got := rbac.EffectivePermissions(bindings, roleBitmasks, "proj-1", userPrincipal("u1"), nil)

	// Assert
	if !got.HasBit(1) {
		t.Fatalf("expected direct binding's permission bit to be granted")
	}
}

func TestEffectivePermissions_bindingInDifferentProjectIsIgnored(t *testing.T) {
	// Arrange
	bindings := []rbac.RoleBinding{roleBinding("proj-OTHER", userPrincipal("u1"), "role-viewer")}
	roleBitmasks := map[string]rbac.PermissionSet{
		"role-viewer": rbac.NewPermissionSet().WithBit(1),
	}

	// Act
	got := rbac.EffectivePermissions(bindings, roleBitmasks, "proj-1", userPrincipal("u1"), nil)

	// Assert
	if got.HasBit(1) {
		t.Fatalf("expected out-of-scope project binding to be ignored")
	}
}

func TestEffectivePermissions_viaAncestorGroup(t *testing.T) {
	// Arrange: role bound to group "g1", and u1's ancestor groups include "g1"
	bindings := []rbac.RoleBinding{roleBinding("proj-1", groupPrincipal("g1"), "role-editor")}
	roleBitmasks := map[string]rbac.PermissionSet{
		"role-editor": rbac.NewPermissionSet().WithBit(2),
	}

	// Act
	got := rbac.EffectivePermissions(bindings, roleBitmasks, "proj-1", userPrincipal("u1"), []string{"g1"})

	// Assert
	if !got.HasBit(2) {
		t.Fatalf("expected group binding to grant permission via ancestor group")
	}
}

func TestEffectivePermissions_groupNotInAncestorsIsIgnored(t *testing.T) {
	// Arrange
	bindings := []rbac.RoleBinding{roleBinding("proj-1", groupPrincipal("g1"), "role-editor")}
	roleBitmasks := map[string]rbac.PermissionSet{
		"role-editor": rbac.NewPermissionSet().WithBit(2),
	}

	// Act: u1's ancestor groups do not include g1
	got := rbac.EffectivePermissions(bindings, roleBitmasks, "proj-1", userPrincipal("u1"), []string{"g2"})

	// Assert
	if got.HasBit(2) {
		t.Fatalf("expected binding to a non-ancestor group to be ignored")
	}
}

func TestEffectivePermissions_matchesByTypeNotJustID(t *testing.T) {
	// Arrange: a group happens to share an ID with the user ("shared-id"),
	// but a binding to the group must not leak into the user's permissions.
	bindings := []rbac.RoleBinding{roleBinding("proj-1", groupPrincipal("shared-id"), "role-editor")}
	roleBitmasks := map[string]rbac.PermissionSet{
		"role-editor": rbac.NewPermissionSet().WithBit(2),
	}

	// Act: principal is a USER with the same ID, and is not an ancestor of that group
	got := rbac.EffectivePermissions(bindings, roleBitmasks, "proj-1", userPrincipal("shared-id"), nil)

	// Assert
	if got.HasBit(2) {
		t.Fatalf("expected principal type to matter, not just matching ID")
	}
}

func TestEffectivePermissions_multipleBindingsAreUnioned(t *testing.T) {
	// Arrange
	bindings := []rbac.RoleBinding{
		roleBinding("proj-1", userPrincipal("u1"), "role-viewer"),
		roleBinding("proj-1", groupPrincipal("g1"), "role-editor"),
	}
	roleBitmasks := map[string]rbac.PermissionSet{
		"role-viewer": rbac.NewPermissionSet().WithBit(1),
		"role-editor": rbac.NewPermissionSet().WithBit(2),
	}

	// Act
	got := rbac.EffectivePermissions(bindings, roleBitmasks, "proj-1", userPrincipal("u1"), []string{"g1"})

	// Assert
	if !got.HasBit(1) || !got.HasBit(2) {
		t.Fatalf("expected both role-viewer and role-editor bits to be granted")
	}
}

func TestEffectivePermissions_noMatchingBindingsReturnsEmptySet(t *testing.T) {
	// Arrange
	bindings := []rbac.RoleBinding{roleBinding("proj-1", userPrincipal("someone-else"), "role-viewer")}
	roleBitmasks := map[string]rbac.PermissionSet{
		"role-viewer": rbac.NewPermissionSet().WithBit(1),
	}

	// Act
	got := rbac.EffectivePermissions(bindings, roleBitmasks, "proj-1", userPrincipal("u1"), nil)

	// Assert
	if got.HasBit(1) {
		t.Fatalf("expected empty PermissionSet when nothing matches")
	}
}

func TestEffectivePermissions_missingRoleBitmaskContributesNothing(t *testing.T) {
	// Arrange: binding references a role_id that isn't present in roleBitmasks
	bindings := []rbac.RoleBinding{roleBinding("proj-1", userPrincipal("u1"), "role-unknown")}
	roleBitmasks := map[string]rbac.PermissionSet{}

	// Act & Assert: must not panic
	got := rbac.EffectivePermissions(bindings, roleBitmasks, "proj-1", userPrincipal("u1"), nil)
	if got.HasBit(0) {
		t.Fatalf("expected missing role bitmask to contribute no permissions")
	}
}

func TestEffectivePermissions_projectAgentBindingIsMatchedByItsOwnType(t *testing.T) {
	// Arrange: a project agent and a user that happen to share the same id.
	agent := rbac.Principal{Type: rbac.PrincipalProjectAgent, ID: "p1"}
	bindings := []rbac.RoleBinding{roleBinding("proj-1", agent, "role-reader")}
	roleBitmasks := map[string]rbac.PermissionSet{
		"role-reader": rbac.NewPermissionSet().WithBit(1),
	}

	// Act
	forAgent := rbac.EffectivePermissions(bindings, roleBitmasks, "proj-1", agent, nil)
	forUser := rbac.EffectivePermissions(bindings, roleBitmasks, "proj-1", userPrincipal("p1"), nil)

	// Assert
	if !forAgent.HasBit(1) {
		t.Errorf("project agent should receive its direct binding's permission")
	}
	if forUser.HasBit(1) {
		t.Errorf("a user with the same id must not receive the project agent's binding")
	}
}
