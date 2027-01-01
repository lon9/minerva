package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakeGroupService is an in-memory double for the subset of
// *admin.GroupService the Connect handler needs.
type fakeGroupService struct {
	err error

	createGroup   repo.Group
	gotCreateProj string
	gotCreateName string

	getGroup repo.Group
	gotGetID string

	listResult    []repo.Group
	listNextToken string

	gotDeleteID string
}

func (f *fakeGroupService) Create(_ context.Context, projectID, name string) (repo.Group, error) {
	f.gotCreateProj, f.gotCreateName = projectID, name
	if f.err != nil {
		return repo.Group{}, f.err
	}
	return f.createGroup, nil
}

func (f *fakeGroupService) Get(_ context.Context, id string) (repo.Group, error) {
	f.gotGetID = id
	if f.err != nil {
		return repo.Group{}, f.err
	}
	return f.getGroup, nil
}

func (f *fakeGroupService) List(_ context.Context, _ string, _ int, _ string) ([]repo.Group, string, error) {
	if f.err != nil {
		return nil, "", f.err
	}
	return f.listResult, f.listNextToken, nil
}

func (f *fakeGroupService) Delete(_ context.Context, id string) error {
	f.gotDeleteID = id
	return f.err
}

// fakeGroupMembershipConnectService is an in-memory double for the subset of
// *admin.GroupMembershipService the Connect handler needs.
type fakeGroupMembershipConnectService struct {
	err error

	gotAddGroupID string
	gotAddMember  rbac.Principal

	gotRemoveGroupID string
	gotRemoveMember  rbac.Principal

	listMembersResult    []rbac.Principal
	listMembersNextToken string
	gotListGroupID       string
}

func (f *fakeGroupMembershipConnectService) AddMember(_ context.Context, groupID string, member rbac.Principal) error {
	f.gotAddGroupID, f.gotAddMember = groupID, member
	return f.err
}

func (f *fakeGroupMembershipConnectService) RemoveMember(_ context.Context, groupID string, member rbac.Principal) error {
	f.gotRemoveGroupID, f.gotRemoveMember = groupID, member
	return f.err
}

func (f *fakeGroupMembershipConnectService) ListMembers(_ context.Context, groupID string, _ int, _ string) ([]rbac.Principal, string, error) {
	f.gotListGroupID = groupID
	if f.err != nil {
		return nil, "", f.err
	}
	return f.listMembersResult, f.listMembersNextToken, nil
}

func newGroupTestServer(groups *fakeGroupService, members *fakeGroupMembershipConnectService, authz *fakePermissionChecker) *admin.Server {
	return admin.NewServer(nil, nil, groups, members, nil, nil, nil, nil, authz)
}

