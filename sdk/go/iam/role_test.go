package iam_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type mockRoleServer struct {
	iamv1.UnimplementedIamAdminServiceServer
	createCustomRole func(context.Context, *iamv1.CreateCustomRoleRequest) (*iamv1.Role, error)
	updateCustomRole func(context.Context, *iamv1.UpdateCustomRoleRequest) (*iamv1.Role, error)
	deleteCustomRole func(context.Context, *iamv1.DeleteCustomRoleRequest) (*iamv1.DeleteCustomRoleResponse, error)
	getRole          func(context.Context, *iamv1.GetRoleRequest) (*iamv1.Role, error)
	listRoles        func(context.Context, *iamv1.ListRolesRequest) (*iamv1.ListRolesResponse, error)
}

func (m *mockRoleServer) CreateCustomRole(ctx context.Context, req *iamv1.CreateCustomRoleRequest) (*iamv1.Role, error) {
	return m.createCustomRole(ctx, req)
}

func (m *mockRoleServer) UpdateCustomRole(ctx context.Context, req *iamv1.UpdateCustomRoleRequest) (*iamv1.Role, error) {
	return m.updateCustomRole(ctx, req)
}

func (m *mockRoleServer) DeleteCustomRole(ctx context.Context, req *iamv1.DeleteCustomRoleRequest) (*iamv1.DeleteCustomRoleResponse, error) {
	return m.deleteCustomRole(ctx, req)
}

func (m *mockRoleServer) GetRole(ctx context.Context, req *iamv1.GetRoleRequest) (*iamv1.Role, error) {
	return m.getRole(ctx, req)
}

func (m *mockRoleServer) ListRoles(ctx context.Context, req *iamv1.ListRolesRequest) (*iamv1.ListRolesResponse, error) {
	return m.listRoles(ctx, req)
}

func TestCreateCustomRole_SendsProjectIDNameAndPermissionKeys(t *testing.T) {
	// Arrange
	var gotReq *iamv1.CreateCustomRoleRequest
	mock := &mockRoleServer{
		createCustomRole: func(_ context.Context, req *iamv1.CreateCustomRoleRequest) (*iamv1.Role, error) {
			gotReq = req
			return &iamv1.Role{RoleId: "r1", ProjectId: req.ProjectId, Name: req.Name, PermissionKeys: req.PermissionKeys}, nil
		},
	}
	client := newTestClient(t, mock, nil)
	keys := []string{"application.deploy", "application.view"}

	// Act
	got, err := client.CreateCustomRole(context.Background(), "p1", "deployer", keys)

	// Assert
	if err != nil {
		t.Fatalf("CreateCustomRole: %v", err)
	}
	if gotReq.ProjectId != "p1" || gotReq.Name != "deployer" || len(gotReq.PermissionKeys) != 2 {
		t.Errorf("server received %+v, want ProjectId=p1 Name=deployer PermissionKeys=%v", gotReq, keys)
	}
	if got.RoleId != "r1" {
		t.Errorf("CreateCustomRole().Id = %q, want %q", got.RoleId, "r1")
	}
}

func TestUpdateCustomRole_SendsRoleIDNameAndPermissionKeys(t *testing.T) {
	// Arrange
	var gotReq *iamv1.UpdateCustomRoleRequest
	mock := &mockRoleServer{
		updateCustomRole: func(_ context.Context, req *iamv1.UpdateCustomRoleRequest) (*iamv1.Role, error) {
			gotReq = req
			return &iamv1.Role{RoleId: req.RoleId, Name: req.GetResource().GetName(), PermissionKeys: req.GetResource().GetPermissionKeys()}, nil
		},
	}
	client := newTestClient(t, mock, nil)
	keys := []string{"application.view"}

	// Act
	got, err := client.UpdateCustomRole(context.Background(), "r1", "viewer", keys, "e1")

	// Assert
	if err != nil {
		t.Fatalf("UpdateCustomRole: %v", err)
	}
	if gotReq.RoleId != "r1" || gotReq.GetResource().GetEtag() != "e1" || gotReq.GetResource().GetName() != "viewer" || len(gotReq.GetResource().GetPermissionKeys()) != 1 || strings.Join(gotReq.GetUpdateMask().GetPaths(), ",") != "name,permission_keys" {
		t.Errorf("server received %+v, want RoleId=r1 Name=viewer PermissionKeys=%v", gotReq, keys)
	}
	if got.Name != "viewer" {
		t.Errorf("UpdateCustomRole().Name = %q, want %q", got.Name, "viewer")
	}
}

