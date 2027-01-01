package organization_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
)

type fakeMemberServer struct {
	organizationv1.UnimplementedOrganizationServiceServer

	added         *organizationv1.OrganizationMember
	removedID     string
	removeErr     error
	addErr        error
	membersToList []*organizationv1.OrganizationMember
	orgs          []*organizationv1.Organization
}

func (f *fakeMemberServer) ListOrganizations(ctx context.Context, req *organizationv1.ListOrganizationsRequest) (*organizationv1.ListOrganizationsResponse, error) {
	return &organizationv1.ListOrganizationsResponse{Organizations: f.orgs}, nil
}

func (f *fakeMemberServer) AddMember(ctx context.Context, req *organizationv1.AddMemberRequest) (*organizationv1.OrganizationMember, error) {
	if f.addErr != nil {
		return nil, f.addErr
	}
	f.added = &organizationv1.OrganizationMember{OrganizationId: req.OrganizationId, PrincipalId: req.PrincipalId, Role: req.Role}
	return f.added, nil
}

func (f *fakeMemberServer) RemoveMember(ctx context.Context, req *organizationv1.RemoveMemberRequest) (*organizationv1.RemoveMemberResponse, error) {
	if f.removeErr != nil {
		return nil, f.removeErr
	}
	f.removedID = req.PrincipalId
	return &organizationv1.RemoveMemberResponse{}, nil
}

func (f *fakeMemberServer) ListMembers(ctx context.Context, req *organizationv1.ListMembersRequest) (*organizationv1.ListMembersResponse, error) {
	return &organizationv1.ListMembersResponse{Members: f.membersToList}, nil
}

func TestMembersAdd_AddsMember(t *testing.T) {
	// Arrange
	fake := &fakeMemberServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execOrganizationCommand(t, f, stdout, "organizations", "members", "add", "--organization", orgID, "--principal", "user-1", "--role", "member")

	// Assert
	if err != nil {
		t.Fatalf("execOrganizationCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.added == nil || fake.added.OrganizationId != orgID || fake.added.PrincipalId != "user-1" || fake.added.Role != "member" {
		t.Errorf("AddMember got %+v, want orgID/user-1/member", fake.added)
	}
}

func TestMembersAdd_PropagatesError(t *testing.T) {
	// Arrange
	fake := &fakeMemberServer{addErr: status.Error(codes.AlreadyExists, "already a member")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execOrganizationCommand(t, f, stdout, "organizations", "members", "add", "--organization", orgID, "--principal", "user-1", "--role", "member")

	// Assert
	if err == nil {
		t.Fatal("execOrganizationCommand(members add, already exists): want error, got nil")
	}
}

func TestMembersList_RendersResults(t *testing.T) {
	// Arrange
	fake := &fakeMemberServer{membersToList: []*organizationv1.OrganizationMember{{OrganizationId: orgID, PrincipalId: "user-1", Role: "owner"}}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execOrganizationCommand(t, f, stdout, "organizations", "members", "list", "--organization", orgID)

	// Assert
	if err != nil {
		t.Fatalf("execOrganizationCommand: %v", err)
	}
	if !strings.Contains(stdout.String(), "user-1") {
		t.Errorf("output = %q, want the member listed", stdout.String())
	}
}

func TestMembersRemove_RemovesNonInteractively(t *testing.T) {
	// Arrange
	fake := &fakeMemberServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execOrganizationCommand(t, f, stdout, "organizations", "members", "remove", "--organization", orgID, "--principal", "user-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("execOrganizationCommand: %v", err)
	}
	if fake.removedID != "user-1" {
		t.Errorf("RemoveMember principal = %q, want user-1", fake.removedID)
	}
}

func TestMembersRemove_PropagatesError(t *testing.T) {
	// Arrange
	fake := &fakeMemberServer{removeErr: status.Error(codes.FailedPrecondition, "last owner")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execOrganizationCommand(t, f, stdout, "organizations", "members", "remove", "--organization", orgID, "--principal", "user-1", "--yes")

	// Assert
	if err == nil {
		t.Fatal("execOrganizationCommand(members remove, last owner): want error, got nil")
	}
}

func TestMembersAdd_ResolvesAnOrganizationName(t *testing.T) {
	// Arrange
	fake := &fakeMemberServer{orgs: []*organizationv1.Organization{{OrganizationId: orgID, Name: "acme"}}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execOrganizationCommand(t, f, stdout, "organizations", "members", "add", "--organization", "acme", "--principal", "user-1", "--role", "member")

	// Assert
	if err != nil {
		t.Fatalf("execOrganizationCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.added == nil || fake.added.OrganizationId != orgID {
		t.Errorf("AddMember got %+v, want the id of the Organization named acme", fake.added)
	}
}

func TestMembersList_RejectsAnUnknownOrganizationName(t *testing.T) {
	// Arrange
	fake := &fakeMemberServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execOrganizationCommand(t, f, stdout, "organizations", "members", "list", "--organization", "nope")

	// Assert
	if err == nil || !strings.Contains(err.Error(), `no Organization named "nope"`) {
		t.Fatalf("execOrganizationCommand(unknown name) error = %v, want no Organization named \"nope\"", err)
	}
}
