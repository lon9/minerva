package authz_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/authz"
)

// fakeRoleBindings is an in-memory double for the repo.RoleBindingRepository
// method authz.Service needs, so effective-permission resolution can be unit
// tested without a database.
type fakeRoleBindings struct {
	byProject map[string][]rbac.RoleBinding
	err       error
	calls     int
}

func (f *fakeRoleBindings) ListByProject(_ context.Context, projectID string) ([]rbac.RoleBinding, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.byProject[projectID], nil
}

// fakeGroups is an in-memory double for the repo.GroupRepository method
// authz.Service needs to resolve a principal's transitive group ancestors.
type fakeGroups struct {
	ancestorsByPrincipal map[rbac.Principal][]string
	err                  error
}

func (f *fakeGroups) ResolveAncestorGroupIDs(_ context.Context, principal rbac.Principal) ([]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.ancestorsByPrincipal[principal], nil
}

// fakeRoles is an in-memory double for the repo.RoleRepository method
// authz.Service needs to batch-resolve roles' permission_bitmasks by id
// (GetByIDs, not a per-id GetByID loop - see service_role_batching_test.go).
// It records every call's ids so tests can assert on batching behavior.
type fakeRoles struct {
	byID  map[string]repo.Role
	err   error
	calls [][]string
}

func (f *fakeRoles) GetByIDs(_ context.Context, ids []string) ([]repo.Role, error) {
	f.calls = append(f.calls, append([]string(nil), ids...))
	if f.err != nil {
		return nil, f.err
	}
	var roles []repo.Role
	for _, id := range ids {
		if r, ok := f.byID[id]; ok {
			roles = append(roles, r)
		}
	}
	return roles, nil
}

// fakePermissions is an in-memory double for the repo.PermissionRepository
// method authz.Service needs to build the permission_key <-> bit_index
// catalog.
type fakePermissions struct {
	entries []rbac.CatalogEntry
	err     error
}

func (f *fakePermissions) List(_ context.Context) ([]rbac.CatalogEntry, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.entries, nil
}

const (
	projectA = "project-a"
	projectB = "project-b"
)

var (
	alice = rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}
	teamX = rbac.Principal{Type: rbac.PrincipalGroup, ID: "team-x"}
)

func newTestService(
	bindings map[string][]rbac.RoleBinding,
	ancestors map[rbac.Principal][]string,
	roles map[string]repo.Role,
	permissions []rbac.CatalogEntry,
) *authz.Service {
	return authz.NewService(
		&fakeRoleBindings{byProject: bindings},
		&fakeGroups{ancestorsByPrincipal: ancestors},
		&fakeRoles{byID: roles},
		&fakePermissions{entries: permissions},
	)
}

func TestService_CheckPermission_grantsWhenDirectRoleBindingHasPermission(t *testing.T) {
	// Arrange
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
	allowed, err := svc.CheckPermission(ctx, projectA, alice, "application.view")

	// Assert
	if err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}
	if !allowed {
		t.Fatal("expected permission to be granted via direct role binding")
	}
}

func TestService_CheckPermission_deniesWhenNoRoleBindingMatches(t *testing.T) {
	// Arrange
	ctx := context.Background()
	svc := newTestService(
		map[string][]rbac.RoleBinding{},
		nil,
		nil,
		[]rbac.CatalogEntry{{PermissionKey: "application.view", BitIndex: 0}},
	)

	// Act
	allowed, err := svc.CheckPermission(ctx, projectA, alice, "application.view")

	// Assert
	if err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}
	if allowed {
		t.Fatal("expected permission to be denied when no role binding exists")
	}
}

func TestService_CheckPermission_grantsViaAncestorGroupMembership(t *testing.T) {
	// Arrange: alice is (transitively) a member of team-x, and team-x holds
	// the role binding directly - not alice.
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
	allowed, err := svc.CheckPermission(ctx, projectA, alice, "application.deploy")

	// Assert
	if err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}
	if !allowed {
		t.Fatal("expected permission to be granted via ancestor group's role binding")
	}
}

func TestService_CheckPermission_ignoresBindingsScopedToDifferentProject(t *testing.T) {
	// Arrange: alice's role binding exists, but scoped to project-b, not the
	// project-a being checked.
	ctx := context.Background()
	svc := newTestService(
		map[string][]rbac.RoleBinding{
			projectB: {{ProjectID: projectB, Principal: alice, RoleID: "role-viewer"}},
		},
		nil,
		map[string]repo.Role{
			"role-viewer": {ID: "role-viewer", Permissions: rbac.NewPermissionSet().WithBit(0)},
		},
		[]rbac.CatalogEntry{{PermissionKey: "application.view", BitIndex: 0}},
	)

	// Act
	allowed, err := svc.CheckPermission(ctx, projectA, alice, "application.view")

	// Assert
	if err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}
	if allowed {
		t.Fatal("expected permission scoped to a different project to not apply")
	}
}

