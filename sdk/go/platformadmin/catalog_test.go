package platformadmin_test

import (
	"context"
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type mockCatalogServer struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer
	registerPermission     func(context.Context, *iamv1.RegisterPermissionRequest) (*iamv1.RegisterPermissionResponse, error)
	registerPredefinedRole func(context.Context, *iamv1.RegisterPredefinedRoleRequest) (*iamv1.Role, error)
}

func (m *mockCatalogServer) RegisterPermission(ctx context.Context, req *iamv1.RegisterPermissionRequest) (*iamv1.RegisterPermissionResponse, error) {
	return m.registerPermission(ctx, req)
}

func (m *mockCatalogServer) RegisterPredefinedRole(ctx context.Context, req *iamv1.RegisterPredefinedRoleRequest) (*iamv1.Role, error) {
	return m.registerPredefinedRole(ctx, req)
}

func TestRegisterPermission_SendsServiceAndPermissionKey(t *testing.T) {
	// Arrange
	var gotReq *iamv1.RegisterPermissionRequest
	mock := &mockCatalogServer{
		registerPermission: func(_ context.Context, req *iamv1.RegisterPermissionRequest) (*iamv1.RegisterPermissionResponse, error) {
			gotReq = req
			return &iamv1.RegisterPermissionResponse{}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.RegisterPermission(context.Background(), "application", "application.deploy", iamv1.PermissionTier_PERMISSION_TIER_WRITER)

	// Assert
	if err != nil {
		t.Fatalf("RegisterPermission: %v", err)
	}
	if gotReq.Service != "application" || gotReq.PermissionKey != "application.deploy" {
		t.Errorf("server received %+v, want Service=application PermissionKey=application.deploy", gotReq)
	}
}

func TestRegisterPredefinedRole_SendsNameAndPermissionKeys(t *testing.T) {
	// Arrange
	var gotReq *iamv1.RegisterPredefinedRoleRequest
	mock := &mockCatalogServer{
		registerPredefinedRole: func(_ context.Context, req *iamv1.RegisterPredefinedRoleRequest) (*iamv1.Role, error) {
			gotReq = req
			return &iamv1.Role{RoleId: "role1", Name: req.Name}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.RegisterPredefinedRole(context.Background(), "roles/application.viewer", []string{"application.get"})

	// Assert
	if err != nil {
		t.Fatalf("RegisterPredefinedRole: %v", err)
	}
	if gotReq.Name != "roles/application.viewer" || len(gotReq.PermissionKeys) != 1 || gotReq.PermissionKeys[0] != "application.get" {
		t.Errorf("server received %+v, want Name=roles/application.viewer PermissionKeys=[application.get]", gotReq)
	}
	if got.RoleId != "role1" {
		t.Errorf("RegisterPredefinedRole().Id = %q, want %q", got.RoleId, "role1")
	}
}
