package iam_test

import (
	"context"
	"strings"
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeRoleBindingAdmin struct {
	iamv1.UnimplementedIamAdminServiceServer

	created      *iamv1.RoleBinding
	deletedID    string
	gotProjectID string
}

func (f *fakeRoleBindingAdmin) CreateRoleBinding(ctx context.Context, req *iamv1.CreateRoleBindingRequest) (*iamv1.RoleBinding, error) {
	f.created = &iamv1.RoleBinding{RoleBindingId: "rb-1", ProjectId: req.ProjectId, Principal: req.Principal, RoleId: req.RoleId}
	return f.created, nil
}

func (f *fakeRoleBindingAdmin) DeleteRoleBinding(ctx context.Context, req *iamv1.DeleteRoleBindingRequest) (*iamv1.DeleteRoleBindingResponse, error) {
	f.deletedID = req.RoleBindingId
	return &iamv1.DeleteRoleBindingResponse{}, nil
}

func (f *fakeRoleBindingAdmin) ListRoleBindings(ctx context.Context, req *iamv1.ListRoleBindingsRequest) (*iamv1.ListRoleBindingsResponse, error) {
	f.gotProjectID = req.ProjectId
	return &iamv1.ListRoleBindingsResponse{RoleBindings: []*iamv1.RoleBinding{
		{RoleBindingId: "rb-1", ProjectId: req.ProjectId, Principal: &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "user-1"}, RoleId: "role-1"},
	}}, nil
}

func TestRoleBindingsCreate_BindsPrincipalToRole(t *testing.T) {
	// Arrange
	fake := &fakeRoleBindingAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "role-bindings", "create",
		"--project", "proj-1", "--principal-type", "service_account", "--principal-id", "sa-1", "--role", "role-1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.created == nil || fake.created.RoleId != "role-1" || fake.created.Principal.PrincipalId != "sa-1" {
		t.Errorf("CreateRoleBinding got %+v, want role-1/sa-1", fake.created)
	}
	if !strings.Contains(stdout.String(), "rb-1") {
		t.Errorf("output = %q, want the new binding's id", stdout.String())
	}
}

func TestRoleBindingsCreate_RequiresAllFlags(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeRoleBindingAdmin{}, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "role-bindings", "create", "--project", "proj-1")

	// Assert
	if err == nil {
		t.Fatal("create without --principal-type/--principal-id/--role: want error, got nil")
	}
}

func TestRoleBindingsDelete_DeletesNonInteractively(t *testing.T) {
	// Arrange
	fake := &fakeRoleBindingAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "role-bindings", "delete", "rb-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}
	if fake.deletedID != "rb-1" {
		t.Errorf("DeleteRoleBinding id = %q, want rb-1", fake.deletedID)
	}
}

func TestRoleBindingsList_RendersPrincipalAndRole(t *testing.T) {
	// Arrange
	fake := &fakeRoleBindingAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "role-bindings", "list", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}
	if fake.gotProjectID != "proj-1" {
		t.Errorf("ListRoleBindings saw project_id = %q, want proj-1", fake.gotProjectID)
	}
	out := stdout.String()
	if !strings.Contains(out, "user-1") || !strings.Contains(out, "role-1") || !strings.Contains(out, "user") {
		t.Errorf("output = %q, want the binding's principal type/id and role", out)
	}
}
