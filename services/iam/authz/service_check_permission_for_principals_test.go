package authz_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/authz"
)

var bob = rbac.Principal{Type: rbac.PrincipalUser, ID: "bob"}

func TestService_CheckPermissionForPrincipals_returnsPerPrincipalResults(t *testing.T) {
	// Arrange: alice has the permission via a direct binding, bob has no
	// binding at all.
	ctx := context.Background()
	svc := newTestService(
		map[string][]rbac.RoleBinding{
			projectA: {{ProjectID: projectA, Principal: alice, RoleID: "role-viewer"}},
		},
		nil,
		map[string]repo.Role{
			"role-viewer": {ID: "role-viewer", Permissions: rbac.NewPermissionSet().WithBit(0)},
		},
		[]rbac.CatalogEntry{{PermissionKey: "application.view", BitIndex: 0}},
	)

	// Act
	got, err := svc.CheckPermissionForPrincipals(ctx, projectA, []rbac.Principal{alice, bob}, "application.view")

	// Assert
	if err != nil {
		t.Fatalf("CheckPermissionForPrincipals: %v", err)
	}
	want := map[string]bool{"alice": true, "bob": false}
	if len(got) != len(want) || got["alice"] != want["alice"] || got["bob"] != want["bob"] {
		t.Fatalf("unexpected result: %+v, want %+v", got, want)
	}
}

func TestService_CheckPermissionForPrincipals_grantsViaAncestorGroupMembership(t *testing.T) {
	// Arrange: alice is a member of team-x, which holds the binding; bob is
	// not a member of anything.
	ctx := context.Background()
	svc := newTestService(
		map[string][]rbac.RoleBinding{
			projectA: {{ProjectID: projectA, Principal: teamX, RoleID: "role-editor"}},
		},
		map[rbac.Principal][]string{alice: {"team-x"}},
		map[string]repo.Role{
			"role-editor": {ID: "role-editor", Permissions: rbac.NewPermissionSet().WithBit(1)},
		},
		[]rbac.CatalogEntry{{PermissionKey: "application.deploy", BitIndex: 1}},
	)

	// Act
	got, err := svc.CheckPermissionForPrincipals(ctx, projectA, []rbac.Principal{alice, bob}, "application.deploy")

	// Assert
	if err != nil {
		t.Fatalf("CheckPermissionForPrincipals: %v", err)
	}
	want := map[string]bool{"alice": true, "bob": false}
	if len(got) != len(want) || got["alice"] != want["alice"] || got["bob"] != want["bob"] {
		t.Fatalf("unexpected result: %+v, want %+v", got, want)
	}
}

func TestService_CheckPermissionForPrincipals_emptyPrincipalsReturnsEmptyMap(t *testing.T) {
	// Arrange
	ctx := context.Background()
	svc := newTestService(nil, nil, nil, []rbac.CatalogEntry{{PermissionKey: "application.view", BitIndex: 0}})

	// Act
	got, err := svc.CheckPermissionForPrincipals(ctx, projectA, nil, "application.view")

	// Assert
	if err != nil {
		t.Fatalf("CheckPermissionForPrincipals: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty result, got %+v", got)
	}
}

func TestService_CheckPermissionForPrincipals_unknownPermissionKeyReturnsErrorFailClosed(t *testing.T) {
	// Arrange
	ctx := context.Background()
	svc := newTestService(nil, nil, nil, nil)

	// Act
	_, err := svc.CheckPermissionForPrincipals(ctx, projectA, []rbac.Principal{alice}, "does.not.exist")

	// Assert
	if err == nil {
		t.Fatal("expected error for unknown permission_key")
	}
}

func TestService_CheckPermissionForPrincipals_propagatesGroupResolutionErrors(t *testing.T) {
	// Arrange
	ctx := context.Background()
	svc := authz.NewService(
		&fakeRoleBindings{},
		&fakeGroups{err: errors.New("db unreachable")},
		&fakeRoles{},
		&fakePermissions{entries: []rbac.CatalogEntry{{PermissionKey: "application.view", BitIndex: 0}}},
	)

	// Act
	_, err := svc.CheckPermissionForPrincipals(ctx, projectA, []rbac.Principal{alice}, "application.view")

	// Assert
	if err == nil {
		t.Fatal("expected group-resolution error to propagate so the caller fails closed")
	}
}

