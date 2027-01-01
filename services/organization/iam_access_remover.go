package organization

import (
	"context"
	"fmt"

	"google.golang.org/grpc"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// iamPlatformClient is the subset of iamv1.IamPlatformAdminServiceClient
// IAMAccessRemover needs.
type iamPlatformClient interface {
	CheckUser(ctx context.Context, in *iamv1.CheckUserRequest, opts ...grpc.CallOption) (*iamv1.CheckUserResponse, error)
	RemovePrincipalFromOrganization(ctx context.Context, in *iamv1.RemovePrincipalFromOrganizationRequest, opts ...grpc.CallOption) (*iamv1.RemovePrincipalFromOrganizationResponse, error)
}

// IAMAccessRemover removes an excluded member's Project access through IAM's
// IamPlatformAdminService, authenticated as Organization Service's own trusted
// ServiceAccount (ADR-0139).
type IAMAccessRemover struct {
	client iamPlatformClient
}

func NewIAMAccessRemover(client iamPlatformClient) *IAMAccessRemover {
	return &IAMAccessRemover{client: client}
}

func (r *IAMAccessRemover) RemovePrincipalAccess(ctx context.Context, organizationID, principalID string) error {
	if _, err := r.client.RemovePrincipalFromOrganization(ctx, &iamv1.RemovePrincipalFromOrganizationRequest{
		OrganizationId: organizationID, PrincipalId: principalID,
	}); err != nil {
		return fmt.Errorf("organization: remove principal from organization in iam: %w", err)
	}
	return nil
}

// IsUser reports whether principalID is an IAM User.
func (r *IAMAccessRemover) IsUser(ctx context.Context, principalID string) (bool, error) {
	resp, err := r.client.CheckUser(ctx, &iamv1.CheckUserRequest{PrincipalId: principalID})
	if err != nil {
		return false, fmt.Errorf("organization: check user in iam: %w", err)
	}
	return resp.GetIsUser(), nil
}
