package iam_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type mockRoleBindingServer struct {
	iamv1.UnimplementedIamAdminServiceServer
	createRoleBinding func(context.Context, *iamv1.CreateRoleBindingRequest) (*iamv1.RoleBinding, error)
	deleteRoleBinding func(context.Context, *iamv1.DeleteRoleBindingRequest) (*iamv1.DeleteRoleBindingResponse, error)
	listRoleBindings  func(context.Context, *iamv1.ListRoleBindingsRequest) (*iamv1.ListRoleBindingsResponse, error)
}

func (m *mockRoleBindingServer) CreateRoleBinding(ctx context.Context, req *iamv1.CreateRoleBindingRequest) (*iamv1.RoleBinding, error) {
	return m.createRoleBinding(ctx, req)
}

func (m *mockRoleBindingServer) DeleteRoleBinding(ctx context.Context, req *iamv1.DeleteRoleBindingRequest) (*iamv1.DeleteRoleBindingResponse, error) {
	return m.deleteRoleBinding(ctx, req)
}

func (m *mockRoleBindingServer) ListRoleBindings(ctx context.Context, req *iamv1.ListRoleBindingsRequest) (*iamv1.ListRoleBindingsResponse, error) {
	return m.listRoleBindings(ctx, req)
}

func TestCreateRoleBinding_SendsProjectIDPrincipalAndRoleID(t *testing.T) {
	// Arrange
	var gotReq *iamv1.CreateRoleBindingRequest
	mock := &mockRoleBindingServer{
		createRoleBinding: func(_ context.Context, req *iamv1.CreateRoleBindingRequest) (*iamv1.RoleBinding, error) {
			gotReq = req
			return &iamv1.RoleBinding{RoleBindingId: "rb1", ProjectId: req.ProjectId, Principal: req.Principal, RoleId: req.RoleId}, nil
		},
	}
	client := newTestClient(t, mock, nil)
	principal := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "u1"}

	// Act
	got, err := client.CreateRoleBinding(context.Background(), "p1", principal, "r1")

	// Assert
	if err != nil {
		t.Fatalf("CreateRoleBinding: %v", err)
	}
	if gotReq.ProjectId != "p1" || gotReq.Principal.PrincipalId != "u1" || gotReq.RoleId != "r1" {
		t.Errorf("server received %+v, want ProjectId=p1 Principal.PrincipalId=u1 RoleId=r1", gotReq)
	}
	if got.RoleBindingId != "rb1" {
		t.Errorf("CreateRoleBinding().Id = %q, want %q", got.RoleBindingId, "rb1")
	}
}

func TestDeleteRoleBinding_SendsRoleBindingIDAndPropagatesError(t *testing.T) {
	// Arrange
	var gotReq *iamv1.DeleteRoleBindingRequest
	mock := &mockRoleBindingServer{
		deleteRoleBinding: func(_ context.Context, req *iamv1.DeleteRoleBindingRequest) (*iamv1.DeleteRoleBindingResponse, error) {
			gotReq = req
			return nil, status.Error(codes.NotFound, "binding not found")
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	err := client.DeleteRoleBinding(context.Background(), "rb1")

	// Assert
	if gotReq.RoleBindingId != "rb1" {
		t.Errorf("server received RoleBindingId = %q, want %q", gotReq.RoleBindingId, "rb1")
	}
	if status.Code(err) != codes.NotFound {
		t.Errorf("status.Code(err) = %v, want NotFound", status.Code(err))
	}
}

func TestListRoleBindings_IteratesAllPages(t *testing.T) {
	// Arrange
	pages := map[string]*iamv1.ListRoleBindingsResponse{
		"":     {RoleBindings: []*iamv1.RoleBinding{{RoleBindingId: "rb1"}}, NextPageToken: "next"},
		"next": {RoleBindings: []*iamv1.RoleBinding{{RoleBindingId: "rb2"}}, NextPageToken: ""},
	}
	mock := &mockRoleBindingServer{
		listRoleBindings: func(_ context.Context, req *iamv1.ListRoleBindingsRequest) (*iamv1.ListRoleBindingsResponse, error) {
			return pages[req.PageToken], nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	var ids []string
	for rb, err := range client.ListRoleBindings(context.Background(), "p1") {
		if err != nil {
			t.Fatalf("ListRoleBindings: %v", err)
		}
		ids = append(ids, rb.RoleBindingId)
	}

	// Assert
	if want := []string{"rb1", "rb2"}; len(ids) != len(want) || ids[0] != want[0] || ids[1] != want[1] {
		t.Errorf("ListRoleBindings() yielded %v, want %v", ids, want)
	}
}

func TestListRoleBindings_PropagatesFetchError(t *testing.T) {
	// Arrange
	mock := &mockRoleBindingServer{
		listRoleBindings: func(context.Context, *iamv1.ListRoleBindingsRequest) (*iamv1.ListRoleBindingsResponse, error) {
			return nil, status.Error(codes.Internal, "boom")
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	var gotErr error
	for _, err := range client.ListRoleBindings(context.Background(), "p1") {
		gotErr = err
	}

	// Assert
	if status.Code(gotErr) != codes.Internal {
		t.Errorf("status.Code(err) = %v, want Internal", status.Code(gotErr))
	}
}
