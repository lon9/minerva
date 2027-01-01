package project_test

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/project"
)

// fakeIAMRoleBindingClient is an in-memory double for the subset of
// iamv1.IamPlatformAdminServiceClient *project.IAMOwnerGranter needs
// (ADR-0031: GrantProjectAdminRole, not CreateTrustedRoleBinding - IAM
// resolves the "strategos" role server-side, so the granter never carries a
// role_id of its own).
type fakeIAMRoleBindingClient struct {
	err    error
	gotReq *iamv1.GrantProjectAdminRoleRequest
}

func (f *fakeIAMRoleBindingClient) GrantProjectAdminRole(_ context.Context, in *iamv1.GrantProjectAdminRoleRequest, _ ...grpc.CallOption) (*iamv1.RoleBinding, error) {
	f.gotReq = in
	if f.err != nil {
		return nil, f.err
	}
	return &iamv1.RoleBinding{RoleBindingId: "binding-1"}, nil
}

func TestIAMOwnerGranter_GrantOwner_CallsGrantProjectAdminRole(t *testing.T) {
	// Arrange
	client := &fakeIAMRoleBindingClient{}
	granter := project.NewIAMOwnerGranter(client)

	// Act
	err := granter.GrantOwner(context.Background(), "proj-1", "user-1")

	// Assert
	if err != nil {
		t.Fatalf("GrantOwner: %v", err)
	}
	if client.gotReq.GetProjectId() != "proj-1" {
		t.Fatalf("ProjectId = %q, want proj-1", client.gotReq.GetProjectId())
	}
	if client.gotReq.GetPrincipal().GetPrincipalType() != iamv1.PrincipalType_PRINCIPAL_TYPE_USER || client.gotReq.GetPrincipal().GetPrincipalId() != "user-1" {
		t.Fatalf("Principal = %+v, want type=USER id=user-1", client.gotReq.GetPrincipal())
	}
}

func TestIAMOwnerGranter_GrantOwner_PropagatesClientError(t *testing.T) {
	// Arrange
	wantErr := errors.New("permission denied")
	client := &fakeIAMRoleBindingClient{err: wantErr}
	granter := project.NewIAMOwnerGranter(client)

	// Act
	err := granter.GrantOwner(context.Background(), "proj-1", "user-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want it to wrap %v", err, wantErr)
	}
}

func TestIAMOwnerGranter_TreatsAnExistingBindingAsGranted(t *testing.T) {
	// Arrange: the provisioning reconciler repeats a grant that may already have succeeded
	granter := project.NewIAMOwnerGranter(&fakeIAMRoleBindingClient{err: status.Error(codes.AlreadyExists, "role binding exists")})

	// Act
	err := granter.GrantOwner(context.Background(), "proj-1", "user-1")

	// Assert
	if err != nil {
		t.Fatalf("GrantOwner: %v", err)
	}
}