func TestDeleteCustomRole_SendsRoleIDAndPropagatesError(t *testing.T) {
	// Arrange
	var gotReq *iamv1.DeleteCustomRoleRequest
	mock := &mockRoleServer{
		deleteCustomRole: func(_ context.Context, req *iamv1.DeleteCustomRoleRequest) (*iamv1.DeleteCustomRoleResponse, error) {
			gotReq = req
			return nil, status.Error(codes.FailedPrecondition, "role still bound")
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	err := client.DeleteCustomRole(context.Background(), "r1")

	// Assert
	if gotReq.RoleId != "r1" {
		t.Errorf("server received RoleId = %q, want %q", gotReq.RoleId, "r1")
	}
	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("status.Code(err) = %v, want FailedPrecondition", status.Code(err))
	}
}

func TestGetRole_SendsRoleID(t *testing.T) {
	// Arrange
	mock := &mockRoleServer{
		getRole: func(_ context.Context, req *iamv1.GetRoleRequest) (*iamv1.Role, error) {
			return &iamv1.Role{RoleId: req.RoleId}, nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	got, err := client.GetRole(context.Background(), "r1")

	// Assert
	if err != nil {
		t.Fatalf("GetRole: %v", err)
	}
	if got.RoleId != "r1" {
		t.Errorf("GetRole().Id = %q, want %q", got.RoleId, "r1")
	}
}

func TestListRoles_IteratesAllPagesAndAllowsEmptyProjectIDForGlobalRoles(t *testing.T) {
	// Arrange
	pages := map[string]*iamv1.ListRolesResponse{
		"":     {Roles: []*iamv1.Role{{RoleId: "roles/viewer"}}, NextPageToken: "next"},
		"next": {Roles: []*iamv1.Role{{RoleId: "roles/editor"}}, NextPageToken: ""},
	}
	var gotProjectIDs []string
	mock := &mockRoleServer{
		listRoles: func(_ context.Context, req *iamv1.ListRolesRequest) (*iamv1.ListRolesResponse, error) {
			gotProjectIDs = append(gotProjectIDs, req.ProjectId)
			return pages[req.PageToken], nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	var ids []string
	for r, err := range client.ListRoles(context.Background(), "") {
		if err != nil {
			t.Fatalf("ListRoles: %v", err)
		}
		ids = append(ids, r.RoleId)
	}

	// Assert
	if want := []string{"roles/viewer", "roles/editor"}; len(ids) != len(want) || ids[0] != want[0] || ids[1] != want[1] {
		t.Errorf("ListRoles(\"\") yielded %v, want %v", ids, want)
	}
	for _, pid := range gotProjectIDs {
		if pid != "" {
			t.Errorf("server received ProjectId = %q, want empty (global roles)", pid)
		}
	}
}

func TestListRoles_PropagatesFetchError(t *testing.T) {
	// Arrange
	mock := &mockRoleServer{
		listRoles: func(context.Context, *iamv1.ListRolesRequest) (*iamv1.ListRolesResponse, error) {
			return nil, status.Error(codes.Internal, "boom")
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	var gotErr error
	for _, err := range client.ListRoles(context.Background(), "p1") {
		gotErr = err
	}

	// Assert
	if status.Code(gotErr) != codes.Internal {
		t.Errorf("status.Code(err) = %v, want Internal", status.Code(gotErr))
	}
}
