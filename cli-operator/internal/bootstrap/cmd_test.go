package bootstrap_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// fakeAdmin is a minimal IamPlatformAdminServiceServer double: only the
// bootstrap RPCs this package's commands call are overridden, the rest
// panic via UnimplementedIamPlatformAdminServiceServer if accidentally hit.
type fakeAdmin struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer

	seedResp *iamv1.SeedIAMPermissionsResponse
	seedErr  error
}

func (f *fakeAdmin) SeedIAMPermissions(ctx context.Context, req *iamv1.SeedIAMPermissionsRequest) (*iamv1.SeedIAMPermissionsResponse, error) {
	return f.seedResp, f.seedErr
}

func TestSeedIAMPermissions_PrintsAdminRoleID(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{seedResp: &iamv1.SeedIAMPermissionsResponse{AdminRole: &iamv1.Role{RoleId: "role-admin"}}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "bootstrap", "seed-iam-permissions")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if !strings.Contains(stdout.String(), "role-admin") {
		t.Errorf("output = %q, want it to contain the admin role id %q", stdout.String(), "role-admin")
	}
}

func TestSeedIAMPermissions_PropagatesFriendlyError(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{seedErr: status.Error(codes.PermissionDenied, "denied")}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "bootstrap", "seed-iam-permissions")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error, got nil")
	}
}
