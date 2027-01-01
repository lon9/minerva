package organizationplatform

import (
	"context"
	"iter"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CheckMembership reports whether principalID is a member of organizationID
// and, if so, its role ("owner" or "member"; empty for a non-member).
func (c *Client) CheckMembership(ctx context.Context, organizationID, principalID string) (isMember bool, role string, err error) {
	resp, err := c.admin.CheckMembership(ctx, &organizationv1.CheckMembershipRequest{
		OrganizationId: organizationID, PrincipalId: principalID,
	})
	if err != nil {
		return false, "", err
	}
	return resp.GetIsMember(), resp.GetRole(), nil
}

// ListOrganizationIDsForPrincipal returns the Organizations principalID belongs to.
func (c *Client) ListOrganizationIDsForPrincipal(ctx context.Context, principalID string) ([]string, error) {
	resp, err := c.admin.ListOrganizationIDsForPrincipal(ctx, &organizationv1.ListOrganizationIDsForPrincipalRequest{
		PrincipalId: principalID,
	})
	if err != nil {
		return nil, err
	}
	return resp.GetOrganizationIds(), nil
}

// ListMemberPrincipalIDs lazily iterates the principal IDs of organizationID's members.
func (c *Client) ListMemberPrincipalIDs(ctx context.Context, organizationID string) iter.Seq2[string, error] {
	return paging.All(func(pageToken string) ([]string, string, error) {
		resp, err := c.admin.ListMemberPrincipalIDs(ctx, &organizationv1.ListMemberPrincipalIDsRequest{
			OrganizationId: organizationID, PageToken: pageToken,
		})
		if err != nil {
			return nil, "", err
		}
		return resp.GetPrincipalIds(), resp.GetNextPageToken(), nil
	})
}

// EnsurePlatformOrganizationMembership adds principalID as an owner of the
// fixed platform Organization. Idempotent; used by the bootstrap Operator's
// login path only.
func (c *Client) EnsurePlatformOrganizationMembership(ctx context.Context, principalID string) error {
	_, err := c.admin.EnsurePlatformOrganizationMembership(ctx, &organizationv1.EnsurePlatformOrganizationMembershipRequest{
		PrincipalId: principalID,
	})
	return err
}
