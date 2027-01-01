package trustedgrants_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli-operator/internal/optest"
	"github.com/lon9/minerva/cli-operator/internal/trustedgrants"
	"github.com/lon9/minerva/cli/pkg/clitest"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeGrants struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer

	gotProjectAdmin *iamv1.GrantProjectAdminRoleRequest
	gotServiceGroup *iamv1.GrantRoleToServiceGroupRequest
}

func (f *fakeGrants) GrantProjectAdminRole(_ context.Context, req *iamv1.GrantProjectAdminRoleRequest) (*iamv1.RoleBinding, error) {
	f.gotProjectAdmin = req
	return &iamv1.RoleBinding{RoleBindingId: "rb-1"}, nil
}

func (f *fakeGrants) GrantRoleToServiceGroup(_ context.Context, req *iamv1.GrantRoleToServiceGroupRequest) (*iamv1.RoleBinding, error) {
	f.gotServiceGroup = req
	return &iamv1.RoleBinding{RoleBindingId: "rb-2"}, nil
}

func run(t *testing.T, admin *fakeGrants, args ...string) (*bytes.Buffer, error) {
	t.Helper()
	f, stdout := optest.NewFactory(t, func(srv *grpc.Server) {
		iamv1.RegisterIamPlatformAdminServiceServer(srv, admin)
	})
	return stdout, clitest.Exec(t, optest.NewRootCmd(trustedgrants.NewCommand(f)), stdout, args...)
}

func TestProjectAdmin_SendsProjectAndPrincipal(t *testing.T) {
	// Arrange
	admin := &fakeGrants{}

	// Act
	stdout, err := run(t, admin, "trusted-grants", "project-admin", "--project", "proj-1", "--principal-type", "service_account", "--principal-id", "sa-1")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	got := admin.gotProjectAdmin
	if got.GetProjectId() != "proj-1" || got.GetPrincipal().GetPrincipalType() != iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT || got.GetPrincipal().GetPrincipalId() != "sa-1" {
		t.Errorf("GrantProjectAdminRole received %+v", got)
	}
}

func TestProjectAdmin_RejectsUnknownPrincipalTypeWithoutCalling(t *testing.T) {
	// Arrange
	admin := &fakeGrants{}

	// Act
	_, err := run(t, admin, "trusted-grants", "project-admin", "--project", "proj-1", "--principal-type", "robot", "--principal-id", "x")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "unknown --principal-type") {
		t.Fatalf("Execute error = %v, want unknown --principal-type", err)
	}
	if admin.gotProjectAdmin != nil {
		t.Errorf("GrantProjectAdminRole was called despite the invalid principal type")
	}
}

func TestServiceGroup_SendsProjectAndRoleName(t *testing.T) {
	// Arrange
	admin := &fakeGrants{}

	// Act
	stdout, err := run(t, admin, "trusted-grants", "service-group", "--project", "proj-1", "--role", "roles/project.editor")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotServiceGroup.GetProjectId() != "proj-1" || admin.gotServiceGroup.GetRoleName() != "roles/project.editor" {
		t.Errorf("GrantRoleToServiceGroup received %+v", admin.gotServiceGroup)
	}
}