func TestServer_CreateGroup_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	groups := &fakeGroupService{createGroup: repo.Group{ID: "group-1", ProjectID: "proj-1", Name: "platform-team"}}
	authz := newAllowAllPermissionChecker()
	s := newGroupTestServer(groups, &fakeGroupMembershipConnectService{}, authz)

	// Act
	resp, err := s.CreateGroup(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.CreateGroupRequest{ProjectId: "proj-1", Name: "platform-team"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	if groups.gotCreateProj != "proj-1" || groups.gotCreateName != "platform-team" {
		t.Fatalf("Create called with (%q, %q), want (proj-1, platform-team)", groups.gotCreateProj, groups.gotCreateName)
	}
	if resp.GetGroupId() != "group-1" {
		t.Fatalf("resp.Id = %q, want group-1", resp.GetGroupId())
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionGroupCreate {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionGroupCreate)
	}
}

func TestServer_CreateGroup_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	groups := &fakeGroupService{createGroup: repo.Group{ID: "group-1"}}
	s := newGroupTestServer(groups, &fakeGroupMembershipConnectService{}, newDenyAllPermissionChecker())

	// Act
	_, err := s.CreateGroup(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.CreateGroupRequest{ProjectId: "proj-1", Name: "platform-team"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if groups.gotCreateProj != "" {
		t.Fatalf("expected Create not to be called, but project_id was %q", groups.gotCreateProj)
	}
}

func TestServer_GetGroup_MapsNotFoundToConnectCodeNotFound(t *testing.T) {
	// Arrange
	groups := &fakeGroupService{err: repo.ErrNotFound}
	s := newGroupTestServer(groups, &fakeGroupMembershipConnectService{}, newAllowAllPermissionChecker())

	// Act
	_, err := s.GetGroup(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.GetGroupRequest{GroupId: "missing"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeNotFound {
		t.Fatalf("err = %v, want a connect.Error with CodeNotFound", err)
	}
}

func TestServer_GetGroup_ChecksReadPermissionAgainstTheGroupsProject(t *testing.T) {
	// Arrange
	groups := &fakeGroupService{getGroup: repo.Group{ID: "group-1", ProjectID: "proj-1"}}
	authz := newAllowAllPermissionChecker()
	s := newGroupTestServer(groups, &fakeGroupMembershipConnectService{}, authz)

	// Act
	resp, err := s.GetGroup(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.GetGroupRequest{GroupId: "group-1"})))

	// Assert
	if err != nil {
		t.Fatalf("GetGroup: %v", err)
	}
	if resp.GetGroupId() != "group-1" {
		t.Fatalf("resp.Id = %q, want group-1", resp.GetGroupId())
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionGroupRead {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionGroupRead)
	}
}

func TestServer_GetGroup_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	groups := &fakeGroupService{getGroup: repo.Group{ID: "group-1", ProjectID: "proj-1"}}
	s := newGroupTestServer(groups, &fakeGroupMembershipConnectService{}, newDenyAllPermissionChecker())

	// Act
	_, err := s.GetGroup(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.GetGroupRequest{GroupId: "group-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
}

func TestServer_ListGroups_TranslatesResponse(t *testing.T) {
	// Arrange
	groups := &fakeGroupService{listResult: []repo.Group{{ID: "g1"}, {ID: "g2"}}, listNextToken: "next"}
	authz := newAllowAllPermissionChecker()
	s := newGroupTestServer(groups, &fakeGroupMembershipConnectService{}, authz)

	// Act
	resp, err := s.ListGroups(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ListGroupsRequest{ProjectId: "proj-1"})))

	// Assert
	if err != nil {
		t.Fatalf("ListGroups: %v", err)
	}
	if len(resp.GetGroups()) != 2 || resp.GetNextPageToken() != "next" {
		t.Fatalf("resp = %+v, want 2 groups and next_page_token=next", resp)
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionGroupRead {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionGroupRead)
	}
}

func TestServer_ListGroups_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	groups := &fakeGroupService{listResult: []repo.Group{{ID: "g1"}}}
	s := newGroupTestServer(groups, &fakeGroupMembershipConnectService{}, newDenyAllPermissionChecker())

	// Act
	_, err := s.ListGroups(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ListGroupsRequest{ProjectId: "proj-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
}

func TestServer_DeleteGroup_TranslatesRequest(t *testing.T) {
	// Arrange
	groups := &fakeGroupService{getGroup: repo.Group{ID: "group-1", ProjectID: "proj-1"}}
	authz := newAllowAllPermissionChecker()
	s := newGroupTestServer(groups, &fakeGroupMembershipConnectService{}, authz)

	// Act
	_, err := s.DeleteGroup(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteGroupRequest{GroupId: "group-1"})))

	// Assert
	if err != nil {
		t.Fatalf("DeleteGroup: %v", err)
	}
	if groups.gotDeleteID != "group-1" {
		t.Fatalf("Delete called with %q, want group-1", groups.gotDeleteID)
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionGroupDelete {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionGroupDelete)
	}
}

func TestServer_DeleteGroup_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	groups := &fakeGroupService{getGroup: repo.Group{ID: "group-1", ProjectID: "proj-1"}}
	s := newGroupTestServer(groups, &fakeGroupMembershipConnectService{}, newDenyAllPermissionChecker())

	// Act
	_, err := s.DeleteGroup(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteGroupRequest{GroupId: "group-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if groups.gotDeleteID != "" {
		t.Fatalf("expected Delete not to be called, but it was called with %q", groups.gotDeleteID)
	}
}