func TestService_CheckPermissionForPrincipals_propagatesDanglingRoleReferenceError(t *testing.T) {
	// Arrange
	ctx := context.Background()
	svc := newTestService(
		map[string][]rbac.RoleBinding{
			projectA: {{ProjectID: projectA, Principal: alice, RoleID: "role-missing"}},
		},
		nil,
		nil,
		[]rbac.CatalogEntry{{PermissionKey: "application.view", BitIndex: 0}},
	)

	// Act
	_, err := svc.CheckPermissionForPrincipals(ctx, projectA, []rbac.Principal{alice}, "application.view")

	// Assert
	if err == nil {
		t.Fatal("expected error when a role binding references a nonexistent role")
	}
}

// TestService_CheckPermissionForPrincipals_batchesRoleBindingAndRoleLookups
// proves the N+1 fix this RPC exists for: resolving many principals against
// one project_id/permission_key must list that project's RoleBindings and
// resolve their roles exactly once each - not once per principal - even
// though ancestor-group resolution is still necessarily per principal.
func TestService_CheckPermissionForPrincipals_batchesRoleBindingAndRoleLookups(t *testing.T) {
	// Arrange
	ctx := context.Background()
	bindings := &fakeRoleBindings{byProject: map[string][]rbac.RoleBinding{
		projectA: {{ProjectID: projectA, Principal: alice, RoleID: "role-viewer"}},
	}}
	roles := &fakeRoles{byID: map[string]repo.Role{
		"role-viewer": {ID: "role-viewer", Permissions: rbac.NewPermissionSet().WithBit(0)},
	}}
	svc := authz.NewService(
		bindings,
		&fakeGroups{},
		roles,
		&fakePermissions{entries: []rbac.CatalogEntry{{PermissionKey: "application.view", BitIndex: 0}}},
	)
	principals := []rbac.Principal{alice, bob, {Type: rbac.PrincipalUser, ID: "carol"}}

	// Act
	if _, err := svc.CheckPermissionForPrincipals(ctx, projectA, principals, "application.view"); err != nil {
		t.Fatalf("CheckPermissionForPrincipals: %v", err)
	}

	// Assert
	if bindings.calls != 1 {
		t.Fatalf("ListByProject call count = %d, want 1 for %d principals", bindings.calls, len(principals))
	}
	if len(roles.calls) != 1 {
		t.Fatalf("GetByIDs call count = %d, want 1 for %d principals", len(roles.calls), len(principals))
	}
}

func TestService_CheckPermissionForPrincipals_usesL2CachePerPrincipalAndFillsMisses(t *testing.T) {
	// Arrange: alice's effective permissions are already cached (L2 hit,
	// no RoleBinding lookup needed to answer for her); bob is a cache miss
	// and must be resolved from L3, then written back to cache.
	ctx := context.Background()
	cache := newFakeCache()
	cache.store[fakeCacheKey(projectA, alice)] = rbac.NewPermissionSet().WithBit(0)
	bindings := &fakeRoleBindings{byProject: map[string][]rbac.RoleBinding{
		projectA: {{ProjectID: projectA, Principal: bob, RoleID: "role-viewer"}},
	}}
	svc := authz.NewService(
		bindings,
		&fakeGroups{},
		&fakeRoles{byID: map[string]repo.Role{
			"role-viewer": {ID: "role-viewer", Permissions: rbac.NewPermissionSet().WithBit(0)},
		}},
		&fakePermissions{entries: []rbac.CatalogEntry{{PermissionKey: "application.view", BitIndex: 0}}},
		authz.WithEffectivePermissionsCache(cache),
	)

	// Act
	got, err := svc.CheckPermissionForPrincipals(ctx, projectA, []rbac.Principal{alice, bob}, "application.view")

	// Assert
	if err != nil {
		t.Fatalf("CheckPermissionForPrincipals: %v", err)
	}
	want := map[string]bool{"alice": true, "bob": true}
	if len(got) != len(want) || got["alice"] != want["alice"] || got["bob"] != want["bob"] {
		t.Fatalf("unexpected result: %+v, want %+v", got, want)
	}
	if _, ok := cache.sets[fakeCacheKey(projectA, bob)]; !ok {
		t.Fatal("expected bob's resolved effective permissions to be written back to L2 cache")
	}
	if _, ok := cache.sets[fakeCacheKey(projectA, alice)]; ok {
		t.Fatal("expected alice's cache hit to not trigger a redundant cache write")
	}
}
