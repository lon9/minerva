package organization

import (
	"context"
	"iter"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// AddMember adds principalID to organizationID with the given role ("owner"
// or "member").
func (c *Client) AddMember(ctx context.Context, organizationID, principalID, role string) (*organizationv1.OrganizationMember, error) {
	return c.svc.AddMember(ctx, &organizationv1.AddMemberRequest{
		OrganizationId: organizationID,
		PrincipalId:    principalID,
		Role:           role,
	})
}

// RemoveMember removes principalID from organizationID.
func (c *Client) RemoveMember(ctx context.Context, organizationID, principalID string) error {
	_, err := c.svc.RemoveMember(ctx, &organizationv1.RemoveMemberRequest{
		OrganizationId: organizationID,
		PrincipalId:    principalID,
	})
	return err
}

// ListMembers lazily iterates every member of organizationID.
func (c *Client) ListMembers(ctx context.Context, organizationID string) iter.Seq2[*organizationv1.OrganizationMember, error] {
	return paging.All(func(pageToken string) ([]*organizationv1.OrganizationMember, string, error) {
		resp, err := c.svc.ListMembers(ctx, &organizationv1.ListMembersRequest{
			OrganizationId: organizationID,
			PageToken:      pageToken,
		})
		if err != nil {
			return nil, "", err
		}
		return resp.Members, resp.NextPageToken, nil
	})
}
