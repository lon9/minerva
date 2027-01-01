package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/admin"
)

const internalProjectIDForTest = "00000000-0000-0000-0000-000000000000"

func TestInternalProjectAdminService_Grant_ResolvesAdminRoleAndCreatesBindingOnTheInternalProject(t *testing.T) {
	// Arrange
	catalog := &fakeCatalogService{getRoleByNameResult: repo.Role{ID: "admin-role-1", Name: "strategos", Permissions: rbac.NewPermissionSet().WithBit(0)}}
	bindings := &fakePlatformRoleBindingCreator{createID: "binding-1"}
	s := admin.NewInternalProjectAdminService(catalog, bindings, internalProjectIDForTest)

	// Act
	err := s.Grant(context.Background(), "user-1")

	// Assert
	if err != nil {
		t.Fatalf("Grant: %v", err)
	}
	wantBinding := rbac.RoleBinding{ProjectID: internalProjectIDForTest, Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "user-1"}, RoleID: "admin-role-1"}
	if bindings.gotCreateArg != wantBinding {
		t.Fatalf("Create called with %+v, want %+v", bindings.gotCreateArg, wantBinding)
	}
}

func TestInternalProjectAdminService_Grant_TreatsAnAlreadyExistingBindingAsSuccess(t *testing.T) {
	// Arrange: every login re-attempts the grant (design doc 10.4's
	// "idempotent, safe to call on every login" shape) - a second login
	// hits role_bindings' UNIQUE(project_id, principal_type, principal_id,
	// role_id) constraint, and that must not surface as a failure.
	catalog := &fakeCatalogService{getRoleByNameResult: repo.Role{ID: "admin-role-1", Name: "strategos", Permissions: rbac.NewPermissionSet().WithBit(0)}}
	bindings := &fakePlatformRoleBindingCreator{err: repo.ErrRoleBindingAlreadyExists}
	s := admin.NewInternalProjectAdminService(catalog, bindings, internalProjectIDForTest)

	// Act
	err := s.Grant(context.Background(), "user-1")

	// Assert
	if err != nil {
		t.Fatalf("Grant: %v, want nil (already-granted is not a failure)", err)
	}
}

func TestInternalProjectAdminService_Grant_PropagatesOtherCreateErrors(t *testing.T) {
	// Arrange
	wantErr := errors.New("db unavailable")
	catalog := &fakeCatalogService{getRoleByNameResult: repo.Role{ID: "admin-role-1", Name: "strategos", Permissions: rbac.NewPermissionSet().WithBit(0)}}
	bindings := &fakePlatformRoleBindingCreator{err: wantErr}
	s := admin.NewInternalProjectAdminService(catalog, bindings, internalProjectIDForTest)

	// Act
	err := s.Grant(context.Background(), "user-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("Grant error = %v, want %v", err, wantErr)
	}
}

func TestInternalProjectAdminService_Grant_PropagatesAdminRoleNotSeeded(t *testing.T) {
	// Arrange: the "strategos" basic role exists (migration-seeded) but
	// nobody has run SeedIAMPermissions yet - same fail-closed refusal
	// GrantProjectAdminRole makes (ADR-0031), so a login during that window
	// does not silently create a toothless binding.
	catalog := &fakeCatalogService{getRoleByNameResult: repo.Role{ID: "admin-role-1", Name: "strategos"}}
	bindings := &fakePlatformRoleBindingCreator{createID: "binding-1"}
	s := admin.NewInternalProjectAdminService(catalog, bindings, internalProjectIDForTest)

	// Act
	err := s.Grant(context.Background(), "user-1")

	// Assert
	if !errors.Is(err, admin.ErrAdminRoleNotSeeded) {
		t.Fatalf("Grant error = %v, want %v", err, admin.ErrAdminRoleNotSeeded)
	}
	if bindings.gotCreateArg != (rbac.RoleBinding{}) {
		t.Fatalf("expected Create not to be called, but got %+v", bindings.gotCreateArg)
	}
}
