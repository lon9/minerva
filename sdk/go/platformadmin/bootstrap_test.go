package platformadmin_test

import (
	"context"
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type mockBootstrapServer struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer
	seedIAMPermissions func(context.Context, *iamv1.SeedIAMPermissionsRequest) (*iamv1.SeedIAMPermissionsResponse, error)
}

func (m *mockBootstrapServer) SeedIAMPermissions(ctx context.Context, req *iamv1.SeedIAMPermissionsRequest) (*iamv1.SeedIAMPermissionsResponse, error) {
	return m.seedIAMPermissions(ctx, req)
}

func TestSeedIAMPermissions_ReturnsAdminRole(t *testing.T) {
	// Arrange
	mock := &mockBootstrapServer{
		seedIAMPermissions: func(_ context.Context, req *iamv1.SeedIAMPermissionsRequest) (*iamv1.SeedIAMPermissionsResponse, error) {
			return &iamv1.SeedIAMPermissionsResponse{AdminRole: &iamv1.Role{RoleId: "admin1"}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.SeedIAMPermissions(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("SeedIAMPermissions: %v", err)
	}
	if got.AdminRole.RoleId != "admin1" {
		t.Errorf("SeedIAMPermissions().AdminRole.Id = %q, want %q", got.AdminRole.RoleId, "admin1")
	}
}
