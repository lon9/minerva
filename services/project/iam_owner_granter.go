package project

import (
	"context"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// iamRoleBindingClient is the subset of iamv1.IamPlatformAdminServiceClient
// IAMOwnerGranter needs.
type iamRoleBindingClient interface {
	GrantProjectAdminRole(ctx context.Context, in *iamv1.GrantProjectAdminRoleRequest, opts ...grpc.CallOption) (*iamv1.RoleBinding, error)
}

// IAMOwnerGranter implements OwnerRoleGranter by calling IAM Platform
// Admin's GrantProjectAdminRole over an already-authenticated gRPC client
// (cmd/project-admin dials this as Project Service's own trusted
// ServiceAccount via Client Credentials Grant, registered in
// trusted_system_services by a human Operator - ADR-0025, superseding
// ADR-0020's narrower "first RoleBinding only" bypass). Unlike
// the role_id-taking RPC it replaced (removed by ADR-0098),
// GrantProjectAdminRole resolves IAM's seeded "strategos" basic role by name on
// the server side (ADR-0031), so IAMOwnerGranter itself never carries a
// role_id - no more PROJECT_ADMIN_ADMIN_ROLE_ID deploy-time config.
type IAMOwnerGranter struct {
	client iamRoleBindingClient
}

func NewIAMOwnerGranter(client iamRoleBindingClient) *IAMOwnerGranter {
	return &IAMOwnerGranter{client: client}
}

func (g *IAMOwnerGranter) GrantOwner(ctx context.Context, projectID, ownerUserID string) error {
	_, err := g.client.GrantProjectAdminRole(ctx, &iamv1.GrantProjectAdminRoleRequest{
		ProjectId: projectID,
		Principal: &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: ownerUserID},
	})
	// An existing binding is the state we want: the provisioning reconciler repeats the grant.
	if status.Code(err) == codes.AlreadyExists {
		return nil
	}
	if err != nil {
		return fmt.Errorf("project: grant owner via iam platform admin: %w", err)
	}
	return nil
}
