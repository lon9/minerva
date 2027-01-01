package iam_test

import (
	"context"
	"strings"
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeUserAdmin struct {
	iamv1.UnimplementedIamAdminServiceServer

	currentUser *iamv1.User

	listOrganizationID string
}

func (f *fakeUserAdmin) GetCurrentUser(ctx context.Context, req *iamv1.GetCurrentUserRequest) (*iamv1.User, error) {
	return f.currentUser, nil
}

func (f *fakeUserAdmin) ListUsers(ctx context.Context, req *iamv1.ListUsersRequest) (*iamv1.ListUsersResponse, error) {
	f.listOrganizationID = req.GetOrganizationId()
	return &iamv1.ListUsersResponse{Users: []*iamv1.User{
		{UserId: "user-1", Email: "one@example.com"},
		{UserId: "user-2", Email: "two@example.com"},
	}}, nil
}

func TestUsersList_RendersAllUsers(t *testing.T) {
	// Arrange
	fake := &fakeUserAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "users", "list", "--organization", "org-1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}
	if fake.listOrganizationID != "org-1" {
		t.Errorf("ListUsers organization_id = %q, want org-1", fake.listOrganizationID)
	}
	out := stdout.String()
	if !strings.Contains(out, "one@example.com") || !strings.Contains(out, "two@example.com") {
		t.Errorf("output = %q, want both users listed", out)
	}
}

func TestUsersList_RequiresAnOrganization(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeUserAdmin{}, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "users", "list")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "organization") {
		t.Fatalf("err = %v, want a missing --organization flag error", err)
	}
}

func TestWhoami_PrintsCurrentUser(t *testing.T) {
	// Arrange
	fake := &fakeUserAdmin{currentUser: &iamv1.User{UserId: "user-1", Email: "me@example.com"}}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "whoami")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}
	if !strings.Contains(stdout.String(), "me@example.com") {
		t.Errorf("output = %q, want the caller's own email", stdout.String())
	}
}
