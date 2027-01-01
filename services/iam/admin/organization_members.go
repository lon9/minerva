package admin

import (
	"context"
	"fmt"

	"google.golang.org/grpc"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
)

// organizationMembers answers "which principals belong to this Organization"
// for ListUsers. IAM keeps owning the User rows; Organization Service only
// says who is a member.
type organizationMembers interface {
	CheckMembership(ctx context.Context, organizationID, principalID string) (bool, error)
	ListMemberPrincipalIDs(ctx context.Context, organizationID string, pageSize int, pageToken string) (principalIDs []string, nextPageToken string, err error)
}

// organizationMembersClient is the subset of
// organizationv1.OrganizationPlatformAdminServiceClient OrganizationMemberDirectory needs.
type organizationMembersClient interface {
	CheckMembership(ctx context.Context, in *organizationv1.CheckMembershipRequest, opts ...grpc.CallOption) (*organizationv1.CheckMembershipResponse, error)
	ListMemberPrincipalIDs(ctx context.Context, in *organizationv1.ListMemberPrincipalIDsRequest, opts ...grpc.CallOption) (*organizationv1.ListMemberPrincipalIDsResponse, error)
}

// OrganizationMemberDirectory implements organizationMembers over Organization
// Service's OrganizationPlatformAdminService, authenticated as IAM Admin's own
// trusted ServiceAccount (the same dial PlatformOrganizationMembershipService uses).
type OrganizationMemberDirectory struct {
	client organizationMembersClient
}

func NewOrganizationMemberDirectory(client organizationMembersClient) *OrganizationMemberDirectory {
	return &OrganizationMemberDirectory{client: client}
}

func (d *OrganizationMemberDirectory) CheckMembership(ctx context.Context, organizationID, principalID string) (bool, error) {
	resp, err := d.client.CheckMembership(ctx, &organizationv1.CheckMembershipRequest{OrganizationId: organizationID, PrincipalId: principalID})
	if err != nil {
		return false, fmt.Errorf("admin: check organization membership: %w", err)
	}
	return resp.GetIsMember(), nil
}

func (d *OrganizationMemberDirectory) ListMemberPrincipalIDs(ctx context.Context, organizationID string, pageSize int, pageToken string) ([]string, string, error) {
	resp, err := d.client.ListMemberPrincipalIDs(ctx, &organizationv1.ListMemberPrincipalIDsRequest{OrganizationId: organizationID, PageSize: int32(pageSize), PageToken: pageToken})
	if err != nil {
		return nil, "", fmt.Errorf("admin: list organization member ids: %w", err)
	}
	return resp.GetPrincipalIds(), resp.GetNextPageToken(), nil
}
