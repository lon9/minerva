package iam_test

import (
	"context"
	"strings"
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeGroupAdmin struct {
	iamv1.UnimplementedIamAdminServiceServer

	created      *iamv1.Group
	group        *iamv1.Group
	gotProjectID string
	deletedID    string
	addedMember  *iamv1.Principal
	addedGroupID string
	removed      *iamv1.Principal
	members      []*iamv1.Principal
}

func (f *fakeGroupAdmin) CreateGroup(ctx context.Context, req *iamv1.CreateGroupRequest) (*iamv1.Group, error) {
	f.created = &iamv1.Group{GroupId: "grp-1", ProjectId: req.ProjectId, Name: req.Name}
	return f.created, nil
}

func (f *fakeGroupAdmin) GetGroup(ctx context.Context, req *iamv1.GetGroupRequest) (*iamv1.Group, error) {
	return f.group, nil
}

func (f *fakeGroupAdmin) ListGroups(ctx context.Context, req *iamv1.ListGroupsRequest) (*iamv1.ListGroupsResponse, error) {
	f.gotProjectID = req.ProjectId
	return &iamv1.ListGroupsResponse{Groups: []*iamv1.Group{{GroupId: "grp-1", ProjectId: req.ProjectId, Name: "team-a"}}}, nil
}

func (f *fakeGroupAdmin) DeleteGroup(ctx context.Context, req *iamv1.DeleteGroupRequest) (*iamv1.DeleteGroupResponse, error) {
	f.deletedID = req.GroupId
	return &iamv1.DeleteGroupResponse{}, nil
}

func (f *fakeGroupAdmin) AddGroupMember(ctx context.Context, req *iamv1.AddGroupMemberRequest) (*iamv1.AddGroupMemberResponse, error) {
	f.addedGroupID = req.GroupId
	f.addedMember = req.Member
	return &iamv1.AddGroupMemberResponse{}, nil
}

func (f *fakeGroupAdmin) RemoveGroupMember(ctx context.Context, req *iamv1.RemoveGroupMemberRequest) (*iamv1.RemoveGroupMemberResponse, error) {
	f.removed = req.Member
	return &iamv1.RemoveGroupMemberResponse{}, nil
}

func (f *fakeGroupAdmin) ListGroupMembers(ctx context.Context, req *iamv1.ListGroupMembersRequest) (*iamv1.ListGroupMembersResponse, error) {
	return &iamv1.ListGroupMembersResponse{Members: f.members}, nil
}

func TestGroupsCreate_CreatesGroup(t *testing.T) {
	// Arrange
	fake := &fakeGroupAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "groups", "create", "--project", "proj-1", "--name", "team-a")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.created == nil || fake.created.Name != "team-a" {
		t.Errorf("CreateGroup got %+v, want name team-a", fake.created)
	}
	if !strings.Contains(stdout.String(), "grp-1") {
		t.Errorf("output = %q, want the new group's id", stdout.String())
	}
}

func TestGroupsGet_PrintsGroup(t *testing.T) {
	// Arrange
	fake := &fakeGroupAdmin{group: &iamv1.Group{GroupId: "grp-1", Name: "team-a"}}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "groups", "get", "grp-1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}
	if !strings.Contains(stdout.String(), "team-a") {
		t.Errorf("output = %q, want the group's name", stdout.String())
	}
}

func TestGroupsList_RendersResults(t *testing.T) {
	// Arrange
	fake := &fakeGroupAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "groups", "list", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}
	if fake.gotProjectID != "proj-1" {
		t.Errorf("ListGroups saw project_id = %q, want proj-1", fake.gotProjectID)
	}
	if !strings.Contains(stdout.String(), "team-a") {
		t.Errorf("output = %q, want the group listed", stdout.String())
	}
}

func TestGroupsDelete_DeletesNonInteractively(t *testing.T) {
	// Arrange
	fake := &fakeGroupAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "groups", "delete", "grp-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}
	if fake.deletedID != "grp-1" {
		t.Errorf("DeleteGroup id = %q, want grp-1", fake.deletedID)
	}
}

func TestGroupsAddMember_ParsesPrincipalFlags(t *testing.T) {
	// Arrange
	fake := &fakeGroupAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "groups", "add-member", "grp-1", "--principal-type", "user", "--principal-id", "user-1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.addedGroupID != "grp-1" {
		t.Errorf("AddGroupMember group_id = %q, want grp-1", fake.addedGroupID)
	}
	if fake.addedMember == nil || fake.addedMember.PrincipalType != iamv1.PrincipalType_PRINCIPAL_TYPE_USER || fake.addedMember.PrincipalId != "user-1" {
		t.Errorf("AddGroupMember member = %+v, want type USER id user-1", fake.addedMember)
	}
}

func TestGroupsAddMember_UnknownPrincipalTypeFails(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeGroupAdmin{}, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "groups", "add-member", "grp-1", "--principal-type", "robot", "--principal-id", "x")

	// Assert
	if err == nil {
		t.Fatal("add-member with an unknown --principal-type: want error, got nil")
	}
}

func TestGroupsRemoveMember_ParsesPrincipalFlags(t *testing.T) {
	// Arrange
	fake := &fakeGroupAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "groups", "remove-member", "grp-1", "--principal-type", "group", "--principal-id", "grp-2")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.removed == nil || fake.removed.PrincipalType != iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP || fake.removed.PrincipalId != "grp-2" {
		t.Errorf("RemoveGroupMember member = %+v, want type GROUP id grp-2", fake.removed)
	}
}

func TestGroupsListMembers_RendersPrincipals(t *testing.T) {
	// Arrange
	fake := &fakeGroupAdmin{members: []*iamv1.Principal{
		{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, PrincipalId: "sa-1"},
	}}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "groups", "list-members", "grp-1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}
	if !strings.Contains(stdout.String(), "sa-1") || !strings.Contains(stdout.String(), "service_account") {
		t.Errorf("output = %q, want the member's type and id", stdout.String())
	}
}