func TestService_CheckPermission_unknownPermissionKeyReturnsErrorFailClosed(t *testing.T) {
	// Arrange: design doc 6.6 - any failure must be treated as deny by the
	// caller, so an unrecognized permission_key must surface as an error
	// rather than silently returning false.
	ctx := context.Background()
	svc := newTestService(nil, nil, nil, nil)

	// Act
	_, err := svc.CheckPermission(ctx, projectA, alice, "does.not.exist")

	// Assert
	if err == nil {
		t.Fatal("expected error for unknown permission_key")
	}
}

func TestService_CheckPermission_propagatesRepositoryErrors(t *testing.T) {
	// Arrange
	ctx := context.Background()
	svc := authz.NewService(
		&fakeRoleBindings{err: errors.New("db unreachable")},
		&fakeGroups{},
		&fakeRoles{},
		&fakePermissions{entries: []rbac.CatalogEntry{{PermissionKey: "application.view", BitIndex: 0}}},
	)

	// Act
	_, err := svc.CheckPermission(ctx, projectA, alice, "application.view")

	// Assert
	if err == nil {
		t.Fatal("expected repository error to propagate so the caller fails closed")
	}
}

func TestService_CheckPermission_propagatesDanglingRoleReferenceError(t *testing.T) {
	// Arrange: a role binding references a role_id that no longer exists
	// (e.g. deleted out from under it) - this must fail closed, not panic
	// or silently grant zero permissions.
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
	_, err := svc.CheckPermission(ctx, projectA, alice, "application.view")

	// Assert
	if err == nil {
		t.Fatal("expected error when a role binding references a nonexistent role")
	}
}

func TestService_ListEffectivePermissions_propagatesGroupResolutionErrors(t *testing.T) {
	// Arrange
	ctx := context.Background()
	svc := authz.NewService(
		&fakeRoleBindings{},
		&fakeGroups{err: errors.New("db unreachable")},
		&fakeRoles{},
		&fakePermissions{entries: []rbac.CatalogEntry{{PermissionKey: "application.view", BitIndex: 0}}},
	)

	// Act
	_, _, err := svc.ListEffectivePermissions(ctx, projectA, alice)

	// Assert
	if err == nil {
		t.Fatal("expected group-resolution error to propagate so the caller fails closed")
	}
}

func TestService_CheckPermissions_unknownPermissionKeyReturnsErrorFailClosed(t *testing.T) {
	// Arrange
	ctx := context.Background()
	svc := newTestService(nil, nil, nil, nil)

	// Act
	_, err := svc.CheckPermissions(ctx, projectA, alice, []string{"does.not.exist"})

	// Assert
	if err == nil {
		t.Fatal("expected error for unknown permission_key")
	}
}

func TestService_CheckPermissions_returnsPerKeyResults(t *testing.T) {
	// Arrange
	ctx := context.Background()
	svc := newTestService(
		map[string][]rbac.RoleBinding{
			projectA: {{ProjectID: projectA, Principal: alice, RoleID: "role-viewer"}},
		},
		nil,
		map[string]repo.Role{
			"role-viewer": {ID: "role-viewer", Permissions: rbac.NewPermissionSet().WithBit(0)},
		},
		[]rbac.CatalogEntry{
			{PermissionKey: "application.view", BitIndex: 0},
			{PermissionKey: "application.deploy", BitIndex: 1},
		},
	)

	// Act
	got, err := svc.CheckPermissions(ctx, projectA, alice, []string{"application.view", "application.deploy"})

	// Assert
	if err != nil {
		t.Fatalf("CheckPermissions: %v", err)
	}
	want := map[string]bool{"application.view": true, "application.deploy": false}
	if len(got) != len(want) || got["application.view"] != want["application.view"] || got["application.deploy"] != want["application.deploy"] {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestService_ListEffectivePermissions_returnsSortedKeysFromAllMatchingBindings(t *testing.T) {
	// Arrange: alice has a direct binding to role-viewer and, via team-x, an
	// indirect binding to role-editor. The result must union both.
	ctx := context.Background()
	svc := newTestService(
		map[string][]rbac.RoleBinding{
			projectA: {
				{ProjectID: projectA, Principal: alice, RoleID: "role-viewer"},
				{ProjectID: projectA, Principal: teamX, RoleID: "role-editor"},
			},
		},
		map[rbac.Principal][]string{alice: {"team-x"}},
		map[string]repo.Role{
			"role-viewer": {ID: "role-viewer", Permissions: rbac.NewPermissionSet().WithBit(0)},
			"role-editor": {ID: "role-editor", Permissions: rbac.NewPermissionSet().WithBit(1)},
		},
		[]rbac.CatalogEntry{
			{PermissionKey: "application.view", BitIndex: 0},
			{PermissionKey: "application.deploy", BitIndex: 1},
		},
	)

	// Act
	keys, _, err := svc.ListEffectivePermissions(ctx, projectA, alice)

	// Assert
	if err != nil {
		t.Fatalf("ListEffectivePermissions: %v", err)
	}
	want := []string{"application.deploy", "application.view"}
	if len(keys) != len(want) || keys[0] != want[0] || keys[1] != want[1] {
		t.Fatalf("unexpected keys: %v", keys)
	}
}
