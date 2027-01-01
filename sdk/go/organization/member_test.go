package organization_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
)

type mockMemberServer struct {
	organizationv1.UnimplementedOrganizationServiceServer
	addMember    func(context.Context, *organizationv1.AddMemberRequest) (*organizationv1.OrganizationMember, error)
	removeMember func(context.Context, *organizationv1.RemoveMemberRequest) (*organizationv1.RemoveMemberResponse, error)
	listMembers  func(context.Context, *organizationv1.ListMembersRequest) (*organizationv1.ListMembersResponse, error)
}

func (m *mockMemberServer) AddMember(ctx context.Context, req *organizationv1.AddMemberRequest) (*organizationv1.OrganizationMember, error) {
	return m.addMember(ctx, req)
}

func (m *mockMemberServer) RemoveMember(ctx context.Context, req *organizationv1.RemoveMemberRequest) (*organizationv1.RemoveMemberResponse, error) {
	return m.removeMember(ctx, req)
}

func (m *mockMemberServer) ListMembers(ctx context.Context, req *organizationv1.ListMembersRequest) (*organizationv1.ListMembersResponse, error) {
	return m.listMembers(ctx, req)
}

func TestAddMember_SendsFieldsAndReturnsMember(t *testing.T) {
	// Arrange
	var gotReq *organizationv1.AddMemberRequest
	mock := &mockMemberServer{
		addMember: func(_ context.Context, req *organizationv1.AddMemberRequest) (*organizationv1.OrganizationMember, error) {
			gotReq = req
			return &organizationv1.OrganizationMember{OrganizationId: req.OrganizationId, PrincipalId: req.PrincipalId, Role: req.Role}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	member, err := client.AddMember(context.Background(), "org-1", "user-1", "member")

	// Assert
	if err != nil {
		t.Fatalf("AddMember: %v", err)
	}
	if gotReq.OrganizationId != "org-1" || gotReq.PrincipalId != "user-1" || gotReq.Role != "member" {
		t.Errorf("gotReq = %+v, want org-1/user-1/member", gotReq)
	}
	if member.Role != "member" {
		t.Errorf("member.Role = %q, want member", member.Role)
	}
}

func TestAddMember_ReturnsError(t *testing.T) {
	// Arrange
	wantErr := status.Error(codes.AlreadyExists, "already a member")
	mock := &mockMemberServer{
		addMember: func(context.Context, *organizationv1.AddMemberRequest) (*organizationv1.OrganizationMember, error) {
			return nil, wantErr
		},
	}
	client := newTestClient(t, mock)

	// Act
	_, err := client.AddMember(context.Background(), "org-1", "user-1", "member")

	// Assert
	if status.Code(err) != codes.AlreadyExists {
		t.Errorf("err = %v, want AlreadyExists", err)
	}
}

func TestRemoveMember_SendsFields(t *testing.T) {
	// Arrange
	var gotReq *organizationv1.RemoveMemberRequest
	mock := &mockMemberServer{
		removeMember: func(_ context.Context, req *organizationv1.RemoveMemberRequest) (*organizationv1.RemoveMemberResponse, error) {
			gotReq = req
			return &organizationv1.RemoveMemberResponse{}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.RemoveMember(context.Background(), "org-1", "user-1")

	// Assert
	if err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	if gotReq.OrganizationId != "org-1" || gotReq.PrincipalId != "user-1" {
		t.Errorf("gotReq = %+v, want org-1/user-1", gotReq)
	}
}

func TestRemoveMember_ReturnsError(t *testing.T) {
	// Arrange
	wantErr := status.Error(codes.FailedPrecondition, "last owner")
	mock := &mockMemberServer{
		removeMember: func(context.Context, *organizationv1.RemoveMemberRequest) (*organizationv1.RemoveMemberResponse, error) {
			return nil, wantErr
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.RemoveMember(context.Background(), "org-1", "user-1")

	// Assert
	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("err = %v, want FailedPrecondition", err)
	}
}

func TestListMembers_IteratesAllPages(t *testing.T) {
	// Arrange
	pages := map[string]*organizationv1.ListMembersResponse{
		"":     {Members: []*organizationv1.OrganizationMember{{PrincipalId: "user-1"}}, NextPageToken: "next"},
		"next": {Members: []*organizationv1.OrganizationMember{{PrincipalId: "user-2"}}, NextPageToken: ""},
	}
	mock := &mockMemberServer{
		listMembers: func(_ context.Context, req *organizationv1.ListMembersRequest) (*organizationv1.ListMembersResponse, error) {
			if req.OrganizationId != "org-1" {
				t.Errorf("OrganizationId = %q, want org-1", req.OrganizationId)
			}
			return pages[req.PageToken], nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var ids []string
	for m, err := range client.ListMembers(context.Background(), "org-1") {
		if err != nil {
			t.Fatalf("ListMembers: %v", err)
		}
		ids = append(ids, m.PrincipalId)
	}

	// Assert
	if len(ids) != 2 || ids[0] != "user-1" || ids[1] != "user-2" {
		t.Fatalf("ids = %v, want [user-1 user-2]", ids)
	}
}

func TestListMembers_YieldsErrorOnFailure(t *testing.T) {
	// Arrange
	wantErr := status.Error(codes.Internal, "boom")
	mock := &mockMemberServer{
		listMembers: func(context.Context, *organizationv1.ListMembersRequest) (*organizationv1.ListMembersResponse, error) {
			return nil, wantErr
		},
	}
	client := newTestClient(t, mock)

	// Act
	var gotErr error
	for _, err := range client.ListMembers(context.Background(), "org-1") {
		gotErr = err
	}

	// Assert
	if gotErr == nil || status.Code(gotErr) != codes.Internal {
		t.Errorf("gotErr = %v, want an Internal status error", gotErr)
	}
}
