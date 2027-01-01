package iam_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type mockGroupServer struct {
	iamv1.UnimplementedIamAdminServiceServer
	createGroup       func(context.Context, *iamv1.CreateGroupRequest) (*iamv1.Group, error)
	getGroup          func(context.Context, *iamv1.GetGroupRequest) (*iamv1.Group, error)
	listGroups        func(context.Context, *iamv1.ListGroupsRequest) (*iamv1.ListGroupsResponse, error)
	deleteGroup       func(context.Context, *iamv1.DeleteGroupRequest) (*iamv1.DeleteGroupResponse, error)
	addGroupMember    func(context.Context, *iamv1.AddGroupMemberRequest) (*iamv1.AddGroupMemberResponse, error)
	removeGroupMember func(context.Context, *iamv1.RemoveGroupMemberRequest) (*iamv1.RemoveGroupMemberResponse, error)
	listGroupMembers  func(context.Context, *iamv1.ListGroupMembersRequest) (*iamv1.ListGroupMembersResponse, error)
}

func (m *mockGroupServer) CreateGroup(ctx context.Context, req *iamv1.CreateGroupRequest) (*iamv1.Group, error) {
	return m.createGroup(ctx, req)
}

func (m *mockGroupServer) GetGroup(ctx context.Context, req *iamv1.GetGroupRequest) (*iamv1.Group, error) {
	return m.getGroup(ctx, req)
}

func (m *mockGroupServer) ListGroups(ctx context.Context, req *iamv1.ListGroupsRequest) (*iamv1.ListGroupsResponse, error) {
	return m.listGroups(ctx, req)
}

func (m *mockGroupServer) DeleteGroup(ctx context.Context, req *iamv1.DeleteGroupRequest) (*iamv1.DeleteGroupResponse, error) {
	return m.deleteGroup(ctx, req)
}

func (m *mockGroupServer) AddGroupMember(ctx context.Context, req *iamv1.AddGroupMemberRequest) (*iamv1.AddGroupMemberResponse, error) {
	return m.addGroupMember(ctx, req)
}

func (m *mockGroupServer) RemoveGroupMember(ctx context.Context, req *iamv1.RemoveGroupMemberRequest) (*iamv1.RemoveGroupMemberResponse, error) {
	return m.removeGroupMember(ctx, req)
}

func (m *mockGroupServer) ListGroupMembers(ctx context.Context, req *iamv1.ListGroupMembersRequest) (*iamv1.ListGroupMembersResponse, error) {
	return m.listGroupMembers(ctx, req)
}

