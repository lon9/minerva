package project

import (
	"context"
	"fmt"

	"google.golang.org/grpc"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
)

// organizationPlatformAdminClient is the subset of
// organizationv1.OrganizationPlatformAdminServiceClient
// OrganizationMembershipClient needs.
type organizationPlatformAdminClient interface {
	CheckMembership(ctx context.Context, in *organizationv1.CheckMembershipRequest, opts ...grpc.CallOption) (*organizationv1.CheckMembershipResponse, error)
	ListOrganizationIDsForPrincipal(ctx context.Context, in *organizationv1.ListOrganizationIDsForPrincipalRequest, opts ...grpc.CallOption) (*organizationv1.ListOrganizationIDsForPrincipalResponse, error)
}

// OrganizationMembershipClient implements the organizationMembership
// interface project_service.go needs by calling Organization Service's
// internal-only OrganizationPlatformAdminService (organization-service-design.md
// 3.2節) over an already-authenticated gRPC client (cmd/project-admin dials
// this as Project Service's own trusted ServiceAccount via Client
// Credentials Grant, the same identity/token dialIAMPlatformAdmin already
// uses - ADR-0049's claim-based trust is not audience-scoped, so no separate
// registration is needed). Mirrors IAMOwnerGranter's "hide the raw gRPC
// client behind a domain-shaped type" pattern exactly.
type OrganizationMembershipClient struct {
	client organizationPlatformAdminClient
}

func NewOrganizationMembershipClient(client organizationPlatformAdminClient) *OrganizationMembershipClient {
	return &OrganizationMembershipClient{client: client}
}

// CheckMembership reports whether principalID belongs to organizationID
// (ADR-0058 Decision 4, CreateProject's guard).
func (c *OrganizationMembershipClient) CheckMembership(ctx context.Context, organizationID, principalID string) (bool, error) {
	resp, err := c.client.CheckMembership(ctx, &organizationv1.CheckMembershipRequest{
		OrganizationId: organizationID,
		PrincipalId:    principalID,
	})
	if err != nil {
		return false, fmt.Errorf("project: check membership via organization platform admin: %w", err)
	}
	return resp.GetIsMember(), nil
}

// ListOrganizationIDsForPrincipal returns every Organization principalID
// belongs to (ADR-0058 Decision 5, ListProjects' filter source).
func (c *OrganizationMembershipClient) ListOrganizationIDsForPrincipal(ctx context.Context, principalID string) ([]string, error) {
	resp, err := c.client.ListOrganizationIDsForPrincipal(ctx, &organizationv1.ListOrganizationIDsForPrincipalRequest{
		PrincipalId: principalID,
	})
	if err != nil {
		return nil, fmt.Errorf("project: list organization ids via organization platform admin: %w", err)
	}
	return resp.GetOrganizationIds(), nil
}