func TestServer_AddGroupMember_TranslatesPrincipal(t *testing.T) {
	// Arrange
	members := &fakeGroupMembershipConnectService{}
	groups := &fakeGroupService{getGroup: repo.Group{ID: "group-1", ProjectID: "proj-1"}}
	authz := newAllowAllPermissionChecker()
	s := newGroupTestServer(groups, members, authz)

	// Act
	_, err := s.AddGroupMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.AddGroupMemberRequest{
		GroupId: "group-1",
		Member:  &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, PrincipalId: "sa-1"},
	})))

	// Assert
	if err != nil {
		t.Fatalf("AddGroupMember: %v", err)
	}
	want := rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-1"}
	if members.gotAddGroupID != "group-1" || members.gotAddMember != want {
		t.Fatalf("AddMember called with (%q, %+v), want (group-1, %+v)", members.gotAddGroupID, members.gotAddMember, want)
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionGroupMemberCreate {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionGroupMemberCreate)
	}
}

func TestServer_AddGroupMember_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	members := &fakeGroupMembershipConnectService{}
	groups := &fakeGroupService{getGroup: repo.Group{ID: "group-1", ProjectID: "proj-1"}}
	s := newGroupTestServer(groups, members, newDenyAllPermissionChecker())

	// Act
	_, err := s.AddGroupMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.AddGroupMemberRequest{
		GroupId: "group-1",
		Member:  &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, PrincipalId: "sa-1"},
	})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if members.gotAddGroupID != "" {
		t.Fatalf("expected AddMember not to be called, but it was called with %q", members.gotAddGroupID)
	}
}

func TestServer_RemoveGroupMember_TranslatesPrincipal(t *testing.T) {
	// Arrange
	members := &fakeGroupMembershipConnectService{}
	groups := &fakeGroupService{getGroup: repo.Group{ID: "group-1", ProjectID: "proj-1"}}
	authz := newAllowAllPermissionChecker()
	s := newGroupTestServer(groups, members, authz)

	// Act
	_, err := s.RemoveGroupMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.RemoveGroupMemberRequest{
		GroupId: "group-1",
		Member:  &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "alice"},
	})))

	// Assert
	if err != nil {
		t.Fatalf("RemoveGroupMember: %v", err)
	}
	want := rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}
	if members.gotRemoveGroupID != "group-1" || members.gotRemoveMember != want {
		t.Fatalf("RemoveMember called with (%q, %+v), want (group-1, %+v)", members.gotRemoveGroupID, members.gotRemoveMember, want)
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionGroupMemberDelete {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionGroupMemberDelete)
	}
}

func TestServer_ListGroupMembers_TranslatesResponse(t *testing.T) {
	// Arrange
	members := &fakeGroupMembershipConnectService{
		listMembersResult:    []rbac.Principal{{Type: rbac.PrincipalUser, ID: "alice"}, {Type: rbac.PrincipalGroup, ID: "group-2"}},
		listMembersNextToken: "2",
	}
	groups := &fakeGroupService{getGroup: repo.Group{ID: "group-1", ProjectID: "proj-1"}}
	authz := newAllowAllPermissionChecker()
	s := newGroupTestServer(groups, members, authz)

	// Act
	resp, err := s.ListGroupMembers(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ListGroupMembersRequest{GroupId: "group-1"})))

	// Assert
	if err != nil {
		t.Fatalf("ListGroupMembers: %v", err)
	}
	if members.gotListGroupID != "group-1" {
		t.Fatalf("ListMembers called with %q, want group-1", members.gotListGroupID)
	}
	if len(resp.GetMembers()) != 2 || resp.GetNextPageToken() != "2" {
		t.Fatalf("resp = %+v, want 2 members and next_page_token=2", resp)
	}
	if resp.GetMembers()[1].GetPrincipalType() != iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP || resp.GetMembers()[1].GetPrincipalId() != "group-2" {
		t.Fatalf("members[1] = %+v, want type=GROUP id=group-2", resp.GetMembers()[1])
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionGroupRead {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionGroupRead)
	}
}

func TestServer_ListGroupMembers_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	members := &fakeGroupMembershipConnectService{}
	groups := &fakeGroupService{getGroup: repo.Group{ID: "group-1", ProjectID: "proj-1"}}
	s := newGroupTestServer(groups, members, newDenyAllPermissionChecker())

	// Act
	_, err := s.ListGroupMembers(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ListGroupMembersRequest{GroupId: "group-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if members.gotListGroupID != "" {
		t.Fatalf("expected ListMembers not to be called, but it was called with %q", members.gotListGroupID)
	}
}