func TestCreateGroup_SendsProjectIDAndName(t *testing.T) {
	// Arrange
	var gotReq *iamv1.CreateGroupRequest
	mock := &mockGroupServer{
		createGroup: func(_ context.Context, req *iamv1.CreateGroupRequest) (*iamv1.Group, error) {
			gotReq = req
			return &iamv1.Group{GroupId: "g1", ProjectId: req.ProjectId, Name: req.Name}, nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	got, err := client.CreateGroup(context.Background(), "p1", "sre")

	// Assert
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	if gotReq.ProjectId != "p1" || gotReq.Name != "sre" {
		t.Errorf("server received %+v, want ProjectId=p1 Name=sre", gotReq)
	}
	if got.GroupId != "g1" {
		t.Errorf("CreateGroup().Id = %q, want %q", got.GroupId, "g1")
	}
}

func TestGetGroup_SendsGroupID(t *testing.T) {
	// Arrange
	mock := &mockGroupServer{
		getGroup: func(_ context.Context, req *iamv1.GetGroupRequest) (*iamv1.Group, error) {
			return &iamv1.Group{GroupId: req.GroupId}, nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	got, err := client.GetGroup(context.Background(), "g1")

	// Assert
	if err != nil {
		t.Fatalf("GetGroup: %v", err)
	}
	if got.GroupId != "g1" {
		t.Errorf("GetGroup().Id = %q, want %q", got.GroupId, "g1")
	}
}

func TestListGroups_IteratesAllPages(t *testing.T) {
	// Arrange
	pages := map[string]*iamv1.ListGroupsResponse{
		"":     {Groups: []*iamv1.Group{{GroupId: "g1"}}, NextPageToken: "next"},
		"next": {Groups: []*iamv1.Group{{GroupId: "g2"}}, NextPageToken: ""},
	}
	mock := &mockGroupServer{
		listGroups: func(_ context.Context, req *iamv1.ListGroupsRequest) (*iamv1.ListGroupsResponse, error) {
			return pages[req.PageToken], nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	var ids []string
	for g, err := range client.ListGroups(context.Background(), "p1") {
		if err != nil {
			t.Fatalf("ListGroups: %v", err)
		}
		ids = append(ids, g.GroupId)
	}

	// Assert
	if want := []string{"g1", "g2"}; len(ids) != len(want) || ids[0] != want[0] || ids[1] != want[1] {
		t.Errorf("ListGroups() yielded %v, want %v", ids, want)
	}
}

func TestListGroups_PropagatesFetchError(t *testing.T) {
	// Arrange
	mock := &mockGroupServer{
		listGroups: func(context.Context, *iamv1.ListGroupsRequest) (*iamv1.ListGroupsResponse, error) {
			return nil, status.Error(codes.Internal, "boom")
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	var gotErr error
	for _, err := range client.ListGroups(context.Background(), "p1") {
		gotErr = err
	}

	// Assert
	if status.Code(gotErr) != codes.Internal {
		t.Errorf("status.Code(err) = %v, want Internal", status.Code(gotErr))
	}
}

func TestDeleteGroup_SendsGroupID(t *testing.T) {
	// Arrange
	var gotReq *iamv1.DeleteGroupRequest
	mock := &mockGroupServer{
		deleteGroup: func(_ context.Context, req *iamv1.DeleteGroupRequest) (*iamv1.DeleteGroupResponse, error) {
			gotReq = req
			return &iamv1.DeleteGroupResponse{}, nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	err := client.DeleteGroup(context.Background(), "g1")

	// Assert
	if err != nil {
		t.Fatalf("DeleteGroup: %v", err)
	}
	if gotReq.GroupId != "g1" {
		t.Errorf("server received GroupId = %q, want %q", gotReq.GroupId, "g1")
	}
}

func TestAddGroupMember_SendsGroupIDAndPrincipal(t *testing.T) {
	// Arrange
	var gotReq *iamv1.AddGroupMemberRequest
	mock := &mockGroupServer{
		addGroupMember: func(_ context.Context, req *iamv1.AddGroupMemberRequest) (*iamv1.AddGroupMemberResponse, error) {
			gotReq = req
			return &iamv1.AddGroupMemberResponse{}, nil
		},
	}
	client := newTestClient(t, mock, nil)
	member := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "u1"}

	// Act
	err := client.AddGroupMember(context.Background(), "g1", member)

	// Assert
	if err != nil {
		t.Fatalf("AddGroupMember: %v", err)
	}
	if gotReq.GroupId != "g1" || gotReq.Member.PrincipalId != "u1" {
		t.Errorf("server received %+v, want GroupId=g1 Member.PrincipalId=u1", gotReq)
	}
}

func TestRemoveGroupMember_SendsGroupIDAndPrincipalAndPropagatesError(t *testing.T) {
	// Arrange
	var gotReq *iamv1.RemoveGroupMemberRequest
	mock := &mockGroupServer{
		removeGroupMember: func(_ context.Context, req *iamv1.RemoveGroupMemberRequest) (*iamv1.RemoveGroupMemberResponse, error) {
			gotReq = req
			return nil, status.Error(codes.NotFound, "member not in group")
		},
	}
	client := newTestClient(t, mock, nil)
	member := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "u1"}

	// Act
	err := client.RemoveGroupMember(context.Background(), "g1", member)

	// Assert
	if status.Code(err) != codes.NotFound {
		t.Errorf("status.Code(err) = %v, want NotFound", status.Code(err))
	}
	if gotReq.GroupId != "g1" || gotReq.Member.PrincipalId != "u1" {
		t.Errorf("server received %+v, want GroupId=g1 Member.PrincipalId=u1", gotReq)
	}
}

func TestListGroupMembers_IteratesAllPages(t *testing.T) {
	// Arrange
	pages := map[string]*iamv1.ListGroupMembersResponse{
		"": {
			Members:       []*iamv1.Principal{{PrincipalId: "u1"}},
			NextPageToken: "next",
		},
		"next": {
			Members:       []*iamv1.Principal{{PrincipalId: "u2"}},
			NextPageToken: "",
		},
	}
	mock := &mockGroupServer{
		listGroupMembers: func(_ context.Context, req *iamv1.ListGroupMembersRequest) (*iamv1.ListGroupMembersResponse, error) {
			return pages[req.PageToken], nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	var ids []string
	for p, err := range client.ListGroupMembers(context.Background(), "g1") {
		if err != nil {
			t.Fatalf("ListGroupMembers: %v", err)
		}
		ids = append(ids, p.PrincipalId)
	}

	// Assert
	if want := []string{"u1", "u2"}; len(ids) != len(want) || ids[0] != want[0] || ids[1] != want[1] {
		t.Errorf("ListGroupMembers() yielded %v, want %v", ids, want)
	}
}

func TestListGroupMembers_PropagatesFetchError(t *testing.T) {
	// Arrange
	mock := &mockGroupServer{
		listGroupMembers: func(context.Context, *iamv1.ListGroupMembersRequest) (*iamv1.ListGroupMembersResponse, error) {
			return nil, status.Error(codes.Internal, "boom")
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	var gotErr error
	for _, err := range client.ListGroupMembers(context.Background(), "g1") {
		gotErr = err
	}

	// Assert
	if status.Code(gotErr) != codes.Internal {
		t.Errorf("status.Code(err) = %v, want Internal", status.Code(gotErr))
	}
}
