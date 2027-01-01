package iam_test

import (
	"context"
	"strings"
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeRoleAdmin struct {
	iamv1.UnimplementedIamAdminServiceServer

	created       *iamv1.Role
	updated       *iamv1.Role
	updatedID     string
	deletedID     string
	role          *iamv1.Role
	gotProjectID  string
	sawProjectSet bool
}

func (f *fakeRoleAdmin) CreateCustomRole(ctx context.Context, req *iamv1.CreateCustomRoleRequest) (*iamv1.Role, error) {
	f.created = &iamv1.Role{RoleId: "role-1", Type: iamv1.RoleType_ROLE_TYPE_CUSTOM, ProjectId: req.ProjectId, Name: req.Name, PermissionKeys: req.PermissionKeys}
	return f.created, nil
}

func (f *fakeRoleAdmin) UpdateCustomRole(ctx context.Context, req *iamv1.UpdateCustomRoleRequest) (*iamv1.Role, error) {
	f.updatedID = req.RoleId
	f.updated = &iamv1.Role{RoleId: req.RoleId, Name: req.GetResource().GetName(), PermissionKeys: req.GetResource().GetPermissionKeys(), Etag: req.GetResource().GetEtag()}
	return f.updated, nil
}

func (f *fakeRoleAdmin) DeleteCustomRole(ctx context.Context, req *iamv1.DeleteCustomRoleRequest) (*iamv1.DeleteCustomRoleResponse, error) {
	f.deletedID = req.RoleId
	return &iamv1.DeleteCustomRoleResponse{}, nil
}

func (f *fakeRoleAdmin) GetRole(ctx context.Context, req *iamv1.GetRoleRequest) (*iamv1.Role, error) {
	if f.role == nil {
		return &iamv1.Role{RoleId: req.RoleId, Etag: "e1"}, nil
	}
	return f.role, nil
}

func (f *fakeRoleAdmin) ListRoles(ctx context.Context, req *iamv1.ListRolesRequest) (*iamv1.ListRolesResponse, error) {
	f.gotProjectID = req.ProjectId
	f.sawProjectSet = true
	return &iamv1.ListRolesResponse{Roles: []*iamv1.Role{
		{RoleId: "role-1", Type: iamv1.RoleType_ROLE_TYPE_BASIC, Name: "viewer", PermissionKeys: []string{"iam.viewer"}},
	}}, nil
}

func TestRolesCreate_PassesPermissionKeys(t *testing.T) {
	// Arrange
	fake := &fakeRoleAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "roles", "create", "--project", "proj-1", "--name", "deployer",
		"--permission", "application.deploy", "--permission", "application.rollback")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.created == nil || len(fake.created.PermissionKeys) != 2 {
		t.Fatalf("CreateCustomRole got %+v, want 2 permission keys", fake.created)
	}
	if !strings.Contains(stdout.String(), "role-1") {
		t.Errorf("output = %q, want the new role's id", stdout.String())
	}
}

func TestRolesUpdate_ReplacesNameAndPermissions(t *testing.T) {
	// Arrange
	fake := &fakeRoleAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "roles", "update", "role-1", "--name", "deployer-v2", "--permission", "application.deploy")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.updatedID != "role-1" || fake.updated.Name != "deployer-v2" || fake.updated.Etag != "e1" {
		t.Errorf("UpdateCustomRole got id %q name %q, want role-1/deployer-v2", fake.updatedID, fake.updated.Name)
	}
}

func TestRolesDelete_DeletesNonInteractively(t *testing.T) {
	// Arrange
	fake := &fakeRoleAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "roles", "delete", "role-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}
	if fake.deletedID != "role-1" {
		t.Errorf("DeleteCustomRole id = %q, want role-1", fake.deletedID)
	}
}

func TestRolesGet_PrintsRole(t *testing.T) {
	// Arrange
	fake := &fakeRoleAdmin{role: &iamv1.Role{RoleId: "role-1", Name: "viewer", Type: iamv1.RoleType_ROLE_TYPE_BASIC}}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "roles", "get", "role-1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}
	if !strings.Contains(stdout.String(), "viewer") {
		t.Errorf("output = %q, want the role's name", stdout.String())
	}
}

func TestRolesList_WithoutProjectListsGlobalRolesOnly(t *testing.T) {
	// Arrange
	fake := &fakeRoleAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "roles", "list")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.gotProjectID != "" {
		t.Errorf("ListRoles saw project_id = %q, want empty (global roles only)", fake.gotProjectID)
	}
	if !strings.Contains(stdout.String(), "viewer") {
		t.Errorf("output = %q, want the listed role", stdout.String())
	}
}

func TestRolesList_WithProjectIncludesCustomRoles(t *testing.T) {
	// Arrange
	fake := &fakeRoleAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "roles", "list", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}
	if fake.gotProjectID != "proj-1" {
		t.Errorf("ListRoles saw project_id = %q, want proj-1", fake.gotProjectID)
	}
}
