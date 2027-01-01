package catalog_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli-operator/internal/catalog"
	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli-operator/internal/optest"
	"github.com/lon9/minerva/cli/pkg/clitest"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeCatalog struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer

	gotPermission *iamv1.RegisterPermissionRequest
	gotRole       *iamv1.RegisterPredefinedRoleRequest
}

func (f *fakeCatalog) RegisterPermission(_ context.Context, req *iamv1.RegisterPermissionRequest) (*iamv1.RegisterPermissionResponse, error) {
	f.gotPermission = req
	return &iamv1.RegisterPermissionResponse{}, nil
}

func (f *fakeCatalog) RegisterPredefinedRole(_ context.Context, req *iamv1.RegisterPredefinedRoleRequest) (*iamv1.Role, error) {
	f.gotRole = req
	return &iamv1.Role{RoleId: "role-1", Name: req.GetName()}, nil
}

func newTestFactory(t *testing.T, admin iamv1.IamPlatformAdminServiceServer) (*opfactory.Factory, *bytes.Buffer) {
	t.Helper()
	return optest.NewFactory(t, func(srv *grpc.Server) {
		iamv1.RegisterIamPlatformAdminServiceServer(srv, admin)
	})
}

func execCommand(t *testing.T, f *opfactory.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	root := optest.NewRootCmd(catalog.NewCommand(f))
	return clitest.Exec(t, root, stdout, args...)
}

func TestRegisterPermission_PassesServiceKeyAndTier(t *testing.T) {
	// Arrange
	admin := &fakeCatalog{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "catalog", "register-permission", "--service", "application", "--permission-key", "application.deploy", "--tier", "writer")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	got := admin.gotPermission
	if got.GetService() != "application" || got.GetPermissionKey() != "application.deploy" || got.GetTier() != iamv1.PermissionTier_PERMISSION_TIER_WRITER {
		t.Errorf("RegisterPermission received %+v, want application/application.deploy/WRITER", got)
	}
}

func TestRegisterPermission_RejectsUnknownTierWithoutCalling(t *testing.T) {
	// Arrange
	admin := &fakeCatalog{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "catalog", "register-permission", "--service", "application", "--permission-key", "application.deploy", "--tier", "owner")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "unknown --tier") {
		t.Fatalf("Execute error = %v, want unknown --tier", err)
	}
	if admin.gotPermission != nil {
		t.Errorf("RegisterPermission was called despite the invalid tier")
	}
}

func TestRegisterRole_SendsNameAndEveryPermissionKey(t *testing.T) {
	// Arrange
	admin := &fakeCatalog{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "catalog", "register-role", "--name", "roles/application.viewer",
		"--permission-key", "application.get", "--permission-key", "application.list")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotRole.GetName() != "roles/application.viewer" || len(admin.gotRole.GetPermissionKeys()) != 2 {
		t.Errorf("RegisterPredefinedRole received %+v, want the name and both keys", admin.gotRole)
	}
}
